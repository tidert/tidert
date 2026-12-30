package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/gateway/internal/modal"
)

func TestProviderStripsTrailingV1FromBaseURL(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "mp3")
		case "/v1/images/generations", "/v1/images/edits":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"created":1,"data":[{"b64_json":"AA=="}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := New()
	baseWithV1 := srv.URL + "/v1/"

	speech, err := p.Speech(context.Background(), "tts-1", "sk-test", modal.AudioSpeechRequest{
		Input:   "hello",
		BaseURL: baseWithV1,
	})
	if err != nil {
		t.Fatalf("Speech with /v1 BaseURL failed: %v (paths=%v)", err, paths)
	}
	_ = speech.Stream.Close()

	if _, err := p.Generate(context.Background(), "gpt-image-1", "sk-test", modal.ImageGenerateRequest{
		Prompt:  "mountain",
		BaseURL: baseWithV1,
	}); err != nil {
		t.Fatalf("Generate with /v1 BaseURL failed: %v (paths=%v)", err, paths)
	}

	if _, err := p.Edit(context.Background(), "dall-e-2", "sk-test", modal.ImageEditRequest{
		Image:   []byte("png"),
		Prompt:  "sky",
		BaseURL: baseWithV1,
	}); err != nil {
		t.Fatalf("Edit with /v1 BaseURL failed: %v (paths=%v)", err, paths)
	}

	want := []string{
		"POST /v1/audio/speech",
		"POST /v1/images/generations",
		"POST /v1/images/edits",
	}
	if len(paths) != len(want) {
		t.Fatalf("got paths %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("path[%d] = %q, want %q", i, paths[i], want[i])
		}
	}
}
