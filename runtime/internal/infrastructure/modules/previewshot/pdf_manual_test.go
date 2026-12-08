package previewshot

import (
	"bytes"
	"context"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// Manual end-to-end check of the pdf.js render path against a real PDF.
// Run: PREVIEWSHOT_PDF=/path/to/main.pdf go test ./internal/infrastructure/modules/previewshot/ -run TestRenderPDFManual -v
func TestRenderPDFManual(t *testing.T) {
	path := os.Getenv("PREVIEWSHOT_PDF")
	if path == "" {
		t.Skip("set PREVIEWSHOT_PDF to a real .pdf to run")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, path)
	}))
	defer srv.Close()

	m := New()
	defer m.Stop(context.Background())
	br, err := m.ensureBrowser()
	if err != nil {
		t.Fatalf("browser: %v", err)
	}
	page, err := br.Page(proto.TargetCreateTarget{})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	defer page.Close()
	_ = page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: viewportW, Height: viewportH, DeviceScaleFactor: 1})

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	buf, meta, err := m.renderPDF(ctx, page.Context(ctx), srv.URL+"/main.pdf", "jpeg", 1)
	if err != nil {
		t.Fatalf("renderPDF: %v", err)
	}
	if meta.PageCount < 1 || meta.Page != 1 {
		t.Fatalf("meta=%+v", meta)
	}
	if len(buf) < 1000 {
		t.Fatalf("jpeg too small: %d bytes", len(buf))
	}
	img, err := jpeg.Decode(bytes.NewReader(buf))
	if err != nil {
		t.Fatalf("decode jpeg: %v", err)
	}
	b := img.Bounds()
	t.Logf("OK: %d bytes, %dx%d", len(buf), b.Dx(), b.Dy())

	// Reject an all-white frame (render silently failed): sample some pixels.
	nonWhite := 0
	for y := 0; y < b.Dy(); y += 17 {
		for x := 0; x < b.Dx(); x += 17 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r < 0xf000 || g < 0xf000 || bl < 0xf000 {
				nonWhite++
			}
		}
	}
	t.Logf("non-white samples: %d", nonWhite)
	if nonWhite == 0 {
		t.Fatalf("frame is all white — pdf.js rendered nothing")
	}
	// Dump for eyeballing.
	if out := os.Getenv("PREVIEWSHOT_OUT"); out != "" {
		_ = os.WriteFile(out, buf, 0o644)
	}
}
