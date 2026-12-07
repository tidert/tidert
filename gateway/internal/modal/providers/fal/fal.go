// Package fal implements modal.ImageProvider against Fal.ai's
// fal.run synchronous endpoints (Flux schnell, Flux dev, Flux pro,
// SDXL Lightning, …).
//
// Wire format quirks vs OpenAI:
//
//  1. Auth header is `Authorization: Key <key>` — note "Key" instead
//     of "Bearer". Fal uses this to distinguish their server-issued
//     keys from JWT bearer tokens (which they use elsewhere for
//     user-facing playground sessions).
//  2. The model path is the URL itself: POST https://fal.run/<model_path>.
//     Operators put the model path verbatim in
//     gateway_models.real_model_id (e.g. "fal-ai/flux/schnell",
//     "fal-ai/flux-pro/v1.1").
//  3. Body JSON is provider-specific — Flux uses {prompt, image_size,
//     num_images, num_inference_steps, …}; SDXL uses different keys.
//     We pass through the OpenAI-compat field set we can map (prompt,
//     N, size) and let Fal's own defaults handle the rest. Advanced
//     callers can wrap fal.run directly if they need fine control.
//  4. Response shape: `{images: [{url, content_type, file_name,
//     width, height}], seed, has_nsfw_concepts, prompt}`. URLs point
//     to Fal's CDN with ~7-day TTL.
package fal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

const defaultBaseURL = "https://fal.run"

type Provider struct {
	client *http.Client
}

func New() *Provider {
	return &Provider{
		client: &http.Client{
			Timeout: 0,
			Transport: &http.Transport{
				MaxIdleConns:        64,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     90 * time.Second,
				ForceAttemptHTTP2:   true,
			},
		},
	}
}

// generateRequestBody is the Flux family's JSON contract. We send a
// minimal subset — fields Flux understands universally. SDXL routes
// silently ignore the ones they don't recognise.
type generateRequestBody struct {
	Prompt    string `json:"prompt"`
	ImageSize string `json:"image_size,omitempty"`
	NumImages int    `json:"num_images,omitempty"`
	// Flux schnell's sweet spot is 4 steps; Flux dev needs ~28. We let
	// callers ask via the OpenAI-compat `quality` field via a mapping.
	NumInferenceSteps int  `json:"num_inference_steps,omitempty"`
	EnableSafety      bool `json:"enable_safety_checker,omitempty"`
}

type falImage struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type,omitempty"`
	FileName    string `json:"file_name,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
}

type generateResponseBody struct {
	Images          []falImage `json:"images"`
	Seed            int        `json:"seed,omitempty"`
	HasNSFWConcepts []bool     `json:"has_nsfw_concepts,omitempty"`
	Prompt          string     `json:"prompt,omitempty"`
}

func (p *Provider) Generate(ctx context.Context, modelRealID, apiKey string, req modal.ImageGenerateRequest) (*modal.ImageGenerateResponse, error) {
	if apiKey == "" {
		return nil, errors.New("fal: missing api key")
	}
	if req.Prompt == "" {
		return nil, errors.New("fal: prompt is required")
	}
	body := generateRequestBody{
		Prompt:       req.Prompt,
		ImageSize:    falImageSize(req.Size),
		NumImages:    falN(req.N),
		EnableSafety: true,
	}
	if steps := stepsFromQuality(req.Quality, modelRealID); steps > 0 {
		body.NumInferenceSteps = steps
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	// `real_model_id` is the model path verbatim; we trim a leading
	// slash if an operator typed one out of habit.
	path := modelRealID
	if len(path) > 0 && path[0] == '/' {
		path = path[1:]
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		defaultBaseURL+"/"+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Key "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, upstreamErr(resp)
	}
	var out generateResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	imgs := make([]modal.GeneratedImage, 0, len(out.Images))
	for _, im := range out.Images {
		imgs = append(imgs, modal.GeneratedImage{URL: im.URL})
	}
	return &modal.ImageGenerateResponse{Images: imgs}, nil
}

// falImageSize maps the OpenAI "WIDTHxHEIGHT" shorthand into Fal's
// named buckets. Fal accepts named values much faster than arbitrary
// pixel dims (it routes to pre-warmed model variants).
func falImageSize(size string) string {
	switch size {
	case "1024x1024", "512x512":
		return "square_hd"
	case "1024x1792", "768x1344":
		return "portrait_16_9"
	case "1792x1024", "1344x768":
		return "landscape_16_9"
	case "1024x1536":
		return "portrait_4_3"
	case "1536x1024":
		return "landscape_4_3"
	case "":
		return ""
	default:
		// Fal also accepts {width, height} but we keep this provider
		// minimal — operators who need exact pixel control can hit
		// fal.run directly.
		return ""
	}
}

func falN(n int) int {
	if n <= 0 {
		return 1
	}
	if n > 4 {
		// Fal caps at 4 images per call on most Flux variants; asking
		// for more triggers a 422. Clamp here so the SDK contract
		// stays predictable.
		return 4
	}
	return n
}

// stepsFromQuality maps OpenAI's "standard"/"hd" hint into Flux's
// num_inference_steps. Schnell is hard-capped at 4 (further steps
// don't help and waste budget); dev sweet spot is ~28; pro is fixed.
func stepsFromQuality(quality, modelRealID string) int {
	isDev := containsAny(modelRealID, "flux/dev", "flux-dev")
	isSchnell := containsAny(modelRealID, "flux/schnell", "flux-schnell")
	switch quality {
	case "hd":
		if isSchnell {
			return 4 // schnell's max
		}
		if isDev {
			return 50
		}
		return 0
	case "standard", "":
		if isSchnell {
			return 4
		}
		if isDev {
			return 28
		}
		return 0
	}
	return 0
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if indexOf(s, n) >= 0 {
			return true
		}
	}
	return false
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// ── Video generation (Veo, Kling, Sora, Luma via fal.run) ─────────

// videoRequestBody is the lowest common denominator the Flux family
// shares for video. Each model has its own knobs (Veo: duration only;
// Kling: aspect_ratio; Sora: full Sora kit) — we forward the union
// here and providers ignore what they don't recognise.
type videoRequestBody struct {
	Prompt      string `json:"prompt"`
	Duration    int    `json:"duration,omitempty"`
	AspectRatio string `json:"aspect_ratio,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	Seed        int    `json:"seed,omitempty"`
}

