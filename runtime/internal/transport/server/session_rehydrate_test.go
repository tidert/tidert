package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/pkg/harness"
)

func attachRunner(d *Daemon, exec func(context.Context, harness.TurnInput) error) *sessionRunner {
	r := newSessionRunner(exec, time.Minute, d.logger)
	r.queuedHook = d.onTurnQueued
	r.dequeuedHook = d.onTurnDequeued
	d.sessionRunner = r
	return r
}

func seedOrphan(d *Daemon, sid, cid, msg string, attachments int) {
	d.onTurnQueued(harness.TurnInput{
		AppID: "a", SessionID: sid, UserID: "u",
		ClientMessageID: cid, Message: msg, AttachmentCount: attachments,
	}, 1)
}

func waitRan(t *testing.T, mu *sync.Mutex, ran *[]string, n int, what string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		mu.Lock()
		got := len(*ran)
		mu.Unlock()
		if got >= n {
			return
		}
		select {
		case <-deadline:
			mu.Lock()
			t.Fatalf("%s: ran=%v, want %d entries", what, *ran, n)
			mu.Unlock()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestRehydrate_ReExecutesOrphanTextInOrder(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()
	var mu sync.Mutex
	var ran []string
	attachRunner(d, func(_ context.Context, in harness.TurnInput) error {
		mu.Lock()
		ran = append(ran, in.ClientMessageID)
		mu.Unlock()
		return nil
	})

	seedOrphan(d, "s1", "c1", "un", 0)
	seedOrphan(d, "s1", "c2", "deux", 0)
	if q := queueOf(t, d, "s1"); len(q) != 2 {
		t.Fatalf("seed: projection has %d rows, want 2", len(q))
	}

	d.rehydrateQueue("s1", "a", "u", "jwt")

	waitRan(t, &mu, &ran, 2, "both orphans re-run")
	mu.Lock()
	defer mu.Unlock()
	if ran[0] != "c1" || ran[1] != "c2" {
		t.Fatalf("ran = %v, want [c1 c2] (FIFO)", ran)
	}
}

func TestRehydrate_IsOneShot(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()
	var mu sync.Mutex
	var ran []string
	attachRunner(d, func(_ context.Context, in harness.TurnInput) error {
		mu.Lock()
		ran = append(ran, in.ClientMessageID)
		mu.Unlock()
		return nil
	})

	seedOrphan(d, "s1", "c1", "un", 0)

	d.rehydrateQueue("s1", "a", "u", "jwt")
	d.rehydrateQueue("s1", "a", "u", "jwt")
	d.rehydrateQueue("s1", "a", "u", "jwt")

	waitRan(t, &mu, &ran, 1, "orphan re-run once")
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 1 {
		t.Fatalf("ran = %v, want exactly 1 (guard failed → double execution)", ran)
	}
}

func TestRehydrate_DropsOrphanWithAttachments(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()
	var mu sync.Mutex
	var ran []string
	attachRunner(d, func(_ context.Context, in harness.TurnInput) error {
		mu.Lock()
		ran = append(ran, in.ClientMessageID)
		mu.Unlock()
		return nil
	})

	seedOrphan(d, "s1", "c1", "avec image", 2)
	seedOrphan(d, "s1", "c2", "texte", 0)

	d.rehydrateQueue("s1", "a", "u", "jwt")

	waitRan(t, &mu, &ran, 1, "text orphan re-run")
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 1 || ran[0] != "c2" {
		t.Fatalf("ran = %v, want [c2] only — the attachment message must be dropped, not sent stripped", ran)
	}
}

func TestRehydrate_SkipsWhenTurnRunning(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()
	var mu sync.Mutex
	var ran []string
	release := make(chan struct{})
	running := make(chan struct{})
	var once sync.Once
	r := attachRunner(d, func(_ context.Context, in harness.TurnInput) error {
		mu.Lock()
		ran = append(ran, in.ClientMessageID)
		mu.Unlock()
		if in.ClientMessageID == "live" {
			once.Do(func() { close(running) })
			<-release
		}
		return nil
	})

	r.SubmitUserTurn(harness.TurnInput{AppID: "a", SessionID: "s1", ClientMessageID: "live"},
		func() (uint64, error) { return 1, nil })
	<-running

	seedOrphan(d, "s1", "c1", "orphan", 0)
	d.rehydrateQueue("s1", "a", "u", "jwt")

	time.Sleep(150 * time.Millisecond)
	close(release)
	mu.Lock()
	defer mu.Unlock()
	for _, id := range ran {
		if id == "c1" {
			t.Fatalf("recovery ran while a turn was live: %v", ran)
		}
	}
}

func TestRehydrate_DoesNotBurnOneShotWhileRunning(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()
	var mu sync.Mutex
	var ran []string
	release := make(chan struct{})
	running := make(chan struct{})
	var once sync.Once
	r := attachRunner(d, func(_ context.Context, in harness.TurnInput) error {
		mu.Lock()
		ran = append(ran, in.ClientMessageID)
		mu.Unlock()
		if in.ClientMessageID == "live" {
			once.Do(func() { close(running) })
			<-release
		}
		return nil
	})

	_, _, _, err := r.SubmitUserTurn(harness.TurnInput{AppID: "a", SessionID: "s1", ClientMessageID: "live"},
		func() (uint64, error) { return 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	<-running

	seedOrphan(d, "s1", "c1", "orphan", 0)
	// Called while live turn is running: must skip without permanently burning the one-shot guard.
	d.rehydrateQueue("s1", "a", "u", "jwt")

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for r.IsRunning("s1") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	d.rehydrateQueue("s1", "a", "u", "jwt")
	waitRan(t, &mu, &ran, 2, "live + rehydrated orphan after live finished")
}

func TestDeleteQueueEntry_CancelsOrphanedPostRestartEntry(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()
	// Fresh runner after daemon restart: in-memory runner queue is empty,
	// while sessionStore projection holds pre-restart queued messages.
	attachRunner(d, func(_ context.Context, _ harness.TurnInput) error { return nil })

	_, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventSessionStarted,
		SessionID: "s1",
		AppID:     "a",
		UserID:    "u",
	})
	if err != nil {
		t.Fatal(err)
	}
	seedOrphan(d, "s1", "cmsg_1", "qu'est que tu fais ?", 0)
	seedOrphan(d, "s1", "cmsg_2", "tu faisais quoi ??", 0)
	seedOrphan(d, "s1", "cmsg_3", "troisieme", 0)

	q := queueOf(t, d, "s1")
	if len(q) != 3 {
		t.Fatalf("seed queue len = %d, want 3", len(q))
	}
	firstQueueID := q[0].ID

	r := chi.NewRouter()
	r.Delete("/api/apps/{app_id}/sessions/{session_id}/queue/{entry_id}", d.deleteQueueEntry)
	r.Post("/api/apps/{app_id}/sessions/{session_id}/queue/clear", d.clearQueue)

	// 1. Delete first orphaned entry by its queue UUID (exact path called by DELETE /v1/conversations/{id}/queue/{entry}).
	req := httptest.NewRequest(http.MethodDelete, "/api/apps/a/sessions/s1/queue/"+firstQueueID, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d body = %s", rec.Code, rec.Body.String())
	}
	var delResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &delResp); err != nil {
		t.Fatal(err)
	}
	if cancelled, _ := delResp["cancelled"].(bool); !cancelled {
		t.Fatalf("expected cancelled=true for orphaned post-restart entry, got %v", delResp)
	}

	afterFirst := queueOf(t, d, "s1")
	if len(afterFirst) != 2 || afterFirst[0].CorrelationID != "cmsg_2" {
		t.Fatalf("after deleting first orphan: %+v", afterFirst)
	}

	// 2. Clear remaining orphaned entries via POST /queue/clear.
	clearReq := httptest.NewRequest(http.MethodPost, "/api/apps/a/sessions/s1/queue/clear", nil)
	clearRec := httptest.NewRecorder()
	r.ServeHTTP(clearRec, clearReq)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("POST /queue/clear status = %d body = %s", clearRec.Code, clearRec.Body.String())
	}
	if afterClear := queueOf(t, d, "s1"); len(afterClear) != 0 {
		t.Fatalf("after clearing orphaned queue, expected empty queue, got %+v", afterClear)
	}
}
