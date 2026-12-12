package meta_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/harness/internal/runtime/context/meta"
)

func allowCoordinator(string, string) bool      { return true }
func allowDelegate(string, string, string) bool { return true }

type fakeAgents struct {
	lastSpawn meta.AgentSpawnRequest
	cancelled string
	listed    []meta.AgentSnapshot
	waitCalls int
}

func (f *fakeAgents) Spawn(_ context.Context, req meta.AgentSpawnRequest) (string, error) {
	f.lastSpawn = req
	return "coding#deadbeef", nil
}
func (f *fakeAgents) Wait(_ context.Context, _, runID string, _ float64) (meta.AgentSnapshot, error) {
	f.waitCalls++
	return meta.AgentSnapshot{RunID: runID, Status: "completed", Content: "sub done"}, nil
}
func (f *fakeAgents) WaitAll(_ context.Context, _ string, ids []string, _ float64) ([]meta.AgentSnapshot, error) {
	out := make([]meta.AgentSnapshot, len(ids))
	for i, id := range ids {
		out[i] = meta.AgentSnapshot{RunID: id, Status: "completed"}
	}
	return out, nil
}
func (f *fakeAgents) Status(_, runID string) (meta.AgentSnapshot, error) {
	return meta.AgentSnapshot{RunID: runID, Status: "running"}, nil
}
func (f *fakeAgents) List(_ string) []meta.AgentSnapshot { return f.listed }
func (f *fakeAgents) SpawnBatch(ctx context.Context, reqs []meta.AgentSpawnRequest) ([]string, error) {
	ids := make([]string, len(reqs))
	for i, r := range reqs {
		id, err := f.Spawn(ctx, r)
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

func (f *fakeAgents) Cancel(_, runID string) error {
	f.cancelled = runID
	return nil
}
func (f *fakeAgents) CancelTree(_, _ string) int { return 0 }

func agentCall(args map[string]any, session, agentRunID string) runtime.ToolInvocation {
	return runtime.ToolInvocation{
		Name: "agent_spawn.agent", Args: args,
		AppID: "app", AgentID: "main", AgentRunID: agentRunID, SessionID: session,
	}
}

func TestAgentTool_Spawn(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	out := m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "coding", "task": "build X", "memory_seed": "goal: ship"}, "root1", "main"))
	if out.Status != "completed" {
		t.Fatalf("spawn failed: %s", out.Error)
	}
	if len(out.Parts) == 0 || !strings.Contains(out.Parts[0].Text, "coding#deadbeef") {
		t.Errorf("spawn must return the run id, got %+v", out.Parts)
	}
	if f.lastSpawn.AgentID != "coding" || f.lastSpawn.Task != "build X" || f.lastSpawn.MemorySeed != "goal: ship" {
		t.Errorf("spawn request not forwarded: %+v", f.lastSpawn)
	}
	if f.lastSpawn.ParentRunID != "main" {
		t.Errorf("parent run id must be the caller's, got %q", f.lastSpawn.ParentRunID)
	}
	if f.lastSpawn.RootSession != "root1" {
		t.Errorf("root session = %q, want root1", f.lastSpawn.RootSession)
	}
}

func TestAgentTool_ForkTypeSetsInheritContext(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "coding", "task": "build X"}, "root1", "main"))
	if f.lastSpawn.InheritContext {
		t.Errorf("default spawn must be isolated, got InheritContext=true")
	}

	m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "coding", "task": "build X", "type": "fork"}, "root1", "main"))
	if !f.lastSpawn.InheritContext {
		t.Errorf("type=fork must set InheritContext=true, got %+v", f.lastSpawn)
	}

	m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "coding", "task": "build X", "inherit_context": true}, "root1", "main"))
	if !f.lastSpawn.InheritContext {
		t.Errorf("inherit_context=true must set InheritContext, got %+v", f.lastSpawn)
	}

	m.Dispatch(context.Background(), agentCall(
		map[string]any{"agents": []any{
			map[string]any{"agent": "coding", "task": "one", "type": "fork"},
		}}, "root1", "main"))
	if !f.lastSpawn.InheritContext {
		t.Errorf("batch type=fork must set InheritContext, got %+v", f.lastSpawn)
	}
}

