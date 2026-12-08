package meta_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/meta"
)

type countingAgents struct{ spawns atomic.Int64 }

func (c *countingAgents) Spawn(_ context.Context, req meta.AgentSpawnRequest) (string, error) {
	c.spawns.Add(1)
	return "run-" + req.Task, nil
}
func (c *countingAgents) Wait(_ context.Context, _, runID string, _ float64) (meta.AgentSnapshot, error) {
	return meta.AgentSnapshot{RunID: runID, Status: "completed", Content: runID}, nil
}
func (c *countingAgents) WaitAll(_ context.Context, _ string, ids []string, _ float64) ([]meta.AgentSnapshot, error) {
	out := make([]meta.AgentSnapshot, len(ids))
	for i, id := range ids {
		out[i] = meta.AgentSnapshot{RunID: id, Status: "completed", Content: id}
	}
	return out, nil
}
func (c *countingAgents) Status(_, runID string) (meta.AgentSnapshot, error) {
	return meta.AgentSnapshot{RunID: runID, Status: "running"}, nil
}
func (c *countingAgents) List(_ string) []meta.AgentSnapshot { return nil }
func (c *countingAgents) Cancel(_, _ string) error           { return nil }
func (c *countingAgents) CancelTree(_, _ string) int         { return 0 }
func (c *countingAgents) SpawnBatch(ctx context.Context, reqs []meta.AgentSpawnRequest) ([]string, error) {
	ids := make([]string, len(reqs))
	for i, r := range reqs {
		id, err := c.Spawn(ctx, r)
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

func TestBackgroundRun_AgentTarget_TransformsToDelegation(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}

	out := m.Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.background_run",
		Args: map[string]any{
			"name":   "agent",
			"params": map[string]any{"agent": "researcher", "task": "analyse rapport1.txt"},
		},
		AppID: "app", AgentID: "coordinator", AgentRunID: "main", SessionID: "root1",
	})

	if out.Status == "errored" {
		t.Fatalf("background_run→agent errored: %s", out.Error)
	}
	body := ""
	if len(out.Parts) > 0 {
		body = out.Parts[0].Text
	}
	if !strings.Contains(body, "coding#deadbeef") {
		t.Errorf("must return the agent run_id, got %q", body)
	}
	if strings.Contains(body, "task_id") {
		t.Errorf("must NOT return a background task_id for an agent target, got %q", body)
	}
	if f.lastSpawn.AgentID != "researcher" || f.lastSpawn.Task != "analyse rapport1.txt" {
		t.Errorf("spawn not forwarded from background_run params: %+v", f.lastSpawn)
	}
	if f.lastSpawn.ParentRunID != "main" || f.lastSpawn.RootSession != "root1" {
		t.Errorf("spawn lineage wrong: parent=%q root=%q", f.lastSpawn.ParentRunID, f.lastSpawn.RootSession)
	}
}

func TestBackgroundRun_AgentTarget_ForcesAsync(t *testing.T) {
	f := &fakeAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}

	out := m.Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.background_run",
		Args: map[string]any{
			"name":   "agent",
			"params": map[string]any{"agent": "researcher", "task": "x", "wait": true},
		},
		AppID: "app", AgentID: "coordinator", AgentRunID: "", SessionID: "root1",
	})
	if out.Status == "errored" {
		t.Fatalf("errored: %s", out.Error)
	}
	body := ""
	if len(out.Parts) > 0 {
		body = out.Parts[0].Text
	}
	if !strings.Contains(body, "coding#deadbeef") || !strings.Contains(body, "running") {
		t.Errorf("background→agent must spawn async and return {run_id, running}, got %q", body)
	}
}

func TestRunParallel_AgentActions_DelegateInParallel(t *testing.T) {
	f := &countingAgents{}
	m := &meta.MetaDispatcher{Agents: f, CoordinatorLookup: allowCoordinator, DelegateAllowedLookup: allowDelegate}

	out := m.Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.run_parallel",
		Args: map[string]any{"actions": []any{
			map[string]any{"name": "agent", "params": map[string]any{"agent": "researcher", "task": "rapport1", "wait": true}},
			map[string]any{"name": "agent", "params": map[string]any{"agent": "researcher", "task": "rapport2", "wait": true}},
			map[string]any{"name": "agent", "params": map[string]any{"agent": "researcher", "task": "rapport3", "wait": true}},
		}},
		AppID: "app", AgentID: "coordinator", AgentRunID: "main", SessionID: "root1",
	})
	if out.Status == "errored" {
		t.Fatalf("run_parallel of agent actions errored: %s", out.Error)
	}
	if f.spawns.Load() != 3 {
		t.Errorf("expected 3 parallel delegations, got %d", f.spawns.Load())
	}
	body := ""
	if len(out.Parts) > 0 {
		body = out.Parts[0].Text
	}
	for _, want := range []string{"rapport1", "rapport2", "rapport3"} {
		if !strings.Contains(body, want) {
			t.Errorf("parallel delegation lost result for %q:\n%s", want, body)
		}
	}
}

func TestBackgroundRun_NonAgentTarget_StillNeedsBackground(t *testing.T) {
	m := &meta.MetaDispatcher{Agents: &fakeAgents{}}

	out := m.Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.background_run",
		Args: map[string]any{
			"name":   "database.sql",
			"params": map[string]any{"query": "SELECT 1"},
		},
		AppID: "app", AgentID: "main", SessionID: "root1",
	})
	if out.Status != "errored" || !strings.Contains(out.Error, "not wired") {
		t.Errorf("non-agent target must require a BackgroundManager, got status=%s err=%q", out.Status, out.Error)
	}
}
