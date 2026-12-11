package service

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

// The dashboard's "has attachment" badge (and the builder canvas node's
// synced state) both read this presence flag off GET /ops/triggers - it
// must actually reflect whether config.attachment_uploads is set, not just
// always report false/true.
func TestTriggerView_HasAttachmentFlag(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	withAttachment := &store.Trigger{
		ID: "t1", AppID: "app", Provider: "p1", Adapter: "cron", Enabled: true,
		ConfigJSON: `{"config":{"schedule":"0 9 * * *","attachment_uploads":[{"name":"x.pdf","mime":"application/pdf","data_base64":"AAAA"}]}}`,
	}
	withoutAttachment := &store.Trigger{
		ID: "t2", AppID: "app", Provider: "p2", Adapter: "cron", Enabled: true,
		ConfigJSON: `{"config":{"schedule":"0 9 * * *"}}`,
	}
	if err := st.UpsertTrigger(ctx, withAttachment); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTrigger(ctx, withoutAttachment); err != nil {
		t.Fatal(err)
	}

	srv := opsServer(t, st, "")
	code, body := get(t, srv.URL+"/ops/triggers", "")
	if code != 200 {
		t.Fatalf("list: %d %v", code, body)
	}
	triggers, ok := body["triggers"].([]any)
	if !ok || len(triggers) != 2 {
		t.Fatalf("triggers = %+v", body)
	}
	byID := map[string]map[string]any{}
	for _, raw := range triggers {
		m := raw.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if byID["t1"]["has_attachment"] != true {
		t.Errorf("t1 (has an attachment_uploads entry) must report has_attachment:true, got %+v", byID["t1"])
	}
	if _, present := byID["t2"]["has_attachment"]; present {
		t.Errorf("t2 (no attachment_uploads) must omit has_attachment entirely, got %+v", byID["t2"])
	}
}

func TestCfgHasAttachmentUploads(t *testing.T) {
	cases := []struct {
		name string
		json string
		want bool
	}{
		{"empty config", `{"config":{}}`, false},
		{"no config key at all", `{}`, false},
		{"invalid json", `not json`, false},
		{"empty list", `{"config":{"attachment_uploads":[]}}`, false},
		{"one entry", `{"config":{"attachment_uploads":[{"name":"a"}]}}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cfgHasAttachmentUploads(c.json); got != c.want {
				t.Errorf("cfgHasAttachmentUploads(%q) = %v, want %v", c.json, got, c.want)
			}
		})
	}
}
