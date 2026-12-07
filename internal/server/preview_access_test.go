package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestPreview_ProjectFilesGoOnlyToThePreviewPageThatHoldsItsToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h, _ := teamChannelHarness(t)
	d := h.daemon
	code, sess := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := sess["session_id"].(string)
	wd, _ := sess["workdir"].(string)
	if code != http.StatusCreated || sid == "" || wd == "" {
		t.Fatalf("session: %d %v", code, sess)
	}
	if err := os.MkdirAll(filepath.Join(wd, "dist", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{"dist/index.html": "<html>app</html>", "dist/assets/app.js": "console.log(1)", ".env": "SECRET=1", "package.json": "{}"} {
		if err := os.WriteFile(filepath.Join(wd, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := chi.NewRouter()
	r.Get("/api/apps/{app_id}/sessions/{session_id}/preview/serve/*", d.servePreviewFile)
	r.NotFound(d.previewRootFallback)
	get := func(path, referer string) (int, string) {
		req := httptest.NewRequest("GET", "http://api.test"+path, nil)
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	tok := d.previewToken("chat", sid)
	page := "/api/apps/chat/sessions/" + sid + "/preview/serve/dist/index.html"

	if code, body := get(page+"?t="+tok, ""); code != 200 || body == "" {
		t.Fatalf("the preview page opens with its token: %d", code)
	}
	for _, path := range []string{"/package.json", "/.env", "/assets/app.js", "/api/apps/other/sessions/x/preview/serve/package.json", "/api/apps/chat/sessions/" + sid + "/preview/serve/package.json"} {
		if code, _ := get(path, ""); code == 200 {
			t.Errorf("a stranger without a token must not read %s", path)
		}
		if code, _ := get(path, "http://api.test"+page+"?t=forged"); code == 200 {
			t.Errorf("a forged token must not read %s", path)
		}
		if code, _ := get(path, "http://evil.test"+page+"?t="+tok); code == 200 {
			t.Errorf("a token lifted onto another site must not read %s", path)
		}
	}
	if code, body := get("/assets/app.js", "http://api.test"+page+"?t="+tok); code != 200 || body != "console.log(1)" {
		t.Fatalf("the preview page loads its own root-relative asset: %d %q", code, body)
	}
	if code, _ := get("/api/apps/chat/sessions/"+sid+"/preview/serve/dist/assets/app.js", "http://api.test"+page+"?t="+tok); code != 200 {
		t.Fatalf("the preview page loads its relative asset: %d", code)
	}
	if code, _ := get("/.env", "http://api.test"+page+"?t="+tok); code == 200 {
		t.Fatalf("even the preview page never reaches outside its build folder for dotfiles")
	}
}
