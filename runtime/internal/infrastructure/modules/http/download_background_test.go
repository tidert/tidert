package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/background"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/meta"
)

// moduleDispatcher routes a ToolInvocation straight to this Module's real
// download handler - the same one production traffic hits - so the tests
// below exercise the actual code path (real network I/O, real file write)
// instead of a stand-in.
type moduleDispatcher struct{ m *Module }

func (d *moduleDispatcher) Dispatch(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	raw, err := json.Marshal(call.Args)
	if err != nil {
		return runtime.ToolOutcome{Status: "errored", Error: err.Error()}
	}
	r, derr := d.m.download(ctx, raw)
	if derr != nil || !r.Success {
		errMsg := r.Error
		if errMsg == "" && derr != nil {
			errMsg = derr.Error()
		}
		return runtime.ToolOutcome{Status: "errored", Error: errMsg}
	}
	note := ""
	if data, ok := r.Data.(map[string]any); ok {
		note, _ = data["note"].(string)
	}
	return runtime.ToolOutcome{Status: "completed", Parts: []sessionstore.MessagePart{{Type: "text", Text: note}}}
}

// TestBackgroundDownload_ForcedDetachesAndNotifies wires the REAL Module,
// background.Manager and PromotingDispatcher exactly as bootstrap.go does in
// production, points a real download at an httptest server, and proves the
// full path an agent actually depends on: background=true returns instantly
// (not after the download finishes), the file lands correctly on disk, and a
// completion notification is enqueued for the session once it's done.
func TestBackgroundDownload_ForcedDetachesAndNotifies(t *testing.T) {
	payload := strings.Repeat("fluxrt-background-download-", 200) // ~6KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond) // slow enough to prove we didn't wait for it
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	m := mustInit(t, true)
	disp := &moduleDispatcher{m: m}
	mgr := background.New()
	mgr.AttachDispatcher(disp)
	pd := background.NewPromotingDispatcher(disp, mgr, 5*time.Second)

	wd := t.TempDir()
	pp := workdir.NewPolicy(workdir.Options{Root: wd, Home: t.TempDir()})
	ctx := workdir.WithPathPolicy(context.Background(), pp)

	const sessionID = "bg-download-session"
	start := time.Now()
	out := pd.Dispatch(ctx, runtime.ToolInvocation{
		Name:      "http.download",
		SessionID: sessionID,
		Args:      map[string]any{"url": srv.URL + "/asset.bin", "background": true},
	})
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("Dispatch blocked %s waiting on a 200ms download - background=true should return immediately", elapsed)
	}
	taskID, _ := out.Metadata["promoted_task_id"].(string)
	if taskID == "" {
		t.Fatalf("no task_id in promoted outcome: %+v", out)
	}

	// Poll Status, not Wait: Wait registers as a waiter, and runTask only
	// enqueues a completion notification when NO ONE is actively waiting
	// (an active waiter already gets the result directly) - see
	// TestPromote_FastIsTransparent's same note in autopromote_test.go.
	// Waiting here would legitimately suppress the very notification this
	// test is trying to observe.
	deadline := time.Now().Add(3 * time.Second)
	var st meta.BackgroundStatus
	for {
		var err error
		st, err = mgr.Status(context.Background(), sessionID, taskID)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task still running after 3s")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st.State != "completed" {
		t.Fatalf("task state = %q, err=%q", st.State, st.Error)
	}

	got, err := os.ReadFile(filepath.Join(wd, "downloads", "asset.bin"))
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != payload {
		t.Fatalf("downloaded content mismatch: got %d bytes, want %d", len(got), len(payload))
	}

	notesDeadline := time.Now().Add(2 * time.Second)
	for len(mgr.DrainNotificationsPeek(sessionID)) == 0 {
		if time.Now().After(notesDeadline) {
			t.Fatal("no completion notification enqueued for the session")
		}
		time.Sleep(20 * time.Millisecond)
	}
	notes := mgr.DrainNotifications(sessionID)
	if len(notes) != 1 || notes[0].Status != "completed" {
		t.Fatalf("unexpected notifications: %+v", notes)
	}
}

// TestBackgroundDownload_AutoPromotesWithoutFlag proves the safety net: a
// slow download that never set background=true still detaches once it
// outruns the (test-shortened) promote threshold, instead of hanging the
// turn indefinitely.
func TestBackgroundDownload_AutoPromotesWithoutFlag(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = w.Write([]byte("slow-payload"))
	}))
	defer srv.Close()

	m := mustInit(t, true)
	disp := &moduleDispatcher{m: m}
	mgr := background.New()
	mgr.AttachDispatcher(disp)
	pd := background.NewPromotingDispatcher(disp, mgr, 80*time.Millisecond)

	wd := t.TempDir()
	pp := workdir.NewPolicy(workdir.Options{Root: wd, Home: t.TempDir()})
	ctx := workdir.WithPathPolicy(context.Background(), pp)

	start := time.Now()
	out := pd.Dispatch(ctx, runtime.ToolInvocation{
		Name:      "http.download",
		SessionID: "bg-download-auto",
		Args:      map[string]any{"url": srv.URL + "/never-flagged.bin"},
	})
	elapsed := time.Since(start)
	if elapsed < 80*time.Millisecond || elapsed > 400*time.Millisecond {
		t.Fatalf("Dispatch took %s, want ~80ms threshold (blocking request never released)", elapsed)
	}
	if out.Metadata["promoted"] != true {
		t.Fatalf("expected auto-promotion without the background flag, got %+v", out)
	}

	taskID, _ := out.Metadata["promoted_task_id"].(string)
	close(release) // let the handler respond so the task can actually finish
	if _, err := mgr.Wait(context.Background(), "bg-download-auto", taskID, 3); err != nil {
		t.Fatalf("wait for promoted task to finish: %v", err)
	}
	// Now safe for t.TempDir()'s cleanup to remove wd - the background
	// goroutine, which outlives Dispatch's return by design, is done writing.
}
