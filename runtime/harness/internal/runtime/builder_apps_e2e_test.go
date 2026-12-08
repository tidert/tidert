package runtime_test

// Real builder-generated app.yaml, run end-to-end through the real compiler
// and runtime.Engine (LLM stubbed) - proves the daemon actually runs what
// the builder produces, not just that it compiles.
//
// Fixtures: pre-generated into /tmp/fluxrt-proof and
// /tmp/fluxrt-wildcard-deny-proof by builder/src/foundation/ir.ts.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"

	// Same blank imports as cmd/fluxrtd (see compiler_fixtures_test.go):
	// the builder fixtures must be judged against the real production catalog.
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/database"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/http"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/lsp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/preview"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/rag"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/web"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/workspace"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func repoManifestsDirForRuntime(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	dir := wd
	for i := 0; i < 8; i++ {
		gomod := filepath.Join(dir, "go.mod")
		mani := filepath.Join(dir, "manifests")
		if _, err := os.Stat(gomod); err == nil {
			if info, err := os.Stat(mani); err == nil && info.IsDir() {
				return mani
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func newCompilerForRuntimeFixtures(t *testing.T) *compiler.Compiler {
	t.Helper()
	c := compiler.New()
	sources := []catalog.ManifestSource{catalog.RegistrySource{Registry: module.Default}}
	if mani := repoManifestsDirForRuntime(t); mani != "" {
		sources = append(sources, catalog.DirSource{Dir: mani})
	}
	c.WithSources(sources...)
	return c
}

// autoApproveSessions wraps projectingSessions and resolves any
// EventApprovalRequest as "approve" synchronously on append - before the
// flow runner's execApproval reaches its Wait() call, mirroring exactly how
// harness/internal/runtime/flow's own test harness (flow_test.go's mockSink.onAppend)
// drives TestApprovalMultiChoice, just at the Engine.Run level instead of
// calling the flow package directly.
type autoApproveSessions struct {
	*projectingSessions
	approvals *approval.Registry
	choice    string
}

func (s *autoApproveSessions) AppendDurable(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	seq, err := s.projectingSessions.AppendDurable(ctx, ev)
	if ev.Type == sessionstore.EventApprovalRequest && ev.Approval != nil {
		s.approvals.Resolve(ev.Approval.ID, approval.Resolution{
			Result: approvalResultFor(s.choice),
		})
	}
	return seq, err
}

func (s *autoApproveSessions) Append(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	return s.AppendDurable(ctx, ev)
}

func approvalResultFor(choice string) approval.Result {
	if choice == "reject" {
		return approval.ResultDenied
	}
	return approval.ResultApproved
}

func loadBuilderApp(t *testing.T, dir string) *appmgr.RuntimeApp {
	t.Helper()
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("fixture %s not present (regenerate via the npx tsx snippet in this session's transcript): %v", dir, err)
	}
	c := newCompilerForRuntimeFixtures(t)
	res, err := c.Compile(dir)
	if err != nil {
		t.Fatalf("Compile(%s): %v", dir, err)
	}
	if !res.OK() {
		t.Fatalf("builder-generated app.yaml at %s does not compile:\n%+v", dir, res.Diagnostics)
	}
	return &appmgr.RuntimeApp{
		Meta:       &appmgr.App{AppID: res.Definition.App.AppID, Enabled: true},
		Definition: res.Definition,
		BundleDir:  dir,
	}
}

// TestBuilderApp_FlowEndToEnd: agent -> tool -> parallel(2 branches) ->
// approval -> decision -> terminal actually runs to completion.
func TestBuilderApp_FlowEndToEnd(t *testing.T) {
	app := loadBuilderApp(t, "/tmp/fluxrt-proof")

	apps := &stubApps{app: app}
	base := newProjectingSessions("sess-1")
	sess := &autoApproveSessions{
		projectingSessions: base,
		approvals:          approval.NewRegistry(),
		choice:             "approve",
	}

	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}

	cb, disp := buildRealBus(t, app.BundleDir)
	e := newEngine(t, apps, sess, lc)
	e.Context = cb
	e.Dispatcher = disp
	e.ApprovalRegistry = sess.approvals

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := e.Run(ctx, dgruntime.TurnInput{
		AppID: app.Meta.AppID, SessionID: "sess-1", UserID: "u",
	})
	if err != nil {
		t.Fatalf("flow did not complete: %v", err)
	}
	if res == nil {
		t.Fatal("nil result")
	}
	if !strings.HasPrefix(res.Content, "Published:") {
		t.Fatalf("flow did not route through the approve branch of the decision node: got %q", res.Content)
	}

	sess.mu.Lock()
	events := append([]sessionstore.Event(nil), sess.events...)
	sess.mu.Unlock()

	sawFlowStart := false
	sawApprovalRequest := false
	nodeEnds := map[string]bool{}
	for _, ev := range events {
		switch ev.Type {
		case sessionstore.EventFlowStarted:
			sawFlowStart = true
		case sessionstore.EventApprovalRequest:
			sawApprovalRequest = true
		case sessionstore.EventFlowNodeEnd:
			if ev.Flow != nil {
				nodeEnds[ev.Flow.NodeID] = true
			}
		}
	}
	if !sawFlowStart {
		t.Error("expected a flow_started event")
	}
	if !sawApprovalRequest {
		t.Error("expected the approval node to actually emit an approval_request, not skip itself")
	}
	for _, id := range []string{"start", "read", "fanout", "branch_a", "branch_b", "gate", "decide", "reply"} {
		if !nodeEnds[id] {
			t.Errorf("node %q never completed (flow got stuck or skipped it): ran=%v", id, nodeEnds)
		}
	}
	if nodeEnds["reply_no"] {
		t.Error("reply_no ran even though the approval was resolved as approve: decision routing picked the wrong branch")
	}
}

// TestBuilderApp_FlowEndToEnd_Rejected mirrors the above but resolves the
// approval as "reject", proving the decision node's routing genuinely
// branches on the real approval outcome rather than always taking one path.
func TestBuilderApp_FlowEndToEnd_Rejected(t *testing.T) {
	app := loadBuilderApp(t, "/tmp/fluxrt-proof")

	apps := &stubApps{app: app}
	base := newProjectingSessions("sess-2")
	sess := &autoApproveSessions{
		projectingSessions: base,
		approvals:          approval.NewRegistry(),
		choice:             "reject",
	}

	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}

	cb, disp := buildRealBus(t, app.BundleDir)
	e := newEngine(t, apps, sess, lc)
	e.Context = cb
	e.Dispatcher = disp
	e.ApprovalRegistry = sess.approvals

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := e.Run(ctx, dgruntime.TurnInput{
		AppID: app.Meta.AppID, SessionID: "sess-2", UserID: "u",
	})
	if err != nil {
		t.Fatalf("flow did not complete: %v", err)
	}
	if res.Content != "Held for revision." {
		t.Fatalf("decision node did not route to reply_no on a rejected approval: got %q", res.Content)
	}
}

// TestBuilderApp_WildcardGrantDoesNotBypassDeny: a wildcard module grant
// combined with a capabilities.deny rule for the same tool - does deny win?
// PASSES: gate4_policy denies. (A prior revision reported this failing
// because it forgot to wire e.PolicyEvaluator - nil skips all enforcement,
// same as every other test here; the real daemon always wires it.)
func TestBuilderApp_WildcardGrantDoesNotBypassDeny(t *testing.T) {
	app := loadBuilderApp(t, "/tmp/fluxrt-wildcard-deny-proof")

	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-3")

	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{
			ID: "c1", Name: "filesystem.read",
			Arguments: map[string]any{"path": "hello.txt"},
		}}},
		{Content: "done"},
	}}

	cb, disp := buildRealBus(t, app.BundleDir)
	e := newEngine(t, apps, sess, lc)
	e.Context = cb
	e.Dispatcher = disp
	e.PolicyEvaluator = &dgruntime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"filesystem.read": {Name: "read", RiskLevel: tool.RiskLow},
		}},
	}

	if _, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: app.Meta.AppID, SessionID: "sess-3", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	round2 := lc.allGots[len(lc.allGots)-1]
	var toolMsg string
	for _, m := range round2.Messages {
		if m.Role == "tool" {
			toolMsg = m.Content
		}
	}
	if strings.Contains(toolMsg, "must never be read") {
		t.Fatalf("DENY DID NOT WIN: file content leaked through a wildcard grant despite an explicit capabilities.deny rule: %q", toolMsg)
	}
	if toolMsg == "" {
		t.Fatal("no tool result observed at all")
	}
	t.Logf("dispatcher's actual response to the denied-but-wildcard-granted call: %q", toolMsg)
}
