//go:build live

package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/meta"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/subagent"
)

type liveAgentAdapter struct{ m *subagent.Manager }

func (a liveAgentAdapter) Spawn(ctx context.Context, req meta.AgentSpawnRequest) (string, error) {
	return a.m.Spawn(ctx, liveSpawnReq(req))
}
func (a liveAgentAdapter) SpawnBatch(ctx context.Context, reqs []meta.AgentSpawnRequest) ([]string, error) {
	out := make([]subagent.SpawnRequest, len(reqs))
	for i, r := range reqs {
		out[i] = liveSpawnReq(r)
	}
	return a.m.SpawnBatch(ctx, out)
}
func liveSpawnReq(req meta.AgentSpawnRequest) subagent.SpawnRequest {
	return subagent.SpawnRequest{
		AppID: req.AppID, RootSession: req.RootSession, UserID: req.UserID, UserJWT: req.UserJWT,
		AgentID: req.AgentID, Task: req.Task, MemorySeed: req.MemorySeed, ParentRunID: req.ParentRunID,
	}
}
func (a liveAgentAdapter) Wait(ctx context.Context, root, runID string, secs float64) (meta.AgentSnapshot, error) {
	s, err := a.m.Wait(ctx, root, runID, time.Duration(secs*float64(time.Second)))
	return liveToMetaSnap(s), err
}
func (a liveAgentAdapter) WaitAll(ctx context.Context, root string, ids []string, secs float64) ([]meta.AgentSnapshot, error) {
	snaps, err := a.m.WaitAll(ctx, root, ids, time.Duration(secs*float64(time.Second)))
	out := make([]meta.AgentSnapshot, len(snaps))
	for i, s := range snaps {
		out[i] = liveToMetaSnap(s)
	}
	return out, err
}
func (a liveAgentAdapter) Status(root, runID string) (meta.AgentSnapshot, error) {
	s, err := a.m.Status(root, runID)
	return liveToMetaSnap(s), err
}
func (a liveAgentAdapter) List(root string) []meta.AgentSnapshot {
	snaps := a.m.List(root)
	out := make([]meta.AgentSnapshot, len(snaps))
	for i, s := range snaps {
		out[i] = liveToMetaSnap(s)
	}
	return out
}
func (a liveAgentAdapter) Cancel(root, runID string) error { return a.m.Cancel(root, runID) }

func (a liveAgentAdapter) CancelTree(root, runID string) int { return a.m.CancelTree(root, runID) }

func liveToMetaSnap(s subagent.Snapshot) meta.AgentSnapshot {
	return meta.AgentSnapshot{
		RunID: s.RunID, AgentID: s.AgentID, ParentRunID: s.ParentRunID, Status: s.Status,
		Depth: s.Depth, DurationMs: s.DurationMs, ToolCalls: s.ToolCalls, LLMCalls: s.LLMCalls,
		TokensIn: s.TokensIn, TokensOut: s.TokensOut, Children: s.Children, Content: s.Content, Error: s.Error,
	}
}

func TestLiveMultiAgent_CoordinatorDelegatesToSpecialist(t *testing.T) {
	f := liveSetup(t)

	f.app.Definition.Agents[0].Role = "coordinator"
	f.app.Definition.Agents = append(f.app.Definition.Agents, schema.Agent{
		ID:           "researcher",
		Role:         "specialist",
		Brain:        f.app.Definition.Agents[0].Brain,
		SystemPrompt: "You are a research specialist. Answer the delegated task with a single clear factual sentence.",
	})

	f.runLive(t, "You are a coordinator. Use the `agent` tool to delegate to the 'researcher' specialist "+
		"(agent=\"researcher\", task=\"What is the capital of France?\", wait=true), then report the specialist's answer.")

	var found bool
	for _, s := range f.agents.List("live-sess") {
		if s.AgentID == "researcher" && (s.Status == "completed" || s.Status == "errored") {
			found = true
			t.Logf("sub-agent %s status=%s tokens_in=%d tokens_out=%d content=%q",
				s.RunID, s.Status, s.TokensIn, s.TokensOut, s.Content)
		}
	}
	if !found {
		t.Fatalf("expected a researcher sub-agent in the tree, got %+v", f.agents.List("live-sess"))
	}

	st, _ := f.session.State("live-sess")
	var durableFound bool
	for _, c := range st.Snapshot().Children {
		if c.Kind == "researcher" {
			durableFound = true
			t.Logf("durable child : run_id=%s status=%s tokens_in=%d tokens_out=%d",
				c.RunID, c.Status, c.TokensIn, c.TokensOut)
		}
	}
	if !durableFound {
		t.Fatalf("expected a durable researcher child in state.Children, got %+v", st.Snapshot().Children)
	}

	assertSemantic(t, f, "Paris")
}
