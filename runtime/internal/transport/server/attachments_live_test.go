package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/blobstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestAttachments_AFileSentWhileTheAgentWorksLandsInAttachmentsAtOnce(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	d.blobStore = blobstore.New(t.TempDir())
	d.mirrorAttachments()
	wd := t.TempDir()
	add := func(ev sessionstore.Event) {
		c, cancel := appendCtx(ctx)
		defer cancel()
		if _, err := d.sessionStore.AppendDurable(c, ev); err != nil {
			t.Fatal(err)
		}
	}
	add(sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "s-photo", AppID: "chat", UserID: "alice",
		Meta: &sessionstore.MetaPayload{Title: "t", Workdir: wd}})
	ref, err := d.blobStore.Put(ctx, "image/jpeg", bytes.NewReader([]byte("\xff\xd8\xff photo")))
	if err != nil {
		t.Fatal(err)
	}
	ref.Name = "kuding.jpg"
	// No turn runs: the file must still be there for the agent at once.
	add(sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: "s-photo", AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Je vous ai envoyé une photo", Attachments: []sessionstore.BlobRef{ref}}})
	path := filepath.Join(wd, "attachments", "kuding.jpg")
	deadline := time.Now().Add(3 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil && bytes.HasSuffix(data, []byte("photo")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the photo is in attachments/ as soon as it is sent: %s missing", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
