package adapter

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestBinaryAttachment_ReachesTheModelAsANoteNamingTheFile(t *testing.T) {
	opts := Options{LoadBlob: func(context.Context, string) ([]byte, error) { return []byte("PK\x03\x04binary"), nil }}
	sketch := sessionstore.MessagePart{Type: sessionstore.PartTypeFile, Blob: &sessionstore.BlobRef{Hash: "h1", Name: "Avatar Library.sketch", Mime: "application/octet-stream"}}
	part, ok := loadBinaryPart(context.Background(), sketch, opts)
	if !ok || part.Type != llm.ContentTypeText || !strings.Contains(part.Text, `"Avatar Library.sketch"`) || !strings.Contains(part.Text, "attachments/Avatar Library.sketch") || len(part.Data) != 0 {
		t.Fatalf("a binary the model cannot read becomes a note that names it and says where it is: %+v", part)
	}
	pdf := sessionstore.MessagePart{Type: sessionstore.PartTypeFile, Blob: &sessionstore.BlobRef{Hash: "h2", Name: "scan.pdf", Mime: "application/pdf"}}
	part, ok = loadBinaryPart(context.Background(), pdf, opts)
	if !ok || part.Type == llm.ContentTypeText || len(part.Data) == 0 {
		t.Fatalf("a PDF whose text cannot be extracted is still sent as a file for models that read PDFs: %+v", part)
	}
}
