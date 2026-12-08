package runtime_test

import (
	"context"
	"strings"
	"testing"

	runtimepkg "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func runEmptyReplyTurn(t *testing.T, responses []*llm.ChatResponse) (*projectingSessions, *stubLLM) {
	t.Helper()
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-1")
	lc := &stubLLM{responses: responses}
	e := newEngine(t, apps, sess, lc)
	if _, err := e.Run(context.Background(), runtimepkg.TurnInput{AppID: "app-1", SessionID: "sess-1", UserID: "u"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return sess, lc
}

func assistantTexts(sess *projectingSessions) []string {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	var out []string
	for _, ev := range sess.events {
		if ev.Type == sessionstore.EventAssistantMessage && ev.Message != nil {
			out = append(out, ev.Message.Content)
		}
	}
	return out
}

func TestEmptyReplyWithReasoning_AsksOnceForVisibleAnswer(t *testing.T) {
	sess, lc := runEmptyReplyTurn(t, []*llm.ChatResponse{
		{Content: "", ReasoningContent: "POMME"},
		{Content: "POMME"},
	})
	if lc.calls != 2 {
		t.Fatalf("llm calls = %d, want 2", lc.calls)
	}
	last := lc.allGots[1].Messages
	found := false
	for _, m := range last {
		if strings.Contains(m.Content, "empty_reply") {
			found = true
		}
	}
	if !found {
		t.Fatalf("second call carries no empty-reply directive")
	}
	texts := assistantTexts(sess)
	if len(texts) != 1 || texts[0] != "POMME" {
		t.Fatalf("assistant messages = %q, want only the visible answer", texts)
	}
}

func TestEmptyReplyWithReasoning_SecondEmptyIsAccepted(t *testing.T) {
	_, lc := runEmptyReplyTurn(t, []*llm.ChatResponse{
		{Content: "", ReasoningContent: "thinking"},
		{Content: "", ReasoningContent: "still nothing to say"},
		{Content: "should never be asked"},
	})
	if lc.calls != 2 {
		t.Fatalf("llm calls = %d, want 2 (one nudge only)", lc.calls)
	}
}

func TestEmptyReplyWithoutReasoning_EndsTurnUntouched(t *testing.T) {
	_, lc := runEmptyReplyTurn(t, []*llm.ChatResponse{
		{Content: ""},
		{Content: "should never be asked"},
	})
	if lc.calls != 1 {
		t.Fatalf("llm calls = %d, want 1", lc.calls)
	}
}
