package server

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestV1Conversations_AnAgentThatFailsIsReportedAsFailedNotCompleted(t *testing.T) {
	_, bus, _, _, cleanup := setupBridge(t)
	defer cleanup()
	d := previewTestDaemon()
	d.sessionStore = bus
	d.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	appendEv := func(ev sessionstore.Event) uint64 {
		seq, err := bus.AppendDurable(ctx, ev)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	start := func(sid string) {
		appendEv(sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "support", UserID: "ada", Meta: &sessionstore.MetaPayload{Workdir: t.TempDir()}})
	}
	start("conv-fails-1")
	asked := appendEv(sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: "conv-fails-1", AppID: "support", UserID: "ada", Message: &sessionstore.MessagePayload{Role: "user", Content: "fais le point"}})
	retry := true
	appendEv(sessionstore.Event{Type: sessionstore.EventError, SessionID: "conv-fails-1", AppID: "support", UserID: "ada",
		Error: &sessionstore.ErrorPayload{Code: "rate_limited", Message: "Le modèle est très demandé, réessayez dans une minute.", Retry: &retry, Source: "turn"}})
	start("conv-works-1")
	ok := appendEv(sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: "conv-works-1", AppID: "support", UserID: "ada", Message: &sessionstore.MessagePayload{Role: "user", Content: "bonjour"}})
	appendEv(sessionstore.Event{Type: sessionstore.EventError, SessionID: "conv-works-1", AppID: "support", UserID: "ada",
		Error: &sessionstore.ErrorPayload{Code: "timeout", Message: "old", Source: "turn"}})
	appendEv(sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: "conv-works-1", AppID: "support", UserID: "ada", Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Bonjour !"}})

	req := httptest.NewRequest("GET", "/", nil)
	out := d.v1Await(req, "conv-fails-1", asked, "", 10)
	failure, _ := out["error"].(map[string]any)
	if out["status"] != "failed" || failure["code"] != "rate_limited" || failure["retryable"] != true || !strings.Contains(failure["message"].(string), "réessayez") {
		t.Fatalf("a failed agent was not reported as failed: %v", out)
	}
	if view := d.v1ConversationView("conv-fails-1", "support"); view["status"] != "failed" || view["last_error"] == nil {
		t.Fatalf("the conversation does not show its failure: %v", view)
	}
	out = d.v1Await(req, "conv-works-1", ok, "", 10)
	if out["status"] != "completed" || out["reply"] != "Bonjour !" || out["error"] != nil {
		t.Fatalf("an error followed by a reply must read as completed: %v", out)
	}
}
