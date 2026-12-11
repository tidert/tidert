package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

func postJSON(t *testing.T, url string, body any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	return do(t, req)
}

// The dashboard's live "attach a file to this armed trigger" control hits
// this route directly - no builder republish involved. It must rearm the
// trigger with the new config.attachment_uploads (so the next fire actually
// carries the file) and it must be clearable, not just settable.
func TestOps_UpdateTriggerAttachment_SetsAndRearms(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	cfgJSON := `{"app_id":"app","provider":"p","adapter":"cron","schedule":"0 9 * * *","activation":{"Agent":"main","Session":"per_event"}}`
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: true, ConfigJSON: cfgJSON})

	var rearmed []CreateTriggerRequest
	rearm := func(_ context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		rearmed = append(rearmed, req)
		cfg, _ := json.Marshal(map[string]any{"app_id": req.AppID, "provider": req.Provider, "adapter": req.Adapter, "schedule": req.Schedule, "config": req.Config})
		return store.Trigger{ID: "t1", AppID: req.AppID, Provider: req.Provider, Adapter: req.Adapter, Enabled: true, ConfigJSON: string(cfg)}, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	b64 := base64.StdEncoding.EncodeToString([]byte("%PDF-fake"))
	code, body := postJSON(t, srv.URL+"/ops/triggers/t1/attachment", map[string]any{
		"attachment": map[string]any{"name": "report.pdf", "mime": "application/pdf", "data_base64": b64},
	})
	if code != 200 {
		t.Fatalf("set: %d %v", code, body)
	}
	if body["has_attachment"] != true {
		t.Errorf("response must reflect the new attachment, got %+v", body)
	}
	if len(rearmed) != 1 {
		t.Fatalf("expected exactly one rearm call, got %d", len(rearmed))
	}
	uploads, ok := rearmed[0].Config["attachment_uploads"].([]map[string]any)
	if !ok || len(uploads) != 1 || uploads[0]["data_base64"] != b64 || uploads[0]["mime"] != "application/pdf" {
		t.Fatalf("rearm request did not carry the new attachment: %+v", rearmed[0].Config)
	}
	if rearmed[0].Schedule != "0 9 * * *" || rearmed[0].AppID != "app" || rearmed[0].Provider != "p" {
		t.Fatalf("rearm request lost the trigger's existing identity/schedule: %+v", rearmed[0])
	}

	// Clearing (null attachment) must rearm again with an empty list.
	code, body = postJSON(t, srv.URL+"/ops/triggers/t1/attachment", map[string]any{"attachment": nil})
	if code != 200 {
		t.Fatalf("clear: %d %v", code, body)
	}
	if _, present := body["has_attachment"]; present {
		t.Errorf("clearing must drop has_attachment entirely, got %+v", body)
	}
	if len(rearmed) != 2 {
		t.Fatalf("expected a second rearm call for the clear, got %d", len(rearmed))
	}
	// Cleared must be an explicit empty list, not an omitted key: Manager.arm
	// merges forward any key the new spec omits (see
	// TestReArmPreservesResolvedSecrets in the processor package), so an
	// omitted key would silently resurrect the old attachment instead of
	// clearing it - this is the regression TestLive_MessageAndAttachmentEditsReachTheAgentOnNextFire
	// (in live_update_reaches_agent_test.go) actually caught end-to-end.
	cleared, present := rearmed[1].Config["attachment_uploads"]
	if !present {
		t.Fatalf("cleared rearm request must still carry the key (as an empty list), got %+v", rearmed[1].Config)
	}
	if list, ok := cleared.([]any); !ok || len(list) != 0 {
		t.Errorf("cleared rearm request must carry an empty list, got %+v", cleared)
	}
}

func TestOps_UpdateTriggerAttachment_InvalidBase64Rejected(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	cfgJSON := `{"app_id":"app","provider":"p","adapter":"cron","schedule":"0 9 * * *"}`
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: true, ConfigJSON: cfgJSON})

	var rearmed int
	rearm := func(_ context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		rearmed++
		return store.Trigger{ID: "t1"}, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	code, _ := postJSON(t, srv.URL+"/ops/triggers/t1/attachment", map[string]any{
		"attachment": map[string]any{"name": "x", "mime": "application/pdf", "data_base64": "not-base64!!"},
	})
	if code != 400 {
		t.Fatalf("invalid base64 must be rejected with 400, got %d", code)
	}
	if rearmed != 0 {
		t.Fatalf("invalid input must never reach rearm, got %d calls", rearmed)
	}
}

func TestOps_UpdateTriggerAttachment_UnknownTriggerIs404(t *testing.T) {
	st := opsStore(t)
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: func(context.Context, CreateTriggerRequest) (store.Trigger, error) {
		return store.Trigger{}, nil
	}})))
	t.Cleanup(srv.Close)

	code, _ := postJSON(t, srv.URL+"/ops/triggers/missing/attachment", map[string]any{
		"attachment": map[string]any{"name": "x", "mime": "application/pdf", "data_base64": "QQ=="},
	})
	if code != 404 {
		t.Fatalf("want 404, got %d", code)
	}
}
