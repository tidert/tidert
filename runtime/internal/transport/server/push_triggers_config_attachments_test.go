package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/background/service"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/platform/config"
)

type fakeAppMgrWithAttachmentUploads struct {
	appmgr.Manager
}

func (fakeAppMgrWithAttachmentUploads) GetManifest(context.Context, string) (*schema.AppDefinition, error) {
	return &schema.AppDefinition{
		Tools: &schema.ToolsBlock{
			Modules: map[string]schema.ModuleBlock{
				"channels": {
					Config: map[string]any{
						"providers": map[string]any{
							"morning-scan": map[string]any{
								"adapter": "cron",
								"config": map[string]any{
									"schedule": "0 9 * * *",
									"attachment_uploads": []any{
										map[string]any{
											"name":        "weekly-report.pdf",
											"mime":        "application/pdf",
											"data_base64": "JVBERi0xLjQ=",
										},
									},
								},
								"activation": map[string]any{"message": "go"},
							},
						},
					},
				},
			},
		},
	}, nil
}

// config.attachment_uploads lives under ProviderConfig.Config (untyped
// map[string]any), deliberately not under the typed Activation struct - it
// must survive pushTriggersAs's JSON round-trip (raw YAML -> bgchannels.
// ModuleConfig -> service.CreateTriggerRequest) byte for byte, including on
// an already-running daemon binary that predates this feature (which is
// exactly what an untyped map guarantees and a new typed struct field would
// not - see the comment on processor.configAttachments).
func TestPushTriggersAs_AttachmentUploadsSurviveTheRoundTrip(t *testing.T) {
	var got service.CreateTriggerRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "trg-x", "armed": true})
	}))
	defer srv.Close()

	d := &Daemon{
		cfg:    &config.Config{Background: config.Background{OpsURL: srv.URL, OpsToken: "t"}},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		appMgr: fakeAppMgrWithAttachmentUploads{},
	}
	d.pushTriggersToBackground(context.Background(), &appmgr.App{AppID: "cron-app", Visibility: appmgr.VisibilityProduction}, "")

	raw, ok := got.Config["attachment_uploads"].([]any)
	if !ok || len(raw) != 1 {
		t.Fatalf("attachment_uploads did not survive the round trip: %+v", got.Config)
	}
	item, ok := raw[0].(map[string]any)
	if !ok {
		t.Fatalf("attachment_uploads[0] wrong shape: %+v", raw[0])
	}
	if item["mime"] != "application/pdf" || item["data_base64"] != "JVBERi0xLjQ=" || item["name"] != "weekly-report.pdf" {
		t.Fatalf("attachment_uploads[0] fields wrong: %+v", item)
	}
}