type falVideo struct {
	URL         string  `json:"url"`
	ContentType string  `json:"content_type,omitempty"`
	FileSize    int     `json:"file_size,omitempty"`
	Duration    float64 `json:"duration,omitempty"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
}

type videoResponseBody struct {
	Video falVideo `json:"video"`
	Seed  int      `json:"seed,omitempty"`
}

// Generate is the VideoProvider impl. It calls fal.run synchronously
// — Fal holds the connection while their backend runs the model. Most
// video models complete in 60-180s; the handler wraps this in SSE
// heartbeats so the client connection stays live through the wait.
func (p *Provider) GenerateVideo(ctx context.Context, modelRealID, apiKey string, req modal.VideoGenerateRequest) (*modal.VideoGenerateResponse, error) {
	if apiKey == "" {
		return nil, errors.New("fal: missing api key")
	}
	if req.Prompt == "" {
		return nil, errors.New("fal: prompt is required")
	}
	body := videoRequestBody{
		Prompt:      req.Prompt,
		Duration:    req.Duration,
		AspectRatio: req.AspectRat,
		Resolution:  req.Resolution,
		Seed:        req.Seed,
	}
	// Merge Extra map so callers can pass through vendor-specific
	// knobs (negative_prompt, motion_strength, …) without us
	// standardising every option.
	payloadMap := map[string]any{}
	if data, _ := json.Marshal(body); len(data) > 0 {
		_ = json.Unmarshal(data, &payloadMap)
	}
	for k, v := range req.Extra {
		payloadMap[k] = v
	}
	payload, err := json.Marshal(payloadMap)
	if err != nil {
		return nil, err
	}

	path := modelRealID
	if len(path) > 0 && path[0] == '/' {
		path = path[1:]
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		defaultBaseURL+"/"+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Key "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, upstreamErr(resp)
	}
	var out videoResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	contentType := out.Video.ContentType
	if contentType == "" {
		contentType = "video/mp4"
	}
	return &modal.VideoGenerateResponse{
		URL:         out.Video.URL,
		ContentType: contentType,
		DurationS:   out.Video.Duration,
		Width:       out.Video.Width,
		Height:      out.Video.Height,
		Seed:        out.Seed,
	}, nil
}

// VideoProvider returns a thin wrapper that exposes the video
// Generate method under the modal.VideoProvider interface name
// (which is `Generate`, conflicting with the image one). The wrapper
// lets us keep both methods on the same package while satisfying
// each interface separately.
func (p *Provider) VideoProvider() modal.VideoProvider {
	return &videoFacade{p: p}
}

type videoFacade struct{ p *Provider }

func (f *videoFacade) Generate(ctx context.Context, modelRealID, apiKey string, req modal.VideoGenerateRequest) (*modal.VideoGenerateResponse, error) {
	return f.p.GenerateVideo(ctx, modelRealID, apiKey, req)
}

// UpstreamError mirrors the openai/elevenlabs/stability shape so the
// modal package's AsUpstream helper handles all four uniformly.
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("fal upstream %d: %s", e.Status, e.Body)
}

func (e *UpstreamError) UpstreamStatus() int  { return e.Status }
func (e *UpstreamError) UpstreamBody() string { return e.Body }

func upstreamErr(resp *http.Response) error {
	const max = 8 * 1024
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, max))
	return &UpstreamError{
		Status: resp.StatusCode,
		Body:   string(buf),
	}
}
