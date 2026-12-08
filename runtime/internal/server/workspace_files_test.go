package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestWorkspaceFiles_TreeDescribesFilesAndDeleteKeepsThem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	h.mux.With(authMiddleware).Get("/api/apps/{app_id}/sessions/{session_id}/workspace/tree", h.daemon.getWorkspaceTree)
	h.mux.With(authMiddleware).Post("/api/apps/{app_id}/sessions/{session_id}/workspace/fileop", h.daemon.workspaceFileOp)
	_, created := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := created["session_id"].(string)
	wd, _ := created["workdir"].(string)
	if sid == "" || wd == "" {
		t.Fatalf("session: %v", created)
	}
	mustWrite := func(rel, body string) {
		p := filepath.Join(wd, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("Devis.pdf", "pdf-bytes")
	mustWrite("site/package.json", "{}")
	mustWrite("Clients/notes.md", "hi")

	base := "/api/apps/chat/sessions/" + sid + "/workspace"
	code, tree := h.do(t, "GET", base+"/tree", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("tree: %d %v", code, tree)
	}
	byName := map[string]map[string]any{}
	for _, e := range tree["entries"].([]any) {
		m := e.(map[string]any)
		byName[m["name"].(string)] = m
	}
	if byName["Devis.pdf"]["size"] != float64(9) || byName["Devis.pdf"]["modified"] == nil {
		t.Fatalf("a file carries its size and date, got %v", byName["Devis.pdf"])
	}
	if byName["site"]["project"] != true || byName["Clients"]["project"] == true {
		t.Fatalf("only a folder with a project marker is a code project, got site=%v Clients=%v", byName["site"], byName["Clients"])
	}

	if code, out := h.do(t, "POST", base+"/fileop", "alice", map[string]any{"op": "delete", "path": "Devis.pdf"}); code != http.StatusOK {
		t.Fatalf("delete: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(wd, "Devis.pdf")); !os.IsNotExist(err) {
		t.Fatal("a deleted file leaves the folder")
	}
	kept, _ := filepath.Glob(filepath.Join(wd, ".fluxrt", "trash", "*", "Devis.pdf"))
	if len(kept) != 1 {
		t.Fatalf("a deleted file is kept in the trash, never erased, found %v", kept)
	}
	_, tree = h.do(t, "GET", base+"/tree", "alice", nil)
	for _, e := range tree["entries"].([]any) {
		if e.(map[string]any)["name"] == ".fluxrt" {
			t.Fatal("the trash never shows in the file view")
		}
	}
}

func TestWorkspaceTrash_ListsAndRestoresWithoutOverwriting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	h.mux.With(authMiddleware).Post("/api/apps/{app_id}/sessions/{session_id}/workspace/fileop", h.daemon.workspaceFileOp)
	h.mux.With(authMiddleware).Get("/api/apps/{app_id}/sessions/{session_id}/workspace/trash", h.daemon.getWorkspaceTrash)
	h.mux.With(authMiddleware).Post("/api/apps/{app_id}/sessions/{session_id}/workspace/trash/restore", h.daemon.postWorkspaceTrashRestore)
	_, created := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := created["session_id"].(string)
	wd, _ := created["workdir"].(string)
	if sid == "" || wd == "" {
		t.Fatalf("session: %v", created)
	}
	write := func(rel, body string) {
		p := filepath.Join(wd, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Clients/Devis.pdf", "v1")
	base := "/api/apps/chat/sessions/" + sid + "/workspace"
	if code, out := h.do(t, "POST", base+"/fileop", "alice", map[string]any{"op": "delete", "path": "Clients/Devis.pdf"}); code != http.StatusOK {
		t.Fatalf("delete: %d %v", code, out)
	}
	_, listed := h.do(t, "GET", base+"/trash", "alice", nil)
	entries, _ := listed["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("the deleted file shows in the trash: %v", listed)
	}
	item := entries[0].(map[string]any)
	if item["path"] != "Clients/Devis.pdf" || item["type"] != "file" {
		t.Fatalf("the trash says where the file came from: %v", item)
	}
	write("Clients/Devis.pdf", "v2")
	code, restored := h.do(t, "POST", base+"/trash/restore", "alice", map[string]any{"id": item["id"]})
	if code != http.StatusOK || restored["path"] != "Clients/Devis (2).pdf" {
		t.Fatalf("restoring next to a newer file never overwrites it: %d %v", code, restored)
	}
	if b, _ := os.ReadFile(filepath.Join(wd, "Clients", "Devis.pdf")); string(b) != "v2" {
		t.Fatalf("the newer file is untouched, got %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(wd, "Clients", "Devis (2).pdf")); string(b) != "v1" {
		t.Fatalf("the restored file keeps its content, got %q", b)
	}
	_, listed = h.do(t, "GET", base+"/trash", "alice", nil)
	if entries, _ := listed["entries"].([]any); len(entries) != 0 {
		t.Fatalf("a restored file leaves the trash: %v", listed)
	}
	if code, _ := h.do(t, "POST", base+"/trash/restore", "alice", map[string]any{"id": "../../etc"}); code == http.StatusOK {
		t.Fatal("a made-up id restores nothing")
	}
}

type silentNotifier struct{}

func (silentNotifier) FileChanged(string, string, ...string) {}

func TestWorkspaceAuthors_TreeSaysWhichAgentOrPersonTouchedAFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	h.mux.With(authMiddleware).Get("/api/apps/{app_id}/sessions/{session_id}/workspace/tree", h.daemon.getWorkspaceTree)
	h.mux.With(authMiddleware).Put("/api/apps/{app_id}/sessions/{session_id}/workspace/files/*", h.daemon.putWorkspaceFile)
	h.mux.With(authMiddleware).Post("/api/apps/{app_id}/sessions/{session_id}/workspace/fileop", h.daemon.workspaceFileOp)
	_, created := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := created["session_id"].(string)
	wd, _ := created["workdir"].(string)
	if sid == "" || wd == "" {
		t.Fatalf("session: %v", created)
	}
	if err := h.daemon.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: sid, Handle: "nina", Principal: "alice", MemberApp: "chat", MemberSession: "member-nina",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "Rapport.md"), []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	authoringNotifier{d: h.daemon, next: silentNotifier{}}.FileChanged("member-nina", wd, "Rapport.md")

	base := "/api/apps/chat/sessions/" + sid + "/workspace"
	if code, out := h.do(t, "PUT", base+"/files/Devis.pdf", "alice", map[string]any{"content_b64": "cGRm"}); code != http.StatusOK {
		t.Fatalf("upload: %d %v", code, out)
	}
	if code, out := h.do(t, "POST", base+"/fileop", "alice", map[string]any{"op": "rename", "path": "Rapport.md", "to": "Rapport final.md"}); code != http.StatusOK {
		t.Fatalf("rename: %d %v", code, out)
	}
	_, tree := h.do(t, "GET", base+"/tree", "alice", nil)
	by := map[string]map[string]any{}
	for _, e := range tree["entries"].([]any) {
		m := e.(map[string]any)
		if a, ok := m["modified_by"].(map[string]any); ok {
			by[m["name"].(string)] = a
		}
	}
	if a := by["Rapport final.md"]; a["type"] != "agent" || a["handle"] != "nina" {
		t.Fatalf("the file names the agent who wrote it, and keeps it through a rename: %v", by)
	}
	if a := by["Devis.pdf"]; a["type"] != "user" || a["user"] == "" {
		t.Fatalf("a file the person uploaded names that person: %v", by)
	}
}

func TestAttachedLinks_FollowRenamesAndSayWhenTrashed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	h.mux.With(authMiddleware).Post("/api/apps/{app_id}/sessions/{session_id}/workspace/fileop", h.daemon.workspaceFileOp)
	h.mux.With(authMiddleware).Get("/api/apps/{app_id}/sessions/{session_id}/workspace/files/*", h.daemon.getWorkspaceFile)
	_, created := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := created["session_id"].(string)
	wd, _ := created["workdir"].(string)
	if err := os.MkdirAll(filepath.Join(wd, "Projets", "Site"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "Projets", "Site", "Rapport.md"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := "/api/apps/chat/sessions/" + sid + "/workspace"
	if code, out := h.do(t, "POST", base+"/fileop", "alice", map[string]any{"op": "rename", "path": "Projets/Site", "to": "Projets/Boulangerie"}); code != http.StatusOK {
		t.Fatalf("rename folder: %d %v", code, out)
	}
	if code, out := h.do(t, "POST", base+"/fileop", "alice", map[string]any{"op": "rename", "path": "Projets/Boulangerie/Rapport.md", "to": "Projets/Boulangerie/Rapport final.md"}); code != http.StatusOK {
		t.Fatalf("rename file: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", base+"/files/Projets/Site/Rapport.md", "alice", nil); code != http.StatusOK {
		t.Fatalf("a link made before two moves still downloads the file: %d", code)
	}
	if code, out := h.do(t, "POST", base+"/fileop", "alice", map[string]any{"op": "delete", "path": "Projets/Boulangerie/Rapport final.md"}); code != http.StatusOK {
		t.Fatalf("delete: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", base+"/files/Projets/Site/Rapport.md", "alice", nil); code != http.StatusGone {
		t.Fatalf("a link to a trashed file says so: %d", code)
	}
	if code, _ := h.do(t, "GET", base+"/files/Nowhere.md", "alice", nil); code != http.StatusNotFound {
		t.Fatalf("an unknown file is still not found: %d", code)
	}
}
