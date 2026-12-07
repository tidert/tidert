package meta

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
)

// KnowledgeHit is one retrieved passage returned to the agent.
type KnowledgeHit struct {
	Text   string  `json:"text"`
	Source string  `json:"source"`
	Score  float32 `json:"score"`
}

// KnowledgeSearcher resolves and searches the knowledge bases GRANTED to this
// (userID, appID) — resolved server-side from the authenticated caller, never
// from the agent's arguments. This is the multi-tenant guarantee: an agent can
// only ever reach knowledge in a workspace the caller belongs to.
type KnowledgeSearcher func(ctx context.Context, userID, appID, query string, topK int) ([]KnowledgeHit, error)

func IsKnowledgeTool(canonical string) bool {
	return canonical == "knowledge.search" || canonical == "knowledge_search"
}

func (m *MetaDispatcher) handleKnowledge(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.KnowledgeSearch == nil {
		return runtime.ToolOutcome{Status: "errored", Error: "knowledge search not wired"}
	}
	var p struct {
		Query string `json:"query"`
		TopK  int    `json:"top_k"`
	}
	_ = json.Unmarshal(rawArgs(call.Args), &p)
	if strings.TrimSpace(p.Query) == "" {
		return runtime.ToolOutcome{Status: "errored", Error: "query is required"}
	}
	if p.TopK <= 0 {
		p.TopK = 5
	}
	hits, err := m.KnowledgeSearch(ctx, call.UserID, call.AppID, p.Query, p.TopK)
	if err != nil {
		return runtime.ToolOutcome{Status: "errored", Error: err.Error()}
	}
	if extra := m.extraKnowledgeScopes(call); len(extra) > 0 {
		groups := [][]KnowledgeHit{hits}
		for _, app := range extra {
			more, merr := m.KnowledgeSearch(ctx, call.UserID, app, p.Query, p.TopK)
			if merr != nil {
				continue
			}
			groups = append(groups, more)
		}
		hits = FairMerge(groups, p.TopK)
	}
	if len(hits) == 0 {
		return jsonOutcome(map[string]any{"hits": []any{}, "note": "no knowledge base is attached to this agent, or nothing matched"})
	}
	return jsonOutcome(map[string]any{"hits": hits})
}

func (m *MetaDispatcher) extraKnowledgeScopes(call runtime.ToolInvocation) []string {
	if m.KnowledgeScopes == nil || call.SessionID == "" {
		return nil
	}
	var out []string
	for _, app := range m.KnowledgeScopes(call.SessionID) {
		if app != "" && app != call.AppID {
			out = append(out, app)
		}
	}
	return out
}

func rawArgs(args map[string]any) json.RawMessage {
	b, _ := json.Marshal(args)
	return b
}