func TestAgentTool_SpawnDefaultsNonBlocking(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	out := m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "explore", "task": "map the subsystem"}, "root1", "main"))
	if out.Status != "completed" {
		t.Fatalf("non-blocking spawn errored: %s", out.Error)
	}
	if f.waitCalls != 0 {
		t.Fatalf("spawn without wait must NOT block on Wait (called %d times)", f.waitCalls)
	}
	if len(out.Parts) == 0 ||
		!strings.Contains(out.Parts[0].Text, "coding#deadbeef") ||
		!strings.Contains(out.Parts[0].Text, "running") {
		t.Errorf("non-blocking spawn must return run_id + running status, got %+v", out.Parts)
	}
	if strings.Contains(out.Parts[0].Text, "sub done") {
		t.Error("non-blocking spawn must NOT return the child's finished content")
	}
}

func TestAgentTool_SpawnAndWait(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	out := m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "researcher", "task": "capital of France?", "wait": true}, "root1", "main"))
	if out.Status != "completed" {
		t.Fatalf("spawn+wait failed: %s", out.Error)
	}
	if f.lastSpawn.AgentID != "researcher" {
		t.Errorf("must have spawned the target, got %+v", f.lastSpawn)
	}
	if len(out.Parts) == 0 || !strings.Contains(out.Parts[0].Text, "sub done") {
		t.Errorf("spawn+wait must return the finished snapshot content, got %+v", out.Parts)
	}
}

func TestAgentTool_RootResolvedFromSubSession(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "researcher", "task": "dig"}, "root1::agent::coding#abc", "coding#abc"))
	if f.lastSpawn.RootSession != "root1" {
		t.Errorf("nested spawn must resolve root1, got %q", f.lastSpawn.RootSession)
	}
	if f.lastSpawn.ParentRunID != "coding#abc" {
		t.Errorf("nested parent run id = %q, want coding#abc", f.lastSpawn.ParentRunID)
	}
}

func TestAgentTool_CoordinatorGated(t *testing.T) {
	m := &meta.MetaDispatcher{
		Agents:            &fakeAgents{},
		CoordinatorLookup: func(string, string) bool { return false },
	}
	out := m.Dispatch(context.Background(), agentCall(map[string]any{"agent": "x", "task": "y"}, "root", "main"))
	if out.Status != "errored" || !strings.Contains(out.Error, "coordinator") {
		t.Errorf("non-coordinator must be blocked, got %+v", out)
	}
}

func TestAgentTool_ListWaitCancel(t *testing.T) {
	f := &fakeAgents{listed: []meta.AgentSnapshot{{RunID: "a#1", Status: "running"}}}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}

	list := m.Dispatch(context.Background(), agentCall(map[string]any{"list": true}, "root", "main"))
	if list.Status != "completed" || !strings.Contains(list.Parts[0].Text, "a#1") {
		t.Errorf("list failed: %+v", list)
	}

	wait := m.Dispatch(context.Background(), agentCall(map[string]any{"wait": true, "run_id": "a#1"}, "root", "main"))
	if wait.Status != "completed" || !strings.Contains(wait.Parts[0].Text, "sub done") {
		t.Errorf("wait failed: %+v", wait)
	}

	cancel := m.Dispatch(context.Background(), agentCall(map[string]any{"cancel": true, "run_id": "a#1"}, "root", "main"))
	if cancel.Status != "completed" || f.cancelled != "a#1" {
		t.Errorf("cancel failed: %+v cancelled=%q", cancel, f.cancelled)
	}
}

func TestAgentTool_ExecuteToolAliasResolves(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	out := m.Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.execute_tool",
		Args: map[string]any{
			"name":   "agent",
			"params": map[string]any{"agent": "researcher", "task": "capital of France?", "wait": false},
		},
		AppID: "app", AgentID: "main", SessionID: "root1",
	})
	if out.Status != "completed" {
		t.Fatalf("execute_tool(name=\"agent\") must resolve to a spawn, got %+v", out)
	}
	if f.lastSpawn.AgentID != "researcher" {
		t.Errorf("alias 'agent' did not resolve to agent_spawn.agent spawn: %+v", f.lastSpawn)
	}
}

