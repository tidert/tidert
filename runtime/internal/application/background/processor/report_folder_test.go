package processor

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/channels"
)

func TestInputAttachments(t *testing.T) {
	out := inputAttachments([]channels.AttachmentRef{
		{Hash: "abc", Mime: "application/pdf", Size: 1200},
		{Hash: "", Mime: "image/png"},
	})
	if len(out) != 1 || out[0].Hash != "abc" || out[0].Mime != "application/pdf" || out[0].Size != 1200 {
		t.Fatalf("conversion wrong: %+v", out)
	}
	if inputAttachments(nil) != nil {
		t.Fatal("nil refs must yield nil (no inbound clobber)")
	}
}
