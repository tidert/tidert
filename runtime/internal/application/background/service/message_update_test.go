package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/store"
)

// The dashboard's live "edit the message for future runs" control hits this
// route directly - the message counterpart to updateTriggerAttachment. Must
// rearm so the next fire actually uses the new template, and must preserve
// everything else about the trigger (schedule, existing attachment).
func TestOps_UpdateTriggerMessage_SetsAndRearms(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	cfgJSON := `{"app_id":"app","provider":"p","adapter":"cron","schedule":"0 9 * * *","config":{"attachment_uploads":[{"name":"x.pdf","mime":"application/pdf","data_base64":"AAAA"}]},"activation":{"Agent":"main","Session":"per_event","Message":"old message"}}`
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: true, ConfigJSON: cfgJSON})

	var rearmed []CreateTriggerRequest
	rearm := func(_ context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		rearmed = append(rearmed, req)
		cfg, _ := json.Marshal(map[string]any{
			"app_id": req.AppID, "provider": req.Provider, "adapter": req.Adapter,
			"schedule": req.Schedule, "config": req.Config, "activation": req.Activation,
		})
		return store.Trigger{ID: "t1", AppID: req.AppID, Provider: req.Provider, Adapter: req.Adapter, Enabled: true, ConfigJSON: string(cfg)}, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	code, body := postJSON(t, srv.URL+"/ops/triggers/t1/message", map[string]any{
		"message": "Scheduled run #{{event.payload.fire_count}} at {{event.payload.scheduled_for}}",
	})
	if code != 200 {
		t.Fatalf("set: %d %v", code, body)
	}
	if body["message"] != "Scheduled run #{{event.payload.fire_count}} at {{event.payload.scheduled_for}}" {
		t.Errorf("response must reflect the new message, got %+v", body)
	}
	if body["has_attachment"] != true {
		t.Errorf("updating the message must not disturb the existing attachment: %+v", body)
	}
	if len(rearmed) != 1 {
		t.Fatalf("expected exactly one rearm call, got %d", len(rearmed))
	}
	got := rearmed[0]
	if got.Activation == nil || got.Activation.Message != "Scheduled run #{{event.payload.fire_count}} at {{event.payload.scheduled_for}}" {
		t.Fatalf("rearm request did not carry the new message: %+v", got.Activation)
	}
	if got.Schedule != "0 9 * * *" || got.AppID != "app" || got.Provider != "p" {
		t.Fatalf("rearm request lost the trigger's existing identity/schedule: %+v", got)
	}
	uploads, ok := got.Config["attachment_uploads"].([]any)
	if !ok || len(uploads) != 1 {
		t.Fatalf("rearm request lost the existing attachment: %+v", got.Config)
	}
}

func TestOps_UpdateTriggerMessage_EmptyRejected(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	cfgJSON := `{"app_id":"app","provider":"p","adapter":"cron","schedule":"0 9 * * *","activation":{"Message":"old"}}`
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: true, ConfigJSON: cfgJSON})

	var rearmed int
	rearm := func(_ context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		rearmed++
		return store.Trigger{ID: "t1"}, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	code, _ := postJSON(t, srv.URL+"/ops/triggers/t1/message", map[string]any{"message": "   "})
	if code != 400 {
		t.Fatalf("blank message must be rejected with 400, got %d", code)
	}
	if rearmed != 0 {
		t.Fatalf("invalid input must never reach rearm, got %d calls", rearmed)
	}
}

func TestOps_UpdateTriggerMessage_UnknownTriggerIs404(t *testing.T) {
	st := opsStore(t)
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: func(context.Context, CreateTriggerRequest) (store.Trigger, error) {
		return store.Trigger{}, nil
	}})))
	t.Cleanup(srv.Close)

	code, _ := postJSON(t, srv.URL+"/ops/triggers/missing/message", map[string]any{"message": "hi"})
	if code != 404 {
		t.Fatalf("want 404, got %d", code)
	}
}
