package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestAppIndex_NoUserWhoDoesNotOwnAnAppReadsItsInstructions(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/index", d.getIndex)
		r.Get("/api/apps/{app_id}/manifest", d.getManifest)
	})
	appID, secret := "", ""
	for _, id := range []string{"ava", "chat"} {
		if def, err := d.appMgr.GetManifest(t.Context(), id); err == nil && len(def.Agents) > 0 && def.Agents[0].SystemPrompt != "" {
			appID, secret = id, "sk-test"
			break
		}
	}
	if appID == "" {
		t.Fatal("no loaded app with a system prompt")
	}
	for _, path := range []string{"/api/apps/" + appID + "/index", "/api/apps/" + appID + "/manifest"} {
		code, out := h.do(t, "GET", path, "merchant-1", nil)
		raw, _ := json.Marshal(out)
		if (code != 200 && code != 404) || strings.Contains(string(raw), secret) || strings.Contains(string(raw), "system_prompt") {
			t.Fatalf("%s: someone using an app never reads its instructions: %d %.300s", path, code, raw)
		}
	}
}
