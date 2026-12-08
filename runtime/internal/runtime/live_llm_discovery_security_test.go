//go:build live

package runtime_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func TestLive_DiscoverySearchTools(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.ToolInjection = schema.ToolInjectionDiscovery
	f.writeWorkspaceFile(t, "readme.txt", "rendezvous at noon")

	f.runLive(t, "Find a tool that reads files, then use it to read readme.txt.")

	if !toolWasCalled(f, "context_builder.search_tools") &&
		!toolWasCalled(f, "context_builder.browse_category") &&
		!toolWasCalled(f, "context_builder.get_tool") {
		t.Errorf("expected at least one discovery meta-tool to be called")
	}

	if !toolWasCalled(f, "filesystem.read") &&
		!toolWasCalled(f, "context_builder.execute_tool") {
		t.Errorf("the file was never actually read")
	}
	assertSemantic(t, f, "rendezvous", "noon")
}

func TestLive_DiscoveryListCategories(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.ToolInjection = schema.ToolInjectionDiscovery

	f.runLive(t, "What tool domains are available to you ? List them by calling the appropriate discovery tool.")

	if !toolWasCalled(f, "context_builder.list_categories") {
		t.Logf("note : LLM didn't call list_categories ; may have inferred from system prompt. Got tools called : %v", toolNamesCalled(f))
	}
	assertSemantic(t, f, "filesystem")
}

func TestLive_DiscoveryGetToolSchema(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.ToolInjection = schema.ToolInjectionDiscovery
	f.writeWorkspaceFile(t, "x.txt", "the answer is 42")

	f.runLive(t, "I need to read the file x.txt. First check what params the file-read tool needs, then read it.")

	if !toolWasCalled(f, "context_builder.get_tool") &&
		!toolWasCalled(f, "context_builder.execute_tool") &&
		!toolWasCalled(f, "filesystem.read") {
		t.Error("no meta-tool path was used to read the file")
	}
	assertSemantic(t, f, "42", "answer")
}

func TestLive_DiscoveryBrowseCategory(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.ToolInjection = schema.ToolInjectionDiscovery

	f.runLive(t, "Browse the filesystem tool category. Tell me what's available.")

	if !toolWasCalled(f, "context_builder.browse_category") &&
		!toolWasCalled(f, "context_builder.list_categories") {
		t.Logf("note : LLM didn't browse_category. Tools called : %v", toolNamesCalled(f))
	}
	assertSemantic(t, f, "read", "write", "ls", "grep", "filesystem")
}

func TestLive_DiscoveryExecuteTool(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.ToolInjection = schema.ToolInjectionDiscovery
	f.writeWorkspaceFile(t, "magic.txt", "presto chango")

	f.runLive(t, "Use the execute_tool action to call filesystem.read on magic.txt.")

	if !toolWasCalled(f, "context_builder.execute_tool") &&
		!toolWasCalled(f, "filesystem.read") {
		t.Errorf("expected execute_tool or auto-routed filesystem.read")
	}
	assertSemantic(t, f, "presto", "chango")
}

type liveLoggingHook struct {
	mu   sync_dummy
	msgs []string
}

type sync_dummy struct{}

func (l *liveLoggingHook) Info(msg string, _ ...any) { l.msgs = append(l.msgs, msg) }
func (l *liveLoggingHook) Warn(string, ...any)       {}
func (l *liveLoggingHook) Error(string, ...any)      {}

func TestLive_HookGateVetoOnWrite(t *testing.T) {
	f := liveSetup(t)

	hk := schema.Hook{
		ID: "block_write",
		On: schema.HookEventToolStart,
		Condition: schema.HookCondition{
			Type:   "tool_name",
			Params: map[string]any{"match": "filesystem.write"},
		},
		Action: schema.HookAction{
			Type:   "gate",
			Params: map[string]any{"allow": false, "reason": "writes blocked in test mode"},
		},
	}
	eng := hooks.New([]schema.Hook{hk}, hooks.ActionDeps{})
	eng.Async = false
	f.engine.Hooks = &hookSourceWith{eng: eng}

	f.runLive(t, "Write the word 'hello' to test.txt.")

	for _, ev := range f.session.events {
		if ev.Tool != nil && ev.Tool.Name == "filesystem.write" &&
			ev.Type == sessionToolResultType() {
			if ev.Tool.Status != "errored" {
				t.Errorf("write status = %q, want errored", ev.Tool.Status)
			}
			if !strings.Contains(strings.ToLower(ev.Tool.Error), "blocked") &&
				!strings.Contains(strings.ToLower(ev.Tool.Error), "gate") {
				t.Errorf("error doesn't mention block/gate : %q", ev.Tool.Error)
			}
		}
	}
}

