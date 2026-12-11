package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/hooks"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func newCompactorTestBus(t *testing.T) *sessionstore.Bus {
	t.Helper()
	paths := sessionstore.NewPaths(t.TempDir())
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths: paths, NumShards: 2, QueueCapPerShard: 4096,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond, Fsync: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := flusher.Start(); err != nil {
		t.Fatal(err)
	}
	bus, err := sessionstore.NewBus(sessionstore.BusConfig{
		Paths: paths, Flusher: flusher,
		EvictionInterval: time.Hour, StateIdleEvictAfter: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	})
	return bus
}

const seededMessageTokens = 3000

func seedMessages(t *testing.T, bus *sessionstore.Bus, sid string, n int) {
	t.Helper()
	ctx := context.Background()
	var seqs []uint64
	for i := 1; i <= n; i++ {
		role := "user"
		if i%2 == 0 {
			role = "assistant"
		}
		seq, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type:      sessionstore.EventUserMessage,
			SessionID: sid,
			Message: &sessionstore.MessagePayload{
				Role: role, Content: fmt.Sprintf("message number %d body text", i),
			},
		})
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		seqs = append(seqs, seq)
	}
	for i, seq := range seqs {
		if _, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type:      sessionstore.EventMessageTokens,
			SessionID: sid,
			MsgTokens: &sessionstore.MessageTokensPayload{Seq: seq, Tokens: seededMessageTokens},
		}); err != nil {
			t.Fatalf("seed tokens %d: %v", i, err)
		}
	}
}

func TestCompactor_TruncateEmitsDurableMarker(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "sess-compact-1"
	seedMessages(t, bus, sid, 8)

	c := newContextCompactor(bus, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := c.CompactSession(context.Background(), sid, "truncate", 2); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}

	st, err := bus.State(sid)
	if err != nil {
		t.Fatal(err)
	}
	snap := st.Snapshot()
	if snap.ContextCompaction == nil {
		t.Fatal("no ContextCompaction marker after compaction")
	}
	if snap.ContextCompaction.CutoffSeq != 6 {
		t.Errorf("cutoff = %d, want 6", snap.ContextCompaction.CutoffSeq)
	}
	if snap.ContextCompaction.Strategy != "truncate" {
		t.Errorf("strategy = %q, want truncate", snap.ContextCompaction.Strategy)
	}
	full, err := bus.Transcript(sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(full) < 8 {
		t.Errorf("durable transcript shrank to %d messages — compaction must preserve the log", len(full))
	}
	if !messagesContain(full, "message number 1") || !messagesContain(full, "message number 8") {
		t.Error("compaction destroyed history — first/last seeded message missing from durable transcript")
	}
	if len(snap.Messages) != 2 {
		t.Errorf("in-memory window = %d messages, want 2 (kept after cutoff seq 6)", len(snap.Messages))
	}
}

func messagesContain(msgs []sessionstore.Message, needle string) bool {
	for i := range msgs {
		if msgs[i].Content == needle || (len(msgs[i].Content) >= len(needle) && containsStr(msgs[i].Content, needle)) {
			return true
		}
	}
	return false
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestCompactor_SummarizeFallsBackWithoutLLM(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "sess-compact-2"
	seedMessages(t, bus, sid, 8)

	c := newContextCompactor(bus, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := c.CompactSession(context.Background(), sid, "summarize", 2); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	snap := mustSnap(t, bus, sid)
	if snap.ContextCompaction == nil {
		t.Fatal("no marker — summarize fallback did not compact")
	}
	if snap.ContextCompaction.Strategy != "truncate" {
		t.Errorf("strategy = %q, want truncate (fallback when no LLM)", snap.ContextCompaction.Strategy)
	}
}

func TestCompactor_NoOpOnShortSession(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "sess-compact-3"
	seedMessages(t, bus, sid, 2)

	c := newContextCompactor(bus, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := c.CompactSession(context.Background(), sid, "truncate", 10); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	snap := mustSnap(t, bus, sid)
	if snap.ContextCompaction != nil {
		t.Errorf("short session must not compact, got marker %+v", snap.ContextCompaction)
	}
}

func TestCompactor_HookActionFiresCompaction(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "sess-hook-compact"
	seedMessages(t, bus, sid, 8)

	c := newContextCompactor(bus, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	eng := hooks.New([]schema.Hook{{
		ID: "auto_compact", On: schema.HookEventTurnEnd,
		Condition: schema.HookCondition{Type: "always"},
		Action: schema.HookAction{Type: "compact_context", Params: map[string]any{
			"strategy": "truncate", "keep_last": 2,
		}},
	}}, hooks.ActionDeps{Compactor: c, Logger: discardActionLogger{}})
	eng.Async = false

	eng.Fire(context.Background(), schema.HookEventTurnEnd, nil, hooks.Payload{SessionID: sid})

	snap := mustSnap(t, bus, sid)
	if snap.ContextCompaction == nil {
		t.Fatal("compact_context hook did not produce a compaction marker (still a no-op)")
	}
	if snap.ContextCompaction.CutoffSeq != 6 {
		t.Errorf("cutoff = %d, want 6", snap.ContextCompaction.CutoffSeq)
	}
}

type discardActionLogger struct{}

func (discardActionLogger) Info(string, ...any)  {}
func (discardActionLogger) Warn(string, ...any)  {}
func (discardActionLogger) Error(string, ...any) {}

func mustSnap(t *testing.T, bus *sessionstore.Bus, sid string) sessionstore.SessionSnapshot {
	t.Helper()
	st, err := bus.State(sid)
	if err != nil {
		t.Fatal(err)
	}
	return st.Snapshot()
}

type userSecrets map[string]string

func (u userSecrets) GetForUser(userID, appID, key string) (string, bool) {
	v, ok := u[userID+":"+appID+"/"+key]
	return v, ok
}

func TestEmbeddedBrainAuth_TitlesAndSummariesUseTheUsersAppSecret(t *testing.T) {
	brain := schema.Brain{Provider: "openai", Config: map[string]any{"api_key": "{{secret.OPENAI_API_KEY}}", "base_url": "https://api.openai.com/v1"}}
	secrets := userSecrets{"u1:my-app/OPENAI_API_KEY": "sk-from-tide-secret-set"}

	if key, base := embeddedBrainAuth(brain, secrets, "my-app", "u1"); key != "sk-from-tide-secret-set" || base != "https://api.openai.com/v1" {
		t.Fatalf("got (%q, %q), want the user's app secret and the app's base_url", key, base)
	}
	if key, _ := embeddedBrainAuth(brain, secrets, "my-app", "u2"); key != "" {
		t.Fatalf("u2 got key %q, want none: the secret is u1's", key)
	}
	unset := schema.Brain{Provider: "openai", Config: map[string]any{"api_key": "{{env.OPENAI_API_KEY}}"}}
	if key, _ := embeddedBrainAuth(unset, secrets, "my-app", "u1"); key != "" {
		t.Fatalf("an unresolved placeholder went out as the key: %q", key)
	}
}
