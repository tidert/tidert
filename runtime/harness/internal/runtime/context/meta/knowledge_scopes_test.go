package meta

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

type knowledgeCall struct{ user, app string }

func recordingSearcher(calls *[]knowledgeCall, byApp map[string][]KnowledgeHit) KnowledgeSearcher {
	return func(_ context.Context, userID, appID, _ string, _ int) ([]KnowledgeHit, error) {
		*calls = append(*calls, knowledgeCall{userID, appID})
		return byApp[appID], nil
	}
}

func knowledgeHits(t *testing.T, out runtime.ToolOutcome) []KnowledgeHit {
	t.Helper()
	if out.Status != "completed" || len(out.Parts) == 0 {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	var body struct {
		Hits []KnowledgeHit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(out.Parts[0].Text), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return body.Hits
}

func knowledgeInvocation(sessionID string) runtime.ToolInvocation {
	return runtime.ToolInvocation{
		Name: "knowledge.search", AppID: "fluxrt-code", UserID: "alice", SessionID: sessionID,
		Args: map[string]any{"query": "release process", "top_k": 2},
	}
}

func TestKnowledge_NormalAgentSearchesOnlyItsOwnBases(t *testing.T) {
	var calls []knowledgeCall
	byApp := map[string][]KnowledgeHit{
		"fluxrt-code": {{Text: "own", Source: "a.md", Score: 0.4}},
		"channel-x":   {{Text: "channel", Source: "b.md", Score: 0.9}},
	}
	for name, m := range map[string]*MetaDispatcher{
		"no hook":             {KnowledgeSearch: recordingSearcher(&calls, byApp)},
		"hook, not in a team": {KnowledgeSearch: recordingSearcher(&calls, byApp), KnowledgeScopes: func(string) []string { return nil }},
	} {
		calls = nil
		hits := knowledgeHits(t, m.handleKnowledge(context.Background(), knowledgeInvocation("solo")))
		if len(calls) != 1 || calls[0] != (knowledgeCall{"alice", "fluxrt-code"}) {
			t.Fatalf("%s: a normal agent must search exactly its own bases, got %v", name, calls)
		}
		if len(hits) != 1 || hits[0].Text != "own" {
			t.Fatalf("%s: a normal agent's results must be unchanged, got %+v", name, hits)
		}
	}
}

func TestKnowledge_ChannelMemberAlsoSearchesTheChannelsBases(t *testing.T) {
	var calls []knowledgeCall
	m := &MetaDispatcher{
		KnowledgeSearch: recordingSearcher(&calls, map[string][]KnowledgeHit{
			"fluxrt-code": {{Text: "own", Source: "a.md", Score: 0.4}},
			"channel-x":   {{Text: "channel best", Source: "b.md", Score: 0.9}, {Text: "channel low", Source: "c.md", Score: 0.1}},
		}),
		KnowledgeScopes: func(sid string) []string {
			if sid == "member" {
				return []string{"channel-x", "fluxrt-code"}
			}
			return nil
		},
	}
	hits := knowledgeHits(t, m.handleKnowledge(context.Background(), knowledgeInvocation("member")))
	if len(calls) != 2 || calls[1] != (knowledgeCall{"alice", "channel-x"}) {
		t.Fatalf("a member must search its own bases then the channel's, once each, got %v", calls)
	}
	if len(hits) != 2 || hits[0].Text != "channel best" || hits[1].Text != "own" {
		t.Fatalf("results are merged by score and capped to top_k, got %+v", hits)
	}
}