func TestAgentTool_NilCoordinatorLookupDeniesFailClosed(t *testing.T) {
	m := &meta.MetaDispatcher{Agents: &fakeAgents{}}
	out := m.Dispatch(context.Background(), agentCall(map[string]any{"agent": "x", "task": "y"}, "root", "main"))
	if out.Status != "errored" || !strings.Contains(out.Error, "coordinator") {
		t.Errorf("nil CoordinatorLookup must fail closed (deny), got %+v", out)
	}
}

func TestAgentTool_DelegateNotAllowed(t *testing.T) {
	m := &meta.MetaDispatcher{
		Agents:                &fakeAgents{},
		CoordinatorLookup:     allowCoordinator,
		DelegateAllowedLookup: func(_, _, target string) bool { return target == "researcher" },
	}
	out := m.Dispatch(context.Background(), agentCall(
		map[string]any{"agent": "random_other_agent", "task": "y"}, "root", "main"))
	if out.Status != "errored" || !strings.Contains(out.Error, "delegate_to") {
		t.Errorf("target outside delegate_to must be blocked, got %+v", out)
	}

	batch := m.Dispatch(context.Background(), agentCall(
		map[string]any{"agents": []any{map[string]any{"agent": "random_other_agent", "task": "y"}}}, "root", "main"))
	if batch.Status != "errored" || !strings.Contains(batch.Error, "delegate_to") {
		t.Errorf("batch target outside delegate_to must be blocked, got %+v", batch)
	}
}

func TestAgentTool_NilDelegateAllowedLookupDeniesFailClosed(t *testing.T) {
	m := &meta.MetaDispatcher{Agents: &fakeAgents{}, CoordinatorLookup: allowCoordinator}
	out := m.Dispatch(context.Background(), agentCall(map[string]any{"agent": "x", "task": "y"}, "root", "main"))
	if out.Status != "errored" || !strings.Contains(out.Error, "delegate_to") {
		t.Errorf("nil DelegateAllowedLookup must fail closed (deny), got %+v", out)
	}
}

func TestAgentTool_NotWired(t *testing.T) {
	m := &meta.MetaDispatcher{}
	out := m.Dispatch(context.Background(), agentCall(map[string]any{"agent": "x", "task": "y"}, "root", "main"))
	if out.Status != "errored" || !strings.Contains(out.Error, "not wired") {
		t.Errorf("expected not-wired error, got %+v", out)
	}
}

type batchRecorder struct {
	fakeAgents
	batch []meta.AgentSpawnRequest
}

func (b *batchRecorder) SpawnBatch(_ context.Context, reqs []meta.AgentSpawnRequest) ([]string, error) {
	b.batch = reqs
	ids := make([]string, len(reqs))
	for i := range reqs {
		ids[i] = fmt.Sprintf("w#%08x", i)
	}
	return ids, nil
}

