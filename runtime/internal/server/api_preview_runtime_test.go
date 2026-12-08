package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/preview"
)

func previewTestDaemon() *Daemon {
	d := &Daemon{}
	d.previewSecretOnce.Do(func() {
		d.previewSecret = bytes.Repeat([]byte{7}, 32)
	})
	return d
}

func postRuntime(t *testing.T, d *Daemon, app, session, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost,
		"/api/apps/"+app+"/sessions/"+session+"/preview/runtime?t="+token,
		bytes.NewReader(raw))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("app_id", app)
	rctx.URLParams.Add("session_id", session)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	d.postPreviewRuntime(w, r)
	return w
}

func TestPreviewRuntimeRejectsAForeignToken(t *testing.T) {
	d := previewTestDaemon()
	tokenA := d.previewToken("app", "A")

	w := postRuntime(t, d, "app", "B", tokenA, previewRuntimeRequest{})
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 — session A wrote into session B", w.Code)
	}
	if _, seen := preview.Shared().Observe("app", "B"); seen {
		t.Fatal("session B received state from a page holding session A's token")
	}
}

func TestPreviewRuntimeRejectsAMissingOrGarbageToken(t *testing.T) {
	d := previewTestDaemon()
	for _, tok := range []string{"", "deadbeef", d.previewToken("other-app", "A")} {
		if w := postRuntime(t, d, "app", "A", tok, previewRuntimeRequest{}); w.Code != http.StatusForbidden {
			t.Errorf("token %q got status %d, want 403", tok, w.Code)
		}
	}
}

