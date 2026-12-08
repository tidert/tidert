package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchImages_TheWebSourceFindsAPreciseProductWithItsSite(t *testing.T) {
	var gotKey, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotQuery = r.Header.Get("X-Subscription-Token"), r.URL.Query().Get("q")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{
			{"title": "Green World Kuding Plus Tea box", "url": "https://app.example/kuding", "source": "app.example",
				"thumbnail": map[string]any{"src": "https://imgs.example/t.jpg"}, "properties": map[string]any{"url": "https://cdn.example/kuding.jpg", "width": 800, "height": 800}},
			{"title": "insecure", "url": "http://x.example", "source": "x.example", "properties": map[string]any{"url": "http://x.example/a.jpg"}},
		}})
	}))
	defer srv.Close()
	prev := braveImagesEndpoint
	braveImagesEndpoint = srv.URL
	t.Cleanup(func() { braveImagesEndpoint = prev })
	t.Setenv("TEST_BRAVE_KEY", "k-123")

	m := New()
	if err := m.Init(context.Background(), map[string]any{"api_keys": map[string]any{"brave_env": "TEST_BRAVE_KEY"}}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(imagesParams{Query: "Kuding Plus Tea Green World", Count: 5, Source: "web"})
	res, err := m.searchImages(context.Background(), raw)
	if err != nil || !res.Success {
		t.Fatalf("web search ran: %v %+v", err, res)
	}
	out := res.Data.(imagesOutput)
	if gotKey != "k-123" || gotQuery != "Kuding Plus Tea Green World" {
		t.Fatalf("Brave is asked with the key and the words: %q %q", gotKey, gotQuery)
	}
	if out.Count != 1 || out.Results[0].URL != "https://cdn.example/kuding.jpg" || out.Results[0].Site != "app.example" ||
		out.Results[0].Page != "https://app.example/kuding" || out.Results[0].Width != 800 {
		t.Fatalf("each image comes with its page and site, only over https: %+v", out)
	}

	m2 := New()
	_ = m2.Init(context.Background(), map[string]any{"api_keys": map[string]any{"brave_env": "NO_SUCH_KEY_ENV"}})
	if res, _ := m2.searchImages(context.Background(), raw); res.Success {
		t.Fatal("without a Brave key the web source says so")
	}
}
