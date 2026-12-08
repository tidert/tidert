package meta

import (
	"context"
	"errors"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

type askRecord struct{ app, agent, session string }

type recordingMessenger struct {
	AgentMessenger
	asks []askRecord
}

func (r *recordingMessenger) Ask(_ context.Context, _, _, _, _, _, targetApp, targetAgent, targetSession, _ string, _ int, _ bool) (string, string, string, error) {
	r.asks = append(r.asks, askRecord{targetApp, targetAgent, targetSession})
	return "m1", "delivered", "", nil
}

func askCall(args map[string]any) runtime.ToolInvocation {
	args["question"] = "review the PR"
	return runtime.ToolInvocation{Name: "ask_agent", AppID: "chat", UserID: "alice", SessionID: "s1", Args: args}
}

func TestAskAgent_ToResolvesTheIdentityInTheCallersWorkspace(t *testing.T) {
	rec := &recordingMessenger{}
	var asked []string
	m := &MetaDispatcher{
		AgentMessenger: rec,
		IdentityResolver: func(_ context.Context, userID, handle string) (string, string, error) {
			asked = append(asked, userID+"|"+handle)
			if handle == "@lea" {
				return "fluxrt-code", "reviewer", nil
			}
			return "", "", errors.New("not found")
		},
	}
	out := m.handleAskAgent(context.Background(), askCall(map[string]any{"to": "@lea"}))
	if out.Status != "completed" || len(rec.asks) != 1 || rec.asks[0] != (askRecord{"fluxrt-code", "reviewer", ""}) {
		t.Fatalf("@lea must reach its app and agent: %+v %+v", out, rec.asks)
	}
	if len(asked) != 1 || asked[0] != "alice|@lea" {
		t.Fatalf("the handle is resolved for the calling user, got %v", asked)
	}
	if out := m.handleAskAgent(context.Background(), askCall(map[string]any{"to": "@nobody"})); out.Status != "errored" {
		t.Fatalf("an unknown name is an error, got %+v", out)
	}
}

func TestAskAgent_AppIDStillWorksExactlyAsBefore(t *testing.T) {
	rec := &recordingMessenger{}
	calls := 0
	m := &MetaDispatcher{
		AgentMessenger:   rec,
		IdentityResolver: func(context.Context, string, string) (string, string, error) { calls++; return "x", "", nil },
	}
	m.handleAskAgent(context.Background(), askCall(map[string]any{"app_id": "fluxrt-docx", "to": "@lea"}))
	if calls != 0 || len(rec.asks) != 1 || rec.asks[0].app != "fluxrt-docx" {
		t.Fatalf("an explicit app_id wins and never consults the directory: calls=%d asks=%+v", calls, rec.asks)
	}
	noDir := &MetaDispatcher{AgentMessenger: &recordingMessenger{}}
	if out := noDir.handleAskAgent(context.Background(), askCall(map[string]any{"to": "@lea"})); out.Status != "errored" {
		t.Fatalf("without a directory, a name cannot be resolved: %+v", out)
	}
}
