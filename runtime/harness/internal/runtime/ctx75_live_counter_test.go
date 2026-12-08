package runtime_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/tokencount"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestCTX75_LiveOutputTokenCounterStreams(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-live")

	deltas := []string{"Hello, ", "world", "! Here are a few more tokens."}
	chunks := []*llm.ChatChunk{
		{Delta: deltas[0]},
		{Delta: deltas[1]},
		{Delta: deltas[2]},
		{FinishReason: "stop"},
	}
	ss := newStreamingStub(chunks...)
	e := newEngine(t, apps, sess, ss)
	e.Streaming = true

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-live", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var counts []int
	builder := sessionstore.NewEnvelopeBuilder("inst", nil)
	for i := range sess.events {
		ev := &sess.events[i]
		if ev.Type != sessionstore.EventAssistantDelta {
			continue
		}
		if ev.LiveOutputTokens <= 0 {
			t.Errorf("delta carries no live token count (=%d)", ev.LiveOutputTokens)
		}

		if env := builder.Build(ev); env.LiveOutputTokens != ev.LiveOutputTokens {
			t.Errorf("envelope dropped the live count: env=%d ev=%d", env.LiveOutputTokens, ev.LiveOutputTokens)
		}
		counts = append(counts, ev.LiveOutputTokens)
	}

	if len(counts) != 3 {
		t.Fatalf("expected 3 delta counts, got %d (%v)", len(counts), counts)
	}

	// The count is the exact token count of the text streamed so far when a
	// tokenizer is available offline: it never goes down, and two chunks can
	// share tokens, so it may stay level for a short chunk.
	for i := 1; i < len(counts); i++ {
		if counts[i] < counts[i-1] {
			t.Errorf("live counter went down: %v", counts)
		}
	}
	full := strings.Join(deltas, "")
	want, exact := tokencount.OfflineExactCount(full, app.Definition.Agents[0].Brain.Model)
	if !exact {
		want = 0
		for _, d := range deltas {
			want += (len(d) + 3) / 4
		}
	}
	if counts[len(counts)-1] != want {
		t.Errorf("final live count = %d, want %d for the whole answer (exact=%v)", counts[len(counts)-1], want, exact)
	}
}
