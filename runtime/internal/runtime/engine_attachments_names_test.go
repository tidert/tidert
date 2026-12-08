package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/attachments"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type mapBlobs map[string][]byte

func (m mapBlobs) LoadBlob(_ context.Context, hash string) ([]byte, error) { return m[hash], nil }

func TestAttachments_TwoScreenshotsWithTheSameNameAreBothKept(t *testing.T) {
	wd := t.TempDir()
	first := strings.Repeat("a", 64)
	second := "80f6a61b" + strings.Repeat("b", 56)
	e := &Engine{Blobs: mapBlobs{first: []byte("old shelf"), second: []byte("id card")}}
	snap := sessionstore.SessionSnapshot{Workdir: wd, Messages: []sessionstore.Message{
		{Role: "user", Content: "mes produits", Attachments: []sessionstore.BlobRef{{Hash: first, Name: "image.png", Mime: "image/png", Size: 9}}},
		{Role: "assistant", Content: "ok"},
		{Role: "user", Content: "voici ma carte", Attachments: []sessionstore.BlobRef{{Hash: second, Name: "image.png", Mime: "image/png", Size: 10}}},
		{Role: "user", Content: "encore", Attachments: []sessionstore.BlobRef{{Hash: first, Name: "image.png", Mime: "image/png", Size: 9}}},
	}}
	e.materializeAttachments(context.Background(), snap)
	if b, _ := os.ReadFile(filepath.Join(wd, attachments.Dir, "image.png")); string(b) != "old shelf" {
		t.Fatalf("the first screenshot keeps its name: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(wd, attachments.Dir, "image-80f6a61b.png")); string(b) != "id card" {
		t.Fatalf("the second screenshot is written under its own name: %q", b)
	}
	descs := strings.Join(attachmentDescriptions(snap), "\n")
	if !strings.Contains(descs, "attachments/image.png") || !strings.Contains(descs, "attachments/image-80f6a61b.png") || strings.Count(descs, "attachments/") != 2 {
		t.Fatalf("the agent is told about both screenshots, once each: %s", descs)
	}
}
