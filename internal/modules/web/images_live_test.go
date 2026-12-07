package web

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

// TestSearchImages_Live exercises the real end-to-end path: module Init with
// the api_keys.pexels_key_env convention, credFromConfig reading the env var,
// the HTTP call to Pexels, and the output parse. Skipped unless PEXELS_API_KEY
// is set, so it never runs (or fails) in CI without a key.
func TestSearchImages_Live(t *testing.T) {
	if os.Getenv("PEXELS_API_KEY") == "" {
		t.Skip("PEXELS_API_KEY not set; skipping live Pexels test")
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{
		"api_keys": map[string]any{
			"pexels_key_env": "PEXELS_API_KEY",
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	raw, _ := json.Marshal(imagesParams{Query: "artisanal coffee", Count: 3, Orientation: "landscape"})
	res, err := m.searchImages(context.Background(), raw)
	if err != nil {
		t.Fatalf("searchImages error: %v (result: %+v)", err, res)
	}
	if !res.Success {
		t.Fatalf("searchImages not successful: %s", res.Error)
	}
	out, ok := res.Data.(imagesOutput)
	if !ok {
		t.Fatalf("unexpected data type %T", res.Data)
	}
	if out.Count == 0 || len(out.Results) == 0 {
		t.Fatalf("no image results returned")
	}
	first := out.Results[0]
	if first.URL == "" {
		t.Fatalf("first result has empty URL")
	}
	t.Logf("OK: %d results, attribution=%q, first=%s (%dx%d) by %s",
		out.Count, out.Attribution, first.URL, first.Width, first.Height, first.Photographer)
}
