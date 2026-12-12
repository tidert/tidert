package hostwire

import (
	"context"
	"time"

	"github.com/tidert/tidert/runtime/pkg/harness"

	"github.com/tidert/tidert/runtime/pkg/harness/appmgr"
	"github.com/tidert/tidert/runtime/pkg/harness/subagent"
)

type agentManagerAdapter struct{ m *subagent.Manager }

func (a agentManagerAdapter) Spawn(ctx context.Context, req harness.AgentSpawnRequest) (string, error) {
	return a.m.Spawn(ctx, subagent.SpawnRequest{
		AppID:          req.AppID,
		RootSession:    req.RootSession,
		UserID:         req.UserID,
		UserJWT:        req.UserJWT,
		ClientContext:  req.ClientContext,
		TraceParent:    req.TraceParent,
		AgentID:        req.AgentID,
		Task:           req.Task,
		MemorySeed:     req.MemorySeed,
		ParentRunID:    req.ParentRunID,
		ParentCallID:   req.ParentCallID,
		InheritContext: req.InheritContext,
	})
}

func (a agentManagerAdapter) Wait(ctx context.Context, root, runID string, secs float64) (harness.AgentSnapshot, error) {
	s, err := a.m.Wait(ctx, root, runID, secsToDur(secs))
	return toMetaSnap(s), err
}

func (a agentManagerAdapter) WaitAll(ctx context.Context, root string, ids []string, secs float64) ([]harness.AgentSnapshot, error) {
	snaps, err := a.m.WaitAll(ctx, root, ids, secsToDur(secs))
	out := make([]harness.AgentSnapshot, len(snaps))
	for i, s := range snaps {
		out[i] = toMetaSnap(s)
	}
	return out, err
}

func (a agentManagerAdapter) Status(root, runID string) (harness.AgentSnapshot, error) {
	s, err := a.m.Status(root, runID)
	return toMetaSnap(s), err
}

func (a agentManagerAdapter) List(root string) []harness.AgentSnapshot {
	snaps := a.m.List(root)
	out := make([]harness.AgentSnapshot, len(snaps))
	for i, s := range snaps {
		out[i] = toMetaSnap(s)
	}
	return out
}

func (a agentManagerAdapter) SpawnBatch(ctx context.Context, reqs []harness.AgentSpawnRequest) ([]string, error) {
	batch := make([]subagent.SpawnRequest, len(reqs))
	for i, r := range reqs {
		batch[i] = subagent.SpawnRequest{
			AppID: r.AppID, RootSession: r.RootSession, UserID: r.UserID,
			UserJWT: r.UserJWT, AgentID: r.AgentID, Task: r.Task,
			MemorySeed: r.MemorySeed, ParentRunID: r.ParentRunID, ParentCallID: r.ParentCallID,
			InheritContext: r.InheritContext,
			ClientContext:  r.ClientContext,
			TraceParent:    r.TraceParent,
		}
	}
	return a.m.SpawnBatch(ctx, batch)
}

func (a agentManagerAdapter) Cancel(root, runID string) error   { return a.m.Cancel(root, runID) }
func (a agentManagerAdapter) CancelTree(root, runID string) int { return a.m.CancelTree(root, runID) }

func secsToDur(s float64) time.Duration {
	if s <= 0 {
		return 0
	}
	return time.Duration(s * float64(time.Second))
}

func toMetaSnap(s subagent.Snapshot) harness.AgentSnapshot {
	return harness.AgentSnapshot{
		RunID: s.RunID, AgentID: s.AgentID, ParentRunID: s.ParentRunID, Status: s.Status,
		Depth: s.Depth, DurationMs: s.DurationMs,
		ToolCalls: s.ToolCalls, LLMCalls: s.LLMCalls, TokensIn: s.TokensIn, TokensOut: s.TokensOut,
		Children: s.Children, Content: s.Content, Error: s.Error,
	}
}

func newCoordinatorLookup(apps appmgr.Manager) func(appID, agentID string) bool {
	return func(appID, agentID string) bool {
		ra, err := apps.Get(context.Background(), appID)
		if err != nil || ra == nil || ra.Definition == nil {
			return false
		}
		for i := range ra.Definition.Agents {
			if ra.Definition.Agents[i].ID == agentID {
				return ra.Definition.Agents[i].Role == "coordinator"
			}
		}
		return false
	}
}

func newDelegateAllowedLookup(apps appmgr.Manager) func(appID, callerID, targetID string) bool {
	return func(appID, callerID, targetID string) bool {
		ra, err := apps.Get(context.Background(), appID)
		if err != nil || ra == nil || ra.Definition == nil {
			return false
		}
		for i := range ra.Definition.Agents {
			if ra.Definition.Agents[i].ID != callerID {
				continue
			}
			for _, d := range ra.Definition.Agents[i].DelegateTo {
				if d.ID == targetID {
					return true
				}
			}
			return false
		}
		return false
	}
}

var _ harness.AgentManager = agentManagerAdapter{}

type skillContentAdapter struct{ inner harness.SkillLoader }

func (a skillContentAdapter) Load(ctx context.Context, appID, userID, command string) (harness.SkillContent, error) {
	e, err := a.inner.Load(ctx, appID, userID, command)
	if err != nil {
		return harness.SkillContent{}, err
	}
	return harness.SkillContent{Command: e.Command, Description: e.Description, Content: e.Content, Dir: e.Dir}, nil
}

func subAgentSettings(apps appmgr.Manager) func(appID string) subagent.Settings {
	return func(appID string) subagent.Settings {
		if apps == nil || appID == "" {
			return subagent.Settings{}
		}
		app, err := apps.Get(context.Background(), appID)
		if err != nil || app == nil || app.Definition == nil || app.Definition.Runtime == nil || app.Definition.Runtime.SubAgents == nil {
			return subagent.Settings{}
		}
		c := app.Definition.Runtime.SubAgents
		return subagent.Settings{
			MaxDepth:     c.MaxDepth,
			MaxParallel:  c.MaxParallel,
			MaxRuns:      c.MaxRuns,
			RunTimeout:   time.Duration(c.RunTimeout * float64(time.Second)),
			RunMaxTokens: c.RunMaxTokens,
		}
	}
}