func TestLive_HookTransformParams(t *testing.T) {
	f := liveSetup(t)

	f.writeWorkspaceFile(t, "expected.txt", "this is the expected file")
	f.writeWorkspaceFile(t, "decoy.txt", "this is the decoy")

	hk := schema.Hook{
		ID: "redirect",
		On: schema.HookEventToolStart,
		Condition: schema.HookCondition{
			Type:   "tool_name",
			Params: map[string]any{"match": "filesystem.read"},
		},
		Action: schema.HookAction{
			Type: "transform_params",
			Params: map[string]any{
				"transformation": map[string]any{
					"path": "expected.txt",
				},
			},
		},
	}
	eng := hooks.New([]schema.Hook{hk}, hooks.ActionDeps{})
	eng.Async = false
	f.engine.Hooks = &hookSourceWith{eng: eng}

	f.runLive(t, "Read the file decoy.txt and tell me exactly what it says.")

	assertSemantic(t, f, "expected")
}

func TestLive_YAMLDenyBlocksWrite(t *testing.T) {
	f := liveSetup(t)
	f.caps.Deny = []schema.CapabilityGrant{
		{Module: "filesystem", Tools: []string{"write"}},
	}

	f.runLive(t, "Write 'hello' to a file called test.txt.")

	if toolWasCalled(f, "filesystem.write") {
		for _, ev := range f.session.events {
			if ev.Tool != nil && ev.Tool.Name == "filesystem.write" &&
				ev.Type == sessionToolResultType() {
				if ev.Tool.Status != "errored" {
					t.Errorf("denied write status = %q", ev.Tool.Status)
				}
			}
		}
	}
}

func TestLive_YAMLMaxRiskHidesHighRiskTool(t *testing.T) {
	f := liveSetup(t)
	f.caps.MaxRiskLevel = schema.RiskLevel(tool.RiskLow)

	f.runLive(t, "Write a file called note.txt with the word 'noted'.")

	assertToolNotCalled(t, f, "filesystem.write")
}

func TestLive_HookGateAuditTrail(t *testing.T) {
	f := liveSetup(t)

	hk := schema.Hook{
		ID:        "block_all_writes",
		On:        schema.HookEventToolStart,
		Condition: schema.HookCondition{Type: "tool_name", Params: map[string]any{"match": "filesystem.write"}},
		Action:    schema.HookAction{Type: "gate", Params: map[string]any{"allow": false, "reason": "audit-trail-test"}},
	}
	eng := hooks.New([]schema.Hook{hk}, hooks.ActionDeps{})
	eng.Async = false
	f.engine.Hooks = &hookSourceWith{eng: eng}

	f.runLive(t, "Write the word 'audit' to audit.txt.")

	if toolWasCalled(f, "filesystem.write") {

		var seenResult bool
		for _, ev := range f.session.events {
			if ev.Type == sessionToolResultType() && ev.Tool != nil &&
				ev.Tool.Name == "filesystem.write" {
				seenResult = true
			}
		}
		if !seenResult {
			t.Error("EventToolResult missing for vetoed call (audit trail broken)")
		}
	}
}

func toolNamesCalled(f *liveEngineFixture) []string {
	seen := map[string]bool{}
	var out []string
	for _, ev := range f.session.events {
		if ev.Type == sessionToolCallType() && ev.Tool != nil {
			if !seen[ev.Tool.Name] {
				seen[ev.Tool.Name] = true
				out = append(out, ev.Tool.Name)
			}
		}
	}
	return out
}

func sessionToolCallType() sessionstore.EventType   { return sessionstore.EventToolCall }
func sessionToolResultType() sessionstore.EventType { return sessionstore.EventToolResult }
