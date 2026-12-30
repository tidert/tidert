package transcribe

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/gateway/internal/credentials"
)

func TestForwardStripsTrailingV1FromBaseURL(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/openai/v1/audio/transcriptions", "/openai/v1/audio/translations", "/v1/audio/transcriptions":
			_, _ = io.WriteString(w, `{"text":"ok"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h := &Handler{}
	withV1 := &credentials.Resolved{Compat: "openai", APIKey: "k", BaseURL: srv.URL + "/openai/v1/"}
	if _, _, status, err := h.forward(context.Background(), withV1, []byte("a"), "a.ogg", "whisper-1", nil, nil, "", "json", nil, modeTranscribe); err != nil || status != http.StatusOK {
		t.Fatalf("transcribe with /v1 base_url: status=%d err=%v paths=%v", status, err, paths)
	}
	if _, _, status, err := h.forward(context.Background(), withV1, []byte("a"), "a.ogg", "whisper-1", nil, nil, "", "json", nil, modeTranslate); err != nil || status != http.StatusOK {
		t.Fatalf("translate with /v1 base_url: status=%d err=%v paths=%v", status, err, paths)
	}
	withoutV1 := &credentials.Resolved{Compat: "openai", APIKey: "k", BaseURL: srv.URL}
	if _, _, status, err := h.forward(context.Background(), withoutV1, []byte("a"), "a.ogg", "whisper-1", nil, nil, "", "json", nil, modeTranscribe); err != nil || status != http.StatusOK {
		t.Fatalf("transcribe without /v1 base_url: status=%d err=%v paths=%v", status, err, paths)
	}

	want := []string{
		"POST /openai/v1/audio/transcriptions",
		"POST /openai/v1/audio/translations",
		"POST /v1/audio/transcriptions",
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
