package hostwire

import (
	"context"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/subagent"
)

type agentManagerAdapter struct{ m *subagent.Manager }

func (a agentManagerAdapter) Spawn(ctx context.Context, req agentrun.AgentSpawnRequest) (string, error) {
	return a.m.Spawn(ctx, subagent.SpawnRequest{
		AppID:          req.AppID,
		RootSession:    req.RootSession,
		UserID:         req.UserID,
		UserJWT:        req.UserJWT,
		AgentID:        req.AgentID,
		Task:           req.Task,
		MemorySeed:     req.MemorySeed,
		ParentRunID:    req.ParentRunID,
		ParentCallID:   req.ParentCallID,
		InheritContext: req.InheritContext,
	})
}

func (a agentManagerAdapter) Wait(ctx context.Context, root, runID string, secs float64) (agentrun.AgentSnapshot, error) {
	s, err := a.m.Wait(ctx, root, runID, secsToDur(secs))
	return toMetaSnap(s), err
}

func (a agentManagerAdapter) WaitAll(ctx context.Context, root string, ids []string, secs float64) ([]agentrun.AgentSnapshot, error) {
	snaps, err := a.m.WaitAll(ctx, root, ids, secsToDur(secs))
	out := make([]agentrun.AgentSnapshot, len(snaps))
	for i, s := range snaps {
		out[i] = toMetaSnap(s)
	}
	return out, err
}

func (a agentManagerAdapter) Status(root, runID string) (agentrun.AgentSnapshot, error) {
	s, err := a.m.Status(root, runID)
	return toMetaSnap(s), err
}

func (a agentManagerAdapter) List(root string) []agentrun.AgentSnapshot {
	snaps := a.m.List(root)
	out := make([]agentrun.AgentSnapshot, len(snaps))
	for i, s := range snaps {
		out[i] = toMetaSnap(s)
	}
	return out
}

func (a agentManagerAdapter) SpawnBatch(ctx context.Context, reqs []agentrun.AgentSpawnRequest) ([]string, error) {
	batch := make([]subagent.SpawnRequest, len(reqs))
	for i, r := range reqs {
		batch[i] = subagent.SpawnRequest{
			AppID: r.AppID, RootSession: r.RootSession, UserID: r.UserID,
			UserJWT: r.UserJWT, AgentID: r.AgentID, Task: r.Task,
			MemorySeed: r.MemorySeed, ParentRunID: r.ParentRunID, ParentCallID: r.ParentCallID,
			InheritContext: r.InheritContext,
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

func toMetaSnap(s subagent.Snapshot) agentrun.AgentSnapshot {
	return agentrun.AgentSnapshot{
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

var _ agentrun.AgentManager = agentManagerAdapter{}

type skillContentAdapter struct{ inner agentrun.SkillLoader }

func (a skillContentAdapter) Load(ctx context.Context, appID, userID, command string) (agentrun.SkillContent, error) {
	e, err := a.inner.Load(ctx, appID, userID, command)
	if err != nil {
		return agentrun.SkillContent{}, err
	}
	return agentrun.SkillContent{Command: e.Command, Description: e.Description, Content: e.Content, Dir: e.Dir}, nil
}
