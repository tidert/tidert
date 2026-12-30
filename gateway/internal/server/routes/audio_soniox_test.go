package routes

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidert/tidert/gateway/internal/credentials"
	"github.com/tidert/tidert/gateway/internal/transcribe"
)

// The dialect of the provider chooses the protocol: Soniox's own, or OpenAI's with the hints in its fields.
func TestTranscriptionSpeaksTheProvidersDialect(t *testing.T) {
	var paths []string
	var language, prompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/audio/transcriptions") {
			language, prompt = r.FormValue("language"), r.FormValue("prompt")
			_, _ = io.WriteString(w, `{"text":"hello","duration":1}`)
			return
		}
		http.Error(w, "busy", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	h := &AudioHandler{}
	ask := func(compat string) int {
		cred := &credentials.Resolved{Compat: compat, APIKey: "k", BaseURL: srv.URL}
		_, _, status, _ := h.forward(context.Background(), cred, []byte("a"), "a.ogg", "m", []string{"fr"}, []string{"Nova"}, "", "verbose_json", nil)
		return status
	}
	if status := ask(transcribe.SonioxDialect); status != http.StatusTooManyRequests || paths[0] != "POST /v1/files" {
		t.Fatalf("soniox: status %d, calls %v", status, paths)
	}
	if status := ask("openai_compat"); status != http.StatusOK || paths[1] != "POST /v1/audio/transcriptions" || language != "fr" || prompt != "Nova" {
		t.Fatalf("openai: status %d, calls %v, language %q, prompt %q", status, paths, language, prompt)
	}
}

func TestTranscriptionStripsTrailingV1FromOpenAICompatBaseURL(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/openai/v1/audio/transcriptions" {
			_, _ = io.WriteString(w, `{"text":"ok","duration":1}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	h := &AudioHandler{}
	cred := &credentials.Resolved{Compat: "openai", APIKey: "k", BaseURL: srv.URL + "/openai/v1"}
	_, _, status, err := h.forward(context.Background(), cred, []byte("a"), "a.ogg", "whisper-large-v3", nil, nil, "", "json", nil)
	if err != nil || status != http.StatusOK {
		t.Fatalf("expected 200 without /v1/v1 duplication, got status=%d err=%v paths=%v", status, err, paths)
	}
	if len(paths) != 1 || paths[0] != "POST /openai/v1/audio/transcriptions" {
		t.Fatalf("unexpected upstream paths: %v", paths)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err = h.forward(canceled, cred, []byte("a"), "a.ogg", "whisper-large-v3", nil, nil, "", "json", nil)
	if err == nil || len(paths) != 1 {
		t.Fatalf("expected canceled context to abort before upstream call, err=%v paths=%v", err, paths)
	}
}