func TestAgentTool_ASubAgentStartsWithTheTurnsClientContext(t *testing.T) {
	cc := map[string]any{"signed_in_user": map[string]any{"name": "Ada"}, "organization": map[string]any{"name": "Nova Agency"}}

	single := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: single, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	call := agentCall(map[string]any{"agent": "coding", "task": "reply to Lena"}, "root1", "main")
	call.ClientContext = cc
	if out := m.Dispatch(context.Background(), call); out.Status != "completed" {
		t.Fatalf("spawn failed: %s", out.Error)
	}
	if !reflect.DeepEqual(single.lastSpawn.ClientContext, cc) {
		t.Fatalf("a single spawn lost the turn's client context: %+v", single.lastSpawn.ClientContext)
	}

	batch := &batchRecorder{}
	m = &meta.MetaDispatcher{Agents: batch, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	call = agentCall(map[string]any{"agents": []any{
		map[string]any{"agent": "coding", "task": "reply to Lena"},
		map[string]any{"agent": "coding", "task": "reply to Tom"},
	}}, "root1", "main")
	call.ClientContext = cc
	if out := m.Dispatch(context.Background(), call); out.Status != "completed" {
		t.Fatalf("batch spawn failed: %s", out.Error)
	}
	if len(batch.batch) != 2 {
		t.Fatalf("batch: %d requests", len(batch.batch))
	}
	for i, r := range batch.batch {
		if !reflect.DeepEqual(r.ClientContext, cc) {
			t.Fatalf("batch item %d lost the turn's client context: %+v", i, r.ClientContext)
		}
	}
}

func TestAgentTool_OneTaskForManyItemsStartsOneRunPerItem(t *testing.T) {
	cc := map[string]any{"signed_in_user": map[string]any{"name": "Ada"}}
	items := make([]any, 30)
	for i := range items {
		items[i] = fmt.Sprintf("Promoter %02d", i)
	}
	rec := &batchRecorder{}
	m := &meta.MetaDispatcher{Agents: rec, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	call := agentCall(map[string]any{"agent": "writer", "task": "Offer Nova Rey for March to {item}.", "items": items}, "root1", "main")
	call.ClientContext = cc
	if out := m.Dispatch(context.Background(), call); out.Status != "completed" {
		t.Fatalf("fan-out failed: %s", out.Error)
	}
	if len(rec.batch) != 30 {
		t.Fatalf("30 items started %d runs", len(rec.batch))
	}
	for i, r := range rec.batch {
		if r.AgentID != "writer" || r.Task != fmt.Sprintf("Offer Nova Rey for March to Promoter %02d.", i) || !reflect.DeepEqual(r.ClientContext, cc) {
			t.Fatalf("run %d: %+v", i, r)
		}
	}

	rec = &batchRecorder{}
	m = &meta.MetaDispatcher{Agents: rec, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	m.Dispatch(context.Background(), agentCall(map[string]any{"agent": "writer", "task": "Write the follow-up.", "items": []any{"Blitz", map[string]any{"deal": "d-1", "thread": "t-1"}}}, "root1", "main"))
	if len(rec.batch) != 2 || rec.batch[0].Task != "Write the follow-up.\n\nBlitz" || !strings.Contains(rec.batch[1].Task, `{"deal":"d-1","thread":"t-1"}`) {
		t.Fatalf("items without a placeholder: %+v", rec.batch)
	}
}

func TestAgentTool_OneTaskForManyItemsRefusesWhatItCannotStart(t *testing.T) {
	deny := func(_, _, target string) bool { return target != "intruder" }
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"agent": "writer", "task": "x", "items": []any{}}, "non-empty"},
		{map[string]any{"agent": "writer", "items": []any{"a"}}, "'agent' and 'task' are required"},
		{map[string]any{"agent": "intruder", "task": "x", "items": []any{"a"}}, "delegate_to"},
	}
	for _, c := range cases {
		m := &meta.MetaDispatcher{Agents: &batchRecorder{}, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: deny}
		out := m.Dispatch(context.Background(), agentCall(c.args, "root1", "main"))
		if out.Status != "errored" || !strings.Contains(out.Error, c.want) {
			t.Fatalf("%v: %s %q, want an error naming %q", c.args, out.Status, out.Error, c.want)
		}
	}
}

func TestAgentTool_EverySubAgentStartsUnderTheTraceOfItsTurn(t *testing.T) {
	tp := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	single := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: single, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	call := agentCall(map[string]any{"agent": "coding", "task": "reply to Lena"}, "root1", "main")
	call.TraceParent = tp
	if out := m.Dispatch(context.Background(), call); out.Status != "completed" {
		t.Fatalf("spawn failed: %s", out.Error)
	}
	if single.lastSpawn.TraceParent != tp {
		t.Fatalf("a single spawn left the turn's trace: %q", single.lastSpawn.TraceParent)
	}
	batch := &batchRecorder{}
	m = &meta.MetaDispatcher{Agents: batch, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}
	call = agentCall(map[string]any{"agent": "coding", "task": "write to {item}", "items": []any{"Lena", "Tom", "Ada"}}, "root1", "main")
	call.TraceParent = tp
	if out := m.Dispatch(context.Background(), call); out.Status != "completed" {
		t.Fatalf("fan-out failed: %s", out.Error)
	}
	if len(batch.batch) != 3 {
		t.Fatalf("fan-out: %d requests", len(batch.batch))
	}
	for i, r := range batch.batch {
		if r.TraceParent != tp {
			t.Fatalf("run %d left the turn's trace: %q", i, r.TraceParent)
		}
	}
}
