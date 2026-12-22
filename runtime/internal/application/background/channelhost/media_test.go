package channelhost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

func TestReceivedFilesReachTheTurn(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media/photo", "/media/note", "/media/silence":
			_, _ = io.WriteString(w, "bytes of "+r.URL.Path)
		case "/media/down":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer platform.Close()
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Runtime-User") != "u1" || r.Header.Get("Authorization") != "Bearer sk" {
			t.Errorf("%s without the key or the user", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/v1/files":
			_ = json.NewEncoder(w).Encode(Attachment{Hash: string(body), MIME: r.Header.Get("Content-Type"), Name: r.URL.Query().Get("name"), Size: int64(len(body))})
		case strings.HasSuffix(string(body), "silence"):
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"transcription_unavailable","message":"none","retryable":true}}`)
		case r.URL.Query().Get("agent") == "helper":
			_, _ = io.WriteString(w, `{"text":" book the hotel "}`)
		}
	}))
	defer runtime.Close()

	root, tmp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	installEcho(t, root, "1.0.0")
	h := NewHost(newStore(t), channel.Catalog{Dirs: []string{root}}, fakePeople{}, NewAPI(runtime.URL, func(string) string { return "sk" }), Settings{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	spec := InstanceSpec{ID: "one", App: "helper", Channel: "echo@1"}
	if err := h.Open(ctx, spec, map[string]any{"api_base": platform.URL, "webhook_secret": "s"}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.CloseInstance(context.Background(), "one") }()
	_, plugin, _ := h.instance("one")
	read := func(limit int64, parts ...channel.Part) (string, []Attachment, error) {
		return h.read(ctx, spec, plugin, limit, Person{UserID: "u1"}, channel.Event{Parts: parts})
	}
	photo := channel.Part{Type: channel.PartImage, Ref: "photo", MIME: "image/png", Name: "stage.png", Size: 20}

	text, files, err := read(0, channel.Part{Type: channel.PartText, Text: "the stage"}, photo, channel.Part{Type: channel.PartAudio, Ref: "note", MIME: "audio/ogg"})
	if err != nil || text != "the stage\n[Voice note] book the hotel" {
		t.Fatalf("%q, %v", text, err)
	}
	if len(files) != 1 || files[0] != (Attachment{Hash: "bytes of /media/photo", MIME: "image/png", Name: "stage.png", Size: 21}) {
		t.Fatalf("%+v", files)
	}

	if text, files, err = read(0, photo); text != "[The person sent stage.png without a message.]" || len(files) != 1 || err != nil {
		t.Fatalf("a photo alone: %q, %v, %v", text, files, err)
	}

	for name, c := range map[string]struct {
		limit int64
		part  channel.Part
		want  string
	}{
		"a file the platform lost":  {0, channel.Part{Type: channel.PartFile, Ref: "gone", Name: "rider.pdf"}, "a file (rider.pdf)"},
		"a file over the limit":     {10, photo, "an image (stage.png)"},
		"one that hides its size":   {10, channel.Part{Type: channel.PartImage, Ref: "photo"}, "an image"},
		"no speech service to hear": {0, channel.Part{Type: channel.PartAudio, Ref: "silence"}, "a voice note"},
	} {
		text, files, err := read(c.limit, c.part)
		if want := "[The person sent " + c.want + " that could not be read.]"; text != want || len(files) != 0 || err != nil {
			t.Errorf("%s: %q, %v, %v", name, text, files, err)
		}
	}
	if _, _, err := read(0, channel.Part{Type: channel.PartImage, Ref: "down"}); !channel.IsRetryable(err) {
		t.Errorf("a platform that is down is tried again later: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "channel-media-*")); len(left) != 0 {
		t.Errorf("received files left on the disk: %v", left)
	}
}
