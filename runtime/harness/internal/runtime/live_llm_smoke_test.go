//go:build live

package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

func TestLive_SmokeReplies(t *testing.T) {
	f := liveSetup(t)
	f.runLive(t, "Say hello in exactly 3 words.")

	text := finalAssistantText(f)
	if text == "" {
		t.Fatal("no assistant text returned")
	}
	if !strings.Contains(strings.ToLower(text), "hello") {
		t.Errorf("expected 'hello' in reply, got : %q", text)
	}
}

func TestLive_SmokeNoToolNeeded(t *testing.T) {
	f := liveSetup(t)
	f.runLive(t, "What is 2 + 2 ? Just say the number.")

	for toolName := range map[string]bool{
		"filesystem.read": true, "filesystem.write": true,
		"filesystem.ls": true, "filesystem.grep": true,
	} {
		assertToolNotCalled(t, f, toolName)
	}
	assertSemantic(t, f, "4", "four")
}

func TestLive_SmokeEmptyPrompt(t *testing.T) {
	f := liveSetup(t)
	f.runLive(t, "")

	got := finalAssistantText(f)
	if got == "" {
		t.Error("LLM produced no reply for empty prompt")
	}
}

func TestLive_SmokeLongPrompt(t *testing.T) {
	f := liveSetup(t)
	long := strings.Repeat("Here is some filler content. ", 200) +
		"\n\nNow reply with exactly the word 'acknowledged'."
	f.runLive(t, long)
	assertSemantic(t, f, "acknowledged")
}

func TestLive_SmokeCancellation(t *testing.T) {
	f := liveSetup(t)
	f.injectUser(t, "Write a 1000-word essay about the history of computing.")

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	type result struct {
		err error
	}
	done := make(chan result, 1)
	go func() {
		_, err := f.engine.Run(ctx, dgruntime.TurnInput{
			AppID: "live-app", SessionID: "live-sess", UserID: "test-user",
			UserJWT: f.userJWT,
		})
		done <- result{err}
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case r := <-done:
		if r.err == nil {
			t.Fatal("expected cancellation error")
		}
		if !strings.Contains(strings.ToLower(r.err.Error()), "context") &&
			!strings.Contains(strings.ToLower(r.err.Error()), "cancel") {
			t.Errorf("error doesn't look like cancellation : %v", r.err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}
