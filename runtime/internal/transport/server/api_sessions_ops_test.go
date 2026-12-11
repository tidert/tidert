package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func seedConversation(t *testing.T, h *apiHarness, sid string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := h.bus.AppendDurable(context.Background(), sessionstore.Event{
			Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "app-1", UserID: "user-A",
			Message: &sessionstore.MessagePayload{Role: "user", Content: fmt.Sprintf("q%d", i)},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.bus.AppendDurable(context.Background(), sessionstore.Event{
			Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "app-1", UserID: "user-A",
			Message: &sessionstore.MessagePayload{Role: "assistant", Content: fmt.Sprintf("a%d", i)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.flusher.Flush(ctx)
}

func TestAPI_ForkSession(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"Original"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)

	seedConversation(t, h, sid, 3)

	code, body = h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/fork", "user-A", `{}`)
	if code != http.StatusCreated {
		t.Fatalf("fork: %d %s", code, body)
	}
	var fr map[string]any
	decodeBody(t, body, &fr)

	newSid, _ := fr["new_session_id"].(string)
	if newSid == "" || newSid == sid {
		t.Fatalf("bad new_session_id: %v", fr)
	}
	if fr["forked_from"] != sid {
		t.Fatalf("forked_from=%v want %s", fr["forked_from"], sid)
	}
	if fr["forked"] != true {
		t.Fatalf("forked flag=%v", fr["forked"])
	}
	if mc, _ := fr["message_count"].(float64); mc != 6 {
		t.Fatalf("message_count=%v want 6", fr["message_count"])
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.flusher.Flush(ctx)

	st, err := h.bus.State(newSid)
	if err != nil {
		t.Fatal(err)
	}
	st.RLock()
	title, owner := st.Title, st.UserID
	st.RUnlock()
	if !strings.HasPrefix(title, "Fork of ") {
		t.Fatalf("fork title=%q", title)
	}
	if owner != "user-A" {
		t.Fatalf("fork owner=%q", owner)
	}
	tr, err := h.bus.Transcript(newSid)
	if err != nil {
		t.Fatal(err)
	}
	var users, assts int
	for i := range tr {
		switch tr[i].Role {
		case "user":
			users++
		case "assistant":
			assts++
		}
	}
	if users != 3 || assts != 3 {
		t.Fatalf("fork transcript users=%d assts=%d want 3/3", users, assts)
	}

	src, _ := h.bus.State(sid)
	src.RLock()
	srcTitle := src.Title
	src.RUnlock()
	if srcTitle != "Original" {
		t.Fatalf("source title mutated: %q", srcTitle)
	}
}

func TestAPI_ForkSession_CrossUserDenied(t *testing.T) {
	h := newAPIHarness(t)
	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"Mine"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)
	seedConversation(t, h, sid, 1)

	code, _ = h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/fork", "user-B", `{}`)
	if code != http.StatusForbidden {
		t.Fatalf("cross-user fork status=%d want 403", code)
	}
}

func TestAPI_ForkSession_NotFound(t *testing.T) {
	h := newAPIHarness(t)
	code, _ := h.do(t, "POST", "/api/apps/app-1/sessions/does-not-exist/fork", "user-A", `{}`)
	if code != http.StatusNotFound {
		t.Fatalf("fork missing session status=%d want 404", code)
	}
}

func TestAPI_ExportSession_Markdown(t *testing.T) {
	h := newAPIHarness(t)
	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"Demo"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)
	seedConversation(t, h, sid, 2)

	code, body = h.do(t, "GET", "/api/apps/app-1/sessions/"+sid+"/export", "user-A", "")
	if code != http.StatusOK {
		t.Fatalf("export: %d %s", code, body)
	}
	var md map[string]any
	decodeBody(t, body, &md)
	if md["format"] != "markdown" {
		t.Fatalf("format=%v", md["format"])
	}
	content, _ := md["content"].(string)
	for _, want := range []string{"# Demo", "## Turn 1", "q0", "a0", "q1", "a1"} {
		if !strings.Contains(content, want) {
			t.Fatalf("markdown missing %q in:\n%s", want, content)
		}
	}
	if turns, _ := md["turns"].(float64); turns != 2 {
		t.Fatalf("turns=%v want 2", md["turns"])
	}
}

func TestAPI_ExportSession_JSON(t *testing.T) {
	h := newAPIHarness(t)
	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"Demo"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)
	seedConversation(t, h, sid, 2)

	code, body = h.do(t, "GET", "/api/apps/app-1/sessions/"+sid+"/export?format=json", "user-A", "")
	if code != http.StatusOK {
		t.Fatalf("export json: %d %s", code, body)
	}
	var js map[string]any
	decodeBody(t, body, &js)
	if js["format"] != "json" {
		t.Fatalf("format=%v", js["format"])
	}
	msgs, _ := js["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages=%d want 4", len(msgs))
	}
	if mc, _ := js["message_count"].(float64); mc != 4 {
		t.Fatalf("message_count=%v want 4", js["message_count"])
	}
}

// TestAPI_ForkSession_WorkspaceIsolated proves a fork's managed workdir is a
// real, independent copy of the parent's - not the same directory on disk -
// by writing a file on each side after the fork and checking it never
// crosses over.
func TestAPI_ForkSession_WorkspaceIsolated(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newAPIHarness(t)

	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"Original"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)
	parentWorkdir, _ := created["workdir"].(string)
	if parentWorkdir == "" {
		t.Fatalf("session created with no workdir: %v", created)
	}
	if fi, err := os.Stat(parentWorkdir); err != nil || !fi.IsDir() {
		t.Fatalf("parent workdir %q not created on disk: %v", parentWorkdir, err)
	}

	seedConversation(t, h, sid, 1)

	beforeFork := filepath.Join(parentWorkdir, "before-fork.txt")
	if err := os.WriteFile(beforeFork, []byte("planted before the fork"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, body = h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/fork", "user-A", `{}`)
	if code != http.StatusCreated {
		t.Fatalf("fork: %d %s", code, body)
	}
	var fr map[string]any
	decodeBody(t, body, &fr)
	newSid := fr["new_session_id"].(string)

	st, err := h.bus.State(newSid)
	if err != nil {
		t.Fatal(err)
	}
	st.RLock()
	forkWorkdir := st.Workdir
	st.RUnlock()

	if forkWorkdir == "" {
		t.Fatal("fork has no workdir")
	}
	if forkWorkdir == parentWorkdir {
		t.Fatalf("fork shares the parent's exact workdir %q - not isolated", parentWorkdir)
	}

	// The file planted before the fork must have been copied over.
	copied, err := os.ReadFile(filepath.Join(forkWorkdir, "before-fork.txt"))
	if err != nil {
		t.Fatalf("file planted before the fork was not copied into the fork's workdir: %v", err)
	}
	if string(copied) != "planted before the fork" {
		t.Fatalf("copied content mismatch: %q", copied)
	}

	// A file written into the fork after the fact must not leak back to
	// the parent, and vice versa.
	if err := os.WriteFile(filepath.Join(forkWorkdir, "fork-only.txt"), []byte("fork"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentWorkdir, "parent-only.txt"), []byte("parent"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(parentWorkdir, "fork-only.txt")); err == nil {
		t.Fatal("fork-only.txt leaked back into the parent's workdir")
	}
	if _, err := os.Stat(filepath.Join(forkWorkdir, "parent-only.txt")); err == nil {
		t.Fatal("parent-only.txt leaked into the fork's workdir")
	}
}

func TestAPI_ExportSession_Errors(t *testing.T) {
	h := newAPIHarness(t)
	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"Demo"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)
	seedConversation(t, h, sid, 1)

	if code, _ := h.do(t, "GET", "/api/apps/app-1/sessions/"+sid+"/export?format=pdf", "user-A", ""); code != http.StatusBadRequest {
		t.Fatalf("bad format status=%d want 400", code)
	}
	if code, _ := h.do(t, "GET", "/api/apps/app-1/sessions/missing/export", "user-A", ""); code != http.StatusNotFound {
		t.Fatalf("missing session status=%d want 404", code)
	}
	if code, _ := h.do(t, "GET", "/api/apps/app-1/sessions/"+sid+"/export", "user-B", ""); code != http.StatusForbidden {
		t.Fatalf("cross-user status=%d want 403", code)
	}
}
