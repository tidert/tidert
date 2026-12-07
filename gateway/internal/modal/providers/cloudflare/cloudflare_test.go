package cloudflare

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

type seen struct {
	path string
	auth string
	body map[string]any
}

func fakeWorkersAI(t *testing.T, reply func(path string, body map[string]any) (string, []byte)) (string, *seen) {
	t.Helper()
	last := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		last.path, last.auth, last.body = r.URL.Path, r.Header.Get("Authorization"), map[string]any{}
		_ = json.Unmarshal(raw, &last.body)
		ctype, out := reply(r.URL.Path, last.body)
		w.Header().Set("Content-Type", ctype)
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/client/v4/accounts/acc/ai/v1", last
}

func TestSpeech_FrenchMeloTTSComesBackAsPCMAt24kHz(t *testing.T) {
	mp3, err := os.ReadFile("testdata/sample.mp3")
	if err != nil {
		t.Fatal(err)
	}
	base, last := fakeWorkersAI(t, func(string, map[string]any) (string, []byte) {
		out, _ := json.Marshal(map[string]any{"success": true, "result": map[string]any{"audio": base64.StdEncoding.EncodeToString(mp3)}})
		return "application/json", out
	})
	res, err := New().Speech(context.Background(), "@cf/myshell-ai/melotts", "cf-key", modal.AudioSpeechRequest{
		Input: "Bonjour, vous êtes bien chez Boulangerie Martin.", Voice: "fr-FR", ResponseFormat: "pcm", BaseURL: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	if last.path != "/client/v4/accounts/acc/ai/run/@cf/myshell-ai/melotts" || last.auth != "Bearer cf-key" {
		t.Fatalf("native run endpoint: %s %s", last.path, last.auth)
	}
	if last.body["lang"] != "fr" || !strings.HasPrefix(last.body["prompt"].(string), "Bonjour") {
		t.Fatalf("body: %v", last.body)
	}
	if res.ContentType != "audio/pcm" || len(res.Data) < 2000 || len(res.Data)%2 != 0 || res.UsageSeconds <= 0 {
		t.Fatalf("pcm: %s %d bytes %.2fs", res.ContentType, len(res.Data), res.UsageSeconds)
	}
	loud := 0
	for i := 0; i+1 < len(res.Data); i += 2 {
		if v := int16(binary.LittleEndian.Uint16(res.Data[i:])); v > 500 || v < -500 {
			loud++
		}
	}
	if loud == 0 {
		t.Fatal("the decoded audio is silent")
	}
}

func TestSpeech_AuraAsksForRawPCMDirectly(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	base, last := fakeWorkersAI(t, func(string, map[string]any) (string, []byte) { return "audio/wav", pcm })
	res, err := New().Speech(context.Background(), "@cf/deepgram/aura-1", "k", modal.AudioSpeechRequest{
		Input: "Hello", Voice: "asteria", ResponseFormat: "pcm", BaseURL: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	if last.body["encoding"] != "linear16" || last.body["container"] != "none" || last.body["sample_rate"] != float64(24000) || last.body["speaker"] != "asteria" {
		t.Fatalf("aura body: %v", last.body)
	}
	if string(res.Data) != string(pcm) || res.ContentType != "audio/pcm" {
		t.Fatalf("aura audio: %v", res)
	}
}

func TestImages_FluxJSONAndSDXLBinaryBothBecomeBase64(t *testing.T) {
	png := []byte("\x89PNG fake image bytes")
	base, last := fakeWorkersAI(t, func(path string, _ map[string]any) (string, []byte) {
		if strings.Contains(path, "flux") {
			out, _ := json.Marshal(map[string]any{"success": true, "result": map[string]any{"image": "/9j/flux"}})
			return "application/json", out
		}
		return "image/png", png
	})
	res, err := New().Generate(context.Background(), "@cf/black-forest-labs/flux-1-schnell", "k", modal.ImageGenerateRequest{
		Prompt: "Une vitrine de boulangerie au matin", N: 2, ResponseFormat: "url", BaseURL: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	if last.body["steps"] != float64(4) || len(res.Images) != 2 || res.Images[0].B64JSON != "/9j/flux" || res.Images[0].URL != "data:image/jpeg;base64,/9j/flux" {
		t.Fatalf("flux: %+v %v", res, last.body)
	}
	res, err = New().Generate(context.Background(), "@cf/stabilityai/stable-diffusion-xl-base-1.0", "k", modal.ImageGenerateRequest{
		Prompt: "logo", Size: "1024x768", BaseURL: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	if last.body["width"] != float64(1024) || last.body["height"] != float64(768) || res.Images[0].B64JSON != base64.StdEncoding.EncodeToString(png) {
		t.Fatalf("sdxl: %+v %v", res, last.body)
	}
}

func TestErrors_KeepTheUpstreamStatusAndMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"errors":[{"message":"rate limited"}]}`))
	}))
	defer srv.Close()
	_, err := New().Generate(context.Background(), "@cf/black-forest-labs/flux-1-schnell", "k", modal.ImageGenerateRequest{Prompt: "x", BaseURL: srv.URL + "/client/v4/accounts/a/ai/v1"})
	up, ok := modal.AsUpstream(err)
	if !ok || up.UpstreamStatus() != 429 || !strings.Contains(up.UpstreamBody(), "rate limited") {
		t.Fatalf("err: %v", err)
	}
	_, err = New().Generate(context.Background(), "m", "k", modal.ImageGenerateRequest{Prompt: "x", BaseURL: "https://api.openai.com/v1"})
	if err == nil {
		t.Fatal("a non Workers AI base URL is refused")
	}
}

func TestLanguage(t *testing.T) {
	for in, want := range map[string]string{"fr-FR": "fr", "en": "en", "ja": "jp", "ko_KR": "kr", "": "fr", "de": "fr"} {
		if got := language(in); got != want {
			t.Fatalf("%q -> %q, want %q", in, got, want)
		}
	}
}
