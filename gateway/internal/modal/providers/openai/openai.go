// Package openai implements modal.AudioProvider + modal.ImageProvider
// against OpenAI's official audio + images endpoints.
//
// Wire format: OpenAI's REST API. We translate from the gateway's
// `modal.AudioSpeechRequest` / `ImageGenerateRequest` shapes (which
// are themselves OpenAI-compat) into the upstream JSON body and stream
// the response back to our handler verbatim. No buffering of the full
// audio in memory — io.Copy on resp.Body to the client.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tidert/tidert/gateway/internal/modal"
)

const defaultBaseURL = "https://api.openai.com"

// Provider is concurrency-safe — http.Client is goroutine-safe and
// holds no per-request state. One instance serves every inflight
// request; nothing to pool here.
type Provider struct {
	client *http.Client
}

// New constructs a Provider with an HTTP client sized for high-fanout
// streaming. Idle conns kept warm so we don't pay the TLS handshake
// price on every TTS request.
func New() *Provider {
	return &Provider{
		client: &http.Client{
			// Total request budget includes the upstream warmup + the
			// full byte stream. TTS responses are typically <5s but
			// long-form (5K char input) can stretch to 30s. The handler
			// enforces its own ctx deadline on top; this is the safety
			// net for a hung TLS connection.
			Timeout: 0, // managed via ctx in Speech / Generate
			Transport: &http.Transport{
				MaxIdleConns:        128,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     90 * time.Second,
				DisableCompression:  false,
				ForceAttemptHTTP2:   true,
			},
		},
	}
}

// ── Audio speech ───────────────────────────────────────────────────

type speechRequestBody struct {
	Model          string  `json:"model"`
	Input          string  `json:"input"`
	Voice          string  `json:"voice"`
	ResponseFormat string  `json:"response_format,omitempty"`
	Speed          float64 `json:"speed,omitempty"`
}

func (p *Provider) Speech(ctx context.Context, modelRealID, apiKey string, req modal.AudioSpeechRequest) (*modal.AudioSpeechResponse, error) {
	if apiKey == "" {
		return nil, errors.New("openai: missing api key")
	}
	body := speechRequestBody{
		Model: modelRealID,
		Input: req.Input,
		Voice: voiceOrDefault(req.Voice),
	}
	if req.ResponseFormat != "" {
		body.ResponseFormat = req.ResponseFormat
	}
	if req.Speed > 0 {
		body.Speed = req.Speed
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		pickBaseURL(p, req.BaseURL)+"/v1/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", contentTypeForFormat(body.ResponseFormat))

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, upstreamErr(resp)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = contentTypeForFormat(body.ResponseFormat)
	}
	return &modal.AudioSpeechResponse{
		Stream:          resp.Body, // handler closes after io.Copy
		ContentType:     ct,
		UsageCharacters: len(req.Input),
	}, nil
}

func voiceOrDefault(v string) string {
	if v == "" {
		return "alloy"
	}
	return v
}

func contentTypeForFormat(f string) string {
	switch strings.ToLower(f) {
	case "wav":
		return "audio/wav"
	case "flac":
		return "audio/flac"
	case "opus":
		return "audio/opus"
	case "aac":
		return "audio/aac"
	case "pcm":
		return "audio/L16"
	case "mp3", "":
		return "audio/mpeg"
	default:
		return "audio/mpeg"
	}
}

// ── Image generations ──────────────────────────────────────────────

type generateRequestBody struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              int    `json:"n,omitempty"`
	Size           string `json:"size,omitempty"`
	Quality        string `json:"quality,omitempty"`
	Style          string `json:"style,omitempty"`
	ResponseFormat string `json:"response_format,omitempty"`
	User           string `json:"user,omitempty"`
}

type generateResponseBody struct {
	Created int                    `json:"created"`
	Data    []modal.GeneratedImage `json:"data"`
}

func (p *Provider) Generate(ctx context.Context, modelRealID, apiKey string, req modal.ImageGenerateRequest) (*modal.ImageGenerateResponse, error) {
	if apiKey == "" {
		return nil, errors.New("openai: missing api key")
	}
	body := generateRequestBody{
		Model:          modelRealID,
		Prompt:         req.Prompt,
		N:              req.N,
		Size:           req.Size,
		Quality:        req.Quality,
		Style:          req.Style,
		ResponseFormat: req.ResponseFormat,
		User:           req.User,
	}
	if body.N <= 0 {
		body.N = 1
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		pickBaseURL(p, req.BaseURL)+"/v1/images/generations", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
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
	return &modal.ImageGenerateResponse{Images: out.Data}, nil
}

// ── Image edits (DALL-E 2 only on OpenAI as of Phase 1) ───────────

// Edit calls POST /v1/images/edits with a multipart body. OpenAI
// requires PNG, square image, < 4 MB. We pass through the caller's
// bytes verbatim and let the upstream validate — surfacing the 400
// directly to the SDK so the user knows what to fix.
func (p *Provider) Edit(ctx context.Context, modelRealID, apiKey string, req modal.ImageEditRequest) (*modal.ImageGenerateResponse, error) {
	if apiKey == "" {
		return nil, errors.New("openai: missing api key")
	}
	if len(req.Image) == 0 {
		return nil, errors.New("openai: image bytes required")
	}
	var buf bytes.Buffer
	mp := multipart.NewWriter(&buf)
	imgPart, err := mp.CreateFormFile("image", filenameOr(req.ImageName, "image.png"))
	if err != nil {
		return nil, err
	}
	if _, err := imgPart.Write(req.Image); err != nil {
		return nil, err
	}
	if len(req.Mask) > 0 {
		maskPart, err := mp.CreateFormFile("mask", filenameOr(req.MaskName, "mask.png"))
		if err != nil {
			return nil, err
		}
		if _, err := maskPart.Write(req.Mask); err != nil {
			return nil, err
		}
	}
	_ = mp.WriteField("prompt", req.Prompt)
	_ = mp.WriteField("model", modelRealID)
	if req.N > 0 {
		_ = mp.WriteField("n", strconv.Itoa(req.N))
	}
	if req.Size != "" {
		_ = mp.WriteField("size", req.Size)
	}
	if req.ResponseFormat != "" {
		_ = mp.WriteField("response_format", req.ResponseFormat)
	}
	if req.User != "" {
		_ = mp.WriteField("user", req.User)
	}
	_ = mp.Close()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		pickBaseURL(p, req.BaseURL)+"/v1/images/edits", &buf)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", mp.FormDataContentType())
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
	return &modal.ImageGenerateResponse{Images: out.Data}, nil
}

func filenameOr(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return name
}

// ── Shared helpers ─────────────────────────────────────────────────

// pickBaseURL chooses, in order: per-request override (from the
// resolved credential's BaseURL — Azure-hosted OpenAI, local
// llama-via-OpenAI-compat, our load-test mockupstream on :8004), then
// the provider's struct default if non-empty, else api.openai.com.
func pickBaseURL(_ *Provider, perRequest string) string {
	if perRequest != "" {
		return strings.TrimSuffix(strings.TrimRight(perRequest, "/"), "/v1")
	}
	return defaultBaseURL
}

// upstreamErr reads a (typically small) JSON error body and wraps it
// in a Go error preserving the upstream status + message. The handler
// uses this to decide HTTP status to forward to the client.
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("openai upstream %d: %s", e.Status, e.Body)
}

// UpstreamStatus + UpstreamBody satisfy modal.UpstreamError so the
// handler's error-formatting helper can recognise any provider's
// error without type-switching per vendor.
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
