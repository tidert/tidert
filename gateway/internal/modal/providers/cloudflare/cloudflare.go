package cloudflare

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	mp3 "github.com/hajimehoshi/go-mp3"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

const pcmRate = 24000

type Provider struct {
	HTTP *http.Client
}

func New() *Provider {
	return &Provider{HTTP: &http.Client{Timeout: 120 * time.Second}}
}

func IsWorkersAI(baseURL string) bool {
	return strings.Contains(baseURL, "api.cloudflare.com") && strings.Contains(baseURL, "/ai")
}

type upstreamError struct {
	status int
	body   string
}

func (e *upstreamError) Error() string        { return fmt.Sprintf("cloudflare %d: %s", e.status, e.body) }
func (e *upstreamError) UpstreamStatus() int  { return e.status }
func (e *upstreamError) UpstreamBody() string { return e.body }

func runURL(base, model string) (string, error) {
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
	if !strings.HasSuffix(base, "/ai") {
		return "", fmt.Errorf("cloudflare: %q is not a Workers AI base URL", base)
	}
	if model == "" {
		return base + "/run", nil
	}
	return base + "/run/" + model, nil
}

func (p *Provider) run(ctx context.Context, baseURL, model, apiKey string, body any) ([]byte, string, error) {
	url, err := runURL(baseURL, model)
	if err != nil {
		return nil, "", err
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 400 {
		msg := string(raw)
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return nil, "", &upstreamError{status: resp.StatusCode, body: msg}
	}
	return raw, resp.Header.Get("Content-Type"), nil
}

type envelope struct {
	Result  json.RawMessage `json:"result"`
	Success bool            `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func decodeEnvelope(raw []byte, into any) error {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("cloudflare: decode response: %w", err)
	}
	if !env.Success && len(env.Errors) > 0 {
		return &upstreamError{status: http.StatusBadGateway, body: env.Errors[0].Message}
	}
	if len(env.Result) == 0 {
		return json.Unmarshal(raw, into)
	}
	return json.Unmarshal(env.Result, into)
}

func isJSON(contentType string, raw []byte) bool {
	return strings.Contains(contentType, "json") || bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}

func (p *Provider) Speech(ctx context.Context, model, apiKey string, req modal.AudioSpeechRequest) (*modal.AudioSpeechResponse, error) {
	pcm := strings.EqualFold(req.ResponseFormat, "pcm")
	chars := len([]rune(req.Input))
	if strings.Contains(model, "deepgram/aura") {
		body := map[string]any{"text": req.Input}
		if req.Voice != "" {
			body["speaker"] = req.Voice
		}
		if pcm {
			body["encoding"], body["sample_rate"], body["container"] = "linear16", pcmRate, "none"
		} else {
			body["encoding"] = "mp3"
		}
		raw, ctype, err := p.run(ctx, req.BaseURL, model, apiKey, body)
		if err != nil {
			return nil, err
		}
		if isJSON(ctype, raw) {
			var out struct {
				Audio string `json:"audio"`
			}
			if err := decodeEnvelope(raw, &out); err != nil {
				return nil, err
			}
			if raw, err = base64.StdEncoding.DecodeString(out.Audio); err != nil {
				return nil, fmt.Errorf("cloudflare: audio is not base64: %w", err)
			}
		}
		if pcm {
			return &modal.AudioSpeechResponse{Data: raw, ContentType: "audio/pcm", UsageCharacters: chars, UsageSeconds: pcmSeconds(raw)}, nil
		}
		return &modal.AudioSpeechResponse{Data: raw, ContentType: "audio/mpeg", UsageCharacters: chars}, nil
	}

	body := map[string]any{"prompt": req.Input, "lang": language(req.Voice)}
	raw, ctype, err := p.run(ctx, req.BaseURL, model, apiKey, body)
	if err != nil {
		return nil, err
	}
	audio := raw
	if isJSON(ctype, raw) {
		var out struct {
			Audio string `json:"audio"`
		}
		if err := decodeEnvelope(raw, &out); err != nil {
			return nil, err
		}
		if audio, err = base64.StdEncoding.DecodeString(out.Audio); err != nil {
			return nil, fmt.Errorf("cloudflare: audio is not base64: %w", err)
		}
	}
	if !pcm {
		return &modal.AudioSpeechResponse{Data: audio, ContentType: "audio/mpeg", UsageCharacters: chars}, nil
	}
	samples, err := mp3ToPCM(audio, pcmRate)
	if err != nil {
		return nil, err
	}
	return &modal.AudioSpeechResponse{Data: samples, ContentType: "audio/pcm", UsageCharacters: chars, UsageSeconds: pcmSeconds(samples)}, nil
}

func language(voice string) string {
	v := strings.ToLower(strings.TrimSpace(voice))
	if i := strings.IndexAny(v, "-_"); i > 0 {
		v = v[:i]
	}
	switch v {
	case "ja":
		return "jp"
	case "ko":
		return "kr"
	case "en", "fr", "es", "zh", "jp", "kr":
		return v
	}
	return "fr"
}

func pcmSeconds(pcm []byte) float64 {
	return float64(len(pcm)/2) / pcmRate
}

func mp3ToPCM(data []byte, rate int) ([]byte, error) {
	dec, err := mp3.NewDecoder(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("cloudflare: decode mp3: %w", err)
	}
	stereo, err := io.ReadAll(dec)
	if err != nil {
		return nil, fmt.Errorf("cloudflare: decode mp3: %w", err)
	}
	n := len(stereo) / 4
	mono := make([]int16, n)
	for i := 0; i < n; i++ {
		l := int32(int16(binary.LittleEndian.Uint16(stereo[4*i:])))
		r := int32(int16(binary.LittleEndian.Uint16(stereo[4*i+2:])))
		mono[i] = int16((l + r) / 2)
	}
	out := resample(mono, dec.SampleRate(), rate)
	buf := make([]byte, 2*len(out))
	for i, s := range out {
		binary.LittleEndian.PutUint16(buf[2*i:], uint16(s))
	}
	return buf, nil
}

func resample(in []int16, from, to int) []int16 {
	if from == to || from <= 0 || len(in) == 0 {
		return in
	}
	n := int(int64(len(in)) * int64(to) / int64(from))
	out := make([]int16, n)
	for i := range out {
		pos := float64(i) * float64(from) / float64(to)
		j := int(pos)
		if j >= len(in)-1 {
			out[i] = in[len(in)-1]
			continue
		}
		frac := pos - float64(j)
		out[i] = int16(float64(in[j])*(1-frac) + float64(in[j+1])*frac)
	}
	return out
}

func (p *Provider) Generate(ctx context.Context, model, apiKey string, req modal.ImageGenerateRequest) (*modal.ImageGenerateResponse, error) {
	n := req.N
	if n <= 0 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	body := map[string]any{"prompt": req.Prompt}
	if strings.Contains(model, "flux") {
		body["steps"] = 4
	} else if w, h, ok := size(req.Size); ok {
		body["width"], body["height"] = w, h
	}
	out := &modal.ImageGenerateResponse{}
	for i := 0; i < n; i++ {
		raw, ctype, err := p.run(ctx, req.BaseURL, model, apiKey, body)
		if err != nil {
			return nil, err
		}
		var b64 string
		if isJSON(ctype, raw) {
			var res struct {
				Image string `json:"image"`
			}
			if err := decodeEnvelope(raw, &res); err != nil {
				return nil, err
			}
			b64 = res.Image
		} else {
			b64 = base64.StdEncoding.EncodeToString(raw)
		}
		if b64 == "" {
			return nil, &upstreamError{status: http.StatusBadGateway, body: "no image in the response"}
		}
		img := modal.GeneratedImage{B64JSON: b64}
		if strings.EqualFold(req.ResponseFormat, "url") {
			img.URL = "data:" + mimeOf(b64) + ";base64," + b64
		}
		out.Images = append(out.Images, img)
	}
	return out, nil
}

func size(s string) (int, int, bool) {
	parts := strings.SplitN(strings.ToLower(s), "x", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w < 256 || h < 256 || w > 2048 || h > 2048 {
		return 0, 0, false
	}
	return w, h, true
}

func mimeOf(b64 string) string {
	switch {
	case strings.HasPrefix(b64, "/9j/"):
		return "image/jpeg"
	case strings.HasPrefix(b64, "UklGR"):
		return "image/webp"
	}
	return "image/png"
}