func TestPreviewRuntimeStoresTheReportAndHandsBackCommands(t *testing.T) {
	d := previewTestDaemon()
	const app, session = "app", "runtime-happy"
	defer preview.Shared().Forget(app, session)

	body := map[string]any{
		"snapshot": map[string]any{
			"url":   "http://x/#/",
			"title": "Mon site",
			"ready": true,
			"text":  "Bienvenue",
			"elements": []map[string]any{
				{"ref": "e1", "role": "button", "text": "Panier"},
			},
			"errors": []map[string]any{
				{"kind": "error", "message": "products is not iterable", "line": 12},
			},
		},
	}
	w := postRuntime(t, d, app, session, d.previewToken(app, session), body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Commands []preview.Command `json:"commands"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Commands) != 0 {
		t.Errorf("an idle preview must not receive commands, got %+v", resp.Commands)
	}

	snap, seen := preview.Shared().Observe(app, session)
	if !seen {
		t.Fatal("the report never reached the store")
	}
	if snap.Title != "Mon site" || snap.Text != "Bienvenue" {
		t.Errorf("state lost in transit: %+v", snap)
	}
	if len(snap.Elements) != 1 || snap.Elements[0].Ref != "e1" {
		t.Errorf("elements lost: %+v", snap.Elements)
	}
	if len(snap.Errors) != 1 || snap.Errors[0].Message != "products is not iterable" {
		t.Fatalf("the runtime failure the agent needs is missing: %+v", snap.Errors)
	}
	if snap.Errors[0].Line != 12 {
		t.Errorf("line lost, the agent could not locate the crash")
	}
}

func TestPreviewRuntimeTruncatesWhatThePageSends(t *testing.T) {
	d := previewTestDaemon()
	const app, session = "app", "runtime-flood"
	defer preview.Shared().Forget(app, session)

	huge := bytes.Repeat([]byte("a"), previewMaxText*3)
	elements := make([]map[string]any, 0, previewMaxElements*2)
	for i := 0; i < previewMaxElements*2; i++ {
		elements = append(elements, map[string]any{"ref": "e", "role": "button", "text": "x"})
	}
	errs := make([]map[string]any, 0, previewMaxErrors*3)
	for i := 0; i < previewMaxErrors*3; i++ {
		errs = append(errs, map[string]any{"kind": "console.error", "message": "loop", "line": i})
	}

	w := postRuntime(t, d, app, session, d.previewToken(app, session), map[string]any{
		"snapshot": map[string]any{
			"text": string(huge), "elements": elements, "errors": errs,
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	snap, _ := preview.Shared().Observe(app, session)
	if len(snap.Text) > previewMaxText {
		t.Errorf("text kept at %d chars, cap is %d", len(snap.Text), previewMaxText)
	}
	if len(snap.Elements) > previewMaxElements {
		t.Errorf("elements kept at %d, cap is %d", len(snap.Elements), previewMaxElements)
	}
	if len(snap.Errors) > previewMaxErrors {
		t.Errorf("errors kept at %d, cap is %d", len(snap.Errors), previewMaxErrors)
	}
}

func TestPreviewAgentShimIsScopedAndDefensive(t *testing.T) {
	out := injectThemeShim([]byte("<html><head></head><body></body></html>"))

	for _, want := range []string{
		"preview/runtime",
		"sessions",
		"web-static",
		"digi:preview-error",
		"digi:nav",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("injected HTML missing %q", want)
		}
	}
	// Must refuse to run without the preview HMAC (`t=`). Never treat host JWT (`token=`) as runtime auth.
	if !bytes.Contains(out, []byte(`tok=q.get("t");if(!tok)return`)) {
		t.Error("the agent shim must require preview token t= and self-disable without it")
	}
	// The window.__fluxrtPreviewConfig path (used by the Studio builder frame)
	// must itself carry a token — it never bypasses the token requirement, and
	// postPreviewRuntime validates it server-side regardless.
	if !bytes.Contains(out, []byte(`CFG.app&&CFG.sid&&CFG.tok`)) {
		t.Error("the config path must require app, sid AND token")
	}
	if !bytes.Contains(out, []byte(`sid=q.get("session")||q.get("session_id")`)) {
		t.Error("embedded web-static previews must resolve session from query")
	}
	if !bytes.Contains(out, []byte(`if(!sid)return`)) {
		t.Error("web-static without a session id must self-disable")
	}
	for _, want := range []string{"failed_requests", "XMLHttpRequest.prototype.open", "cap(\"log\")"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("network/console capture missing %q", want)
		}
	}
	for _, want := range []string{"overflow_x", "tiny_text", "low_contrast", "localStorage", "elementFromPoint"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("visual audit missing %q", want)
		}
	}
	for _, want := range []string{"text_match", "lastSeen", "document.contains"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("re-render-resistant targeting missing %q", want)
		}
	}
	for _, want := range []string{"pointerdown", "mousedown", "mouseup", "beforeinput", "keydown"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("human interaction missing %q", want)
		}
	}
	for _, want := range []string{"reachable", "covers it", "is disabled", "elementFromPoint"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("reachability guard missing %q", want)
		}
	}
	for _, want := range []string{"hover", "check", "select", "scroll", "viewport", "wait_for", "detail"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("gesture %q missing from the shim", want)
		}
	}
	for _, want := range []string{"data-fluxrt", "pointer-events:none", "documentElement.appendChild"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("visual feedback layer missing %q", want)
		}
	}
	if bytes.Index(out, []byte("preview/runtime")) > bytes.Index(out, []byte("</head>")) {
		t.Error("agent shim injected after </head>")
	}
}

func TestPreviewAgentShimResolvesWebStaticSession(t *testing.T) {
	out := injectThemeShim([]byte("<html><head></head><body></body></html>"))
	// Embedded apps (Excalidraw / Schema / LaTeX) load under web-static, not preview/serve.
	if !bytes.Contains(out, []byte(`location.pathname.match(/^\/api\/apps\/([^\/]+)\/web-static(?:\/|$)/)`)) {
		t.Fatal("shim must match /api/apps/{app}/web-static/")
	}
	// Runtime endpoint stays session-scoped (same store as Craft).
	if !bytes.Contains(out, []byte(`"/api/apps/"+app+"/sessions/"+encodeURIComponent(sid)+"/preview/runtime?t="`)) {
		t.Fatal("shim must POST snapshots to the session preview/runtime endpoint")
	}
}
