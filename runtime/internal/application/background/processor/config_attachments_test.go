package processor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/application/background/channels"
	"github.com/tidert/tidert/runtime/internal/application/background/daemonclient"
)

// A cron trigger has no inbound event of its own to carry a file (unlike a
// Telegram photo) - a static, YAML-declared attachment is the only way to
// send one on every fire. It must actually reach the daemon's blob store
// (POST .../blobs, same public endpoint any chat client uses) and end up in
// the session-create request's attachments list, on a cron-adapter trigger
// specifically (not just webhook, which already had a path via ev.Attachments).
func TestProcess_ConfigAttachment_UploadedAndAttached_OnCronFire(t *testing.T) {
	st := newStore(t)
	fd := &fakeDaemon{}
	client := daemonclient.New(fd.server(t).URL, "", daemonclient.WithPollInterval(2_000_000))
	reg := adapter.NewRegistry()

	fileBytes := []byte("%PDF-1.4 fake report content")
	trig := armTrigger(t, st, TriggerSpec{
		AppID: "demo", Provider: "main", Adapter: "cron", DefaultAgent: "main",
		Activation: channels.ActivationConfig{
			Agent:   "reporter",
			Message: "Scheduled run #{{event.payload.fire_count}} at {{event.payload.scheduled_for}}",
			Session: channels.SessionPerEvent,
			Reply:   channels.ReplyAuto,
		},
		Config: map[string]any{
			"schedule": "0 9 * * *",
			"attachment_uploads": []any{
				map[string]any{
					"name":        "weekly-report.pdf",
					"mime":        "application/pdf",
					"data_base64": base64.StdEncoding.EncodeToString(fileBytes),
				},
			},
		},
	})

	intake := NewIntake(st, "demo", "main", trig)
	ev := adapter.Event{
		AppID: "demo", Provider: "main", Adapter: "cron", DedupKey: "main:2026-08-20T09:00",
		Source: "cron", Payload: map[string]any{
			"scheduled_for": "2026-08-20T09:00", "fire_count": 1, "timezone": "UTC",
		},
	}
	if err := intake.Sink()(context.Background(), ev); err != nil {
		t.Fatalf("intake: %v", err)
	}

	jobs, err := st.Claim(context.Background(), 1, 30_000_000_000)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v n=%d", err, len(jobs))
	}
	p := New(st, client, reg, nil, discard())
	if err := p.Process(context.Background(), jobs[0]); err != nil {
		t.Fatalf("process: %v", err)
	}

	if len(fd.blobUploads) != 1 {
		t.Fatalf("expected exactly 1 blob upload, got %d", len(fd.blobUploads))
	}
	if string(fd.blobUploads[0].data) != string(fileBytes) {
		t.Fatalf("uploaded bytes = %q, want %q", fd.blobUploads[0].data, fileBytes)
	}
	if fd.blobUploads[0].mime != "application/pdf" {
		t.Fatalf("uploaded mime = %q, want application/pdf", fd.blobUploads[0].mime)
	}

	var attachments []daemonclient.BlobRef
	_ = json.Unmarshal(fd.lastBody["attachments"], &attachments)
	if len(attachments) != 1 {
		t.Fatalf("session-create attachments = %+v, want exactly 1", attachments)
	}
	if attachments[0].Mime != "application/pdf" || attachments[0].Size != int64(len(fileBytes)) {
		t.Fatalf("attachment ref wrong: %+v", attachments[0])
	}

	var msg string
	_ = json.Unmarshal(fd.lastBody["message"], &msg)
	if msg != "Scheduled run #1 at 2026-08-20T09:00" {
		t.Fatalf("templated message = %q, want the fire_count/scheduled_for substitution to have worked", msg)
	}
}

func TestConfigAttachments_NoUploadsKeySkipsSilently(t *testing.T) {
	st := newStore(t)
	fd := &fakeDaemon{}
	client := daemonclient.New(fd.server(t).URL, "")
	p := New(st, client, adapter.NewRegistry(), nil, discard())

	out := p.configAttachments(context.Background(), map[string]any{"schedule": "0 9 * * *"}, "demo", "main")
	if out != nil {
		t.Fatalf("no attachment_uploads key should yield nil, got %+v", out)
	}
	if len(fd.blobUploads) != 0 {
		t.Fatal("must not upload anything when the key is absent")
	}
}

func TestConfigAttachments_InvalidBase64SkippedNotFatal(t *testing.T) {
	st := newStore(t)
	fd := &fakeDaemon{}
	client := daemonclient.New(fd.server(t).URL, "")
	p := New(st, client, adapter.NewRegistry(), nil, discard())

	out := p.configAttachments(context.Background(), map[string]any{
		"attachment_uploads": []any{
			map[string]any{"mime": "text/plain", "data_base64": "not-valid-base64!!!"},
		},
	}, "demo", "main")
	if len(out) != 0 {
		t.Fatalf("invalid base64 must be skipped, not fatal: %+v", out)
	}
	if len(fd.blobUploads) != 0 {
		t.Fatal("must not upload garbage bytes")
	}
}
