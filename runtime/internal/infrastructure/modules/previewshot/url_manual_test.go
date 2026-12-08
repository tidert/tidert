package previewshot

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// Manual check of the html/embed render path against a live URL (e.g. an
// embedded app's web-static session URL).
//
//	Run: PREVIEWSHOT_URL='http://…' PREVIEWSHOT_SETTLE=4000 PREVIEWSHOT_OUT=/tmp/x.jpg \
//	       go test ./internal/infrastructure/modules/previewshot/ -run TestRenderURLManual -v
func TestRenderURLManual(t *testing.T) {
	target := os.Getenv("PREVIEWSHOT_URL")
	if target == "" {
		t.Skip("set PREVIEWSHOT_URL to run")
	}
	settle := 1500 * time.Millisecond
	if v := os.Getenv("PREVIEWSHOT_SETTLE"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil {
			settle = time.Duration(ms) * time.Millisecond
		}
	}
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
	buf, err := m.renderHTML(ctx, page.Context(ctx), target, settle, "jpeg", nil, 0)
	if err != nil {
		t.Fatalf("renderHTML: %v", err)
	}
	img, err := jpeg.Decode(bytes.NewReader(buf))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	b := img.Bounds()
	nonWhite := 0
	for y := 0; y < b.Dy(); y += 13 {
		for x := 0; x < b.Dx(); x += 13 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r < 0xf000 || g < 0xf000 || bl < 0xf000 {
				nonWhite++
			}
		}
	}
	t.Logf("OK: %d bytes, %dx%d, non-white=%d (settle=%s)", len(buf), b.Dx(), b.Dy(), nonWhite, settle)
	if out := os.Getenv("PREVIEWSHOT_OUT"); out != "" {
		_ = os.WriteFile(out, buf, 0o644)
	}
}
