package browserdrv

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// Drives a real Chromium: the page must lay out at the size the preview pane
// asked for. Opt-in (FLUXRT_BROWSER_TEST=1): it launches a browser.
func TestSetViewportResizesTheRealPage(t *testing.T) {
	if os.Getenv("FLUXRT_BROWSER_TEST") != "1" {
		t.Skip("set FLUXRT_BROWSER_TEST=1 to drive a real browser")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><title>t</title><p>hello</p>`))
	}))
	defer srv.Close()

	e := New("test")
	defer e.Close()
	ctx := tool.WithIdentity(context.Background(), tool.Identity{UserID: "u1", SessionID: "s1"})
	if _, err := e.Navigate(ctx, "s1#preview", srv.URL, true, 20*time.Second, nil, false, false, false); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	size := func() (int, int) {
		tab, ok := e.lookupTab(ctx, "s1#preview", false)
		if !ok {
			t.Fatal("tab not open")
		}
		obj, err := tab.page.Eval(`() => [window.innerWidth, window.innerHeight]`)
		if err != nil {
			t.Fatal(err)
		}
		arr := obj.Value.Arr()
		return arr[0].Int(), arr[1].Int()
	}
	before, _ := size()
	if err := e.SetViewport(ctx, "s1#preview", false, 900, 1150); err != nil {
		t.Fatalf("set viewport: %v", err)
	}
	w, h := size()
	t.Logf("before %dpx wide, after %dx%d", before, w, h)
	if w != 900 || h != 1150 {
		t.Fatalf("page laid out at %dx%d, want 900x1150", w, h)
	}
	if err := e.SetViewport(ctx, "s1#preview", false, 390, 844); err != nil {
		t.Fatal(err)
	}
	if w, h = size(); w != 390 || h != 844 {
		t.Fatalf("phone size: got %dx%d", w, h)
	}
}
