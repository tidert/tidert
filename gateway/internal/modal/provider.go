// Package modal defines the provider abstraction used by every
// audio/image/video upstream we proxy through gateway-modal-go.
//
// Design notes
// ============
//
// Each modality has its own narrow interface — we intentionally do
// not collapse Audio + Image + Video into a single "Modal" interface,
// because their request/response shapes have nothing in common:
//
//   - TTS = body in, raw bytes (or stream) out.
//   - STT = multipart in, JSON out.
//   - Image gen = body in, JSON ({url|b64}) out, can take 30s.
//   - Image edit = multipart (image + mask) in, JSON out.
//   - Video gen = body in, eventually a video, can take 5 minutes.
//
// A monolithic interface would force every provider to implement
// methods that don't make sense for it (DALL-E doesn't have a TTS
// endpoint; ElevenLabs doesn't have an image-gen endpoint), making
// the registry harder to reason about.
//
// Providers are registered by `model alias`. The registry uses
// gateway-go's models.Repo (provider_slug column) as the source of
// truth — same machinery as chat completions. To add a model:
//  1. INSERT into gateway_models with provider_slug='openai' (etc.)
//  2. INSERT a credential with provider_slug='openai' and
//     category='free'/'pro' as appropriate
//
// No code change required to wire the model in for an existing
// provider.
//
// Provider implementations live under providers/<vendor>/<modality>.go.
package modal

import (
	"context"
	"io"
)

// AudioSpeechRequest is the OpenAI-compat input for /v1/audio/speech.
// Optional fields use a nil pointer to distinguish "client didn't
// send" from "client sent zero".
type AudioSpeechRequest struct {
	Model          string
	Input          string
	Voice          string  // provider-defined; e.g. "alloy" (OpenAI), "Rachel" (ElevenLabs)
	ResponseFormat string  // "mp3" | "wav" | "flac" | "opus" | "aac" | "pcm"
	Speed          float64 // 0 = default
	BaseURL        string  // per-credential override (Azure, mock, local); empty = provider default
}

// AudioSpeechResponse carries the synthesised audio. When Stream is
// non-nil the handler streams it chunk-by-chunk; otherwise Data holds
// the full buffer. Provider implementations should prefer Stream so
// the per-request memory footprint stays flat.
type AudioSpeechResponse struct {
	Stream      io.ReadCloser
	Data        []byte
	ContentType string // e.g. "audio/mpeg", "audio/wav"
	// UsageSeconds is the duration of the produced audio. Used for
	// billing audio-by-the-second on providers that charge that way.
	UsageSeconds float64
	// UsageCharacters is the input character count actually billed —
	// the upstream's own counter, not our naive len(input).
	UsageCharacters int
}

// ImageGenerateRequest is the OpenAI-compat input for
// /v1/images/generations. Most providers accept a subset; we pass
// through what's set and the provider implementation drops what it
// doesn't understand.
type ImageGenerateRequest struct {
	Model          string
	Prompt         string
	N              int    // number of images, default 1
	Size           string // "1024x1024" etc.
	Quality        string // "standard" | "hd" (OpenAI); ignored elsewhere
	Style          string // "vivid" | "natural" (OpenAI)
	ResponseFormat string // "url" | "b64_json"
	User           string // optional, for upstream abuse tracking
	BaseURL        string // per-credential override; empty = provider default
}

type ImageGenerateResponse struct {
	Images []GeneratedImage
}

type GeneratedImage struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

// AudioProvider is implemented once per vendor (OpenAI, ElevenLabs,
// Deepgram, …). A vendor that doesn't support a modality simply
// returns ErrUnsupported.
type AudioProvider interface {
	// Speech synthesises audio from text. Streaming is the default
	// path — the implementation MUST set resp.Stream and the handler
	// pipes it byte-for-byte to the client.
	Speech(ctx context.Context, modelRealID, apiKey string, req AudioSpeechRequest) (*AudioSpeechResponse, error)
}

// ImageProvider mirrors AudioProvider for image generation.
type ImageProvider interface {
	Generate(ctx context.Context, modelRealID, apiKey string, req ImageGenerateRequest) (*ImageGenerateResponse, error)
}

// ImageEditRequest is the OpenAI-compat input for /v1/images/edits.
// `Image` is the source PNG (full image bytes). `Mask` is optional —
// when present, transparent pixels in the mask mark the regions to
// regenerate. When absent, the model auto-detects edit regions from
// the prompt (DALL-E 2 variations-style).
type ImageEditRequest struct {
	Model          string
	Prompt         string
	Image          []byte // PNG only — caller validates upstream constraints (size, square)
	ImageName      string // e.g. "input.png" — sent as the multipart filename
	Mask           []byte // optional PNG with alpha channel
	MaskName       string
	N              int
	Size           string
	ResponseFormat string
	User           string
	BaseURL        string // per-credential override; empty = provider default
}

// ImageEditor is implemented by providers that support inpainting /
// outpainting / mask-based edits as a separate API call. NOT every
// image provider supports it (Stability has multi-step inpainting via
// a different endpoint family; Fal has flux-specific routes). Phase 1
// wires only OpenAI's DALL-E 2 here.
type ImageEditor interface {
	Edit(ctx context.Context, modelRealID, apiKey string, req ImageEditRequest) (*ImageGenerateResponse, error)
}

// VideoGenerateRequest is the gateway-wide input for /v1/videos/generations.
// Modeled loosely on OpenAI's Sora API + Replicate's video conventions —
// neither vendor has standardised this surface yet, so we keep the
// shape minimal and pass through optional vendor-specific knobs via
// Extra.
type VideoGenerateRequest struct {
	Model      string
	Prompt     string
	Duration   int    // seconds; 0 = provider default
	Resolution string // "720p" | "1080p" | "480p"
	AspectRat  string // "16:9" | "9:16" | "1:1"
	Seed       int
	// Extra forwards arbitrary provider-specific knobs (negative_prompt,
	// motion_strength, etc.) — useful escape hatch for callers who want
	// fine-grained control without us standardising every vendor's
	// preset library.
	Extra map[string]any
}

type VideoGenerateResponse struct {
	URL         string // hosted at the upstream's CDN; TTL varies by vendor (~7d on Fal)
	ContentType string // typically "video/mp4"
	DurationS   float64
	Width       int
	Height      int
	Seed        int
}

// VideoProvider mirrors the audio/image interfaces. Each Generate
// call is allowed to block for minutes — the handler wraps it in an
// SSE stream emitting "progress" heartbeats every 10s to keep the
// client connection live through long upstream waits.
type VideoProvider interface {
	Generate(ctx context.Context, modelRealID, apiKey string, req VideoGenerateRequest) (*VideoGenerateResponse, error)
}

// ErrUnsupported is returned by a provider that doesn't implement a
// given modality. The handler converts it to HTTP 400 with a clear
// message ("model X belongs to provider Y, which doesn't support
// audio speech synthesis").
type unsupportedError struct{ Modality, Provider string }

func (e *unsupportedError) Error() string {
	return "modality " + e.Modality + " not supported by provider " + e.Provider
}

func ErrUnsupported(modality, provider string) error {
	return &unsupportedError{Modality: modality, Provider: provider}
}

// IsUnsupported reports whether err is the sentinel returned by
// ErrUnsupported, so handlers can map it to a 400 instead of a 500.
func IsUnsupported(err error) bool {
	_, ok := err.(*unsupportedError)
	return ok
}

// UpstreamError is the common shape every provider implementation
// returns for an upstream non-2xx response. The handler uses it to
// decide what HTTP status to forward back to the client without
// per-provider branching: 4xx → forward verbatim (the upstream said
// "your prompt is bad"), 5xx → mask behind 502 (upstream's fault).
type UpstreamError interface {
	error
	UpstreamStatus() int
	UpstreamBody() string
}

// ── Realtime (WebSocket duplex audio) ─────────────────────────────

// RealtimeOpenOptions is what the handler passes when opening an
// upstream session. We keep it deliberately minimal — provider-
// specific knobs (modalities, voice, turn_detection, tools) flow
// through unchanged inside the `session.update` event the CLIENT
// sends first thing, so we don't have to fork OpenAI's schema here.
type RealtimeOpenOptions struct {
	Model string
	// ClientHeaders is the subset of headers the caller wants
	// forwarded to the upstream (e.g. OpenAI-Project, OpenAI-Org-Id).
	// We never forward `Authorization` — auth is injected by the
	// provider impl using the resolved credential.
	ClientHeaders map[string]string
	// BaseURL is the per-credential/route upstream override
	// (gateway_routes.base_url / provider base_url), resolved from the
	// DB at session open. Accepts http(s):// or ws(s):// — providers
	// normalize the scheme before dialing. Empty = provider default.
	// This is what lets the dashboard point a realtime model at ANY
	// compatible upstream (Speaches, Azure, mock) without a rebuild.
	BaseURL string
}

// RealtimeFrame is one WebSocket message in either direction.
// IsText distinguishes JSON event frames (OpenAI Realtime uses text
// JSON for everything) from binary frames a future provider might
// add (e.g. opus chunks). Phase 3 deals only with text frames.
type RealtimeFrame struct {
	IsText bool
	Data   []byte
}

// RealtimeSession is the duplex pipe to the upstream provider. The
// handler runs two goroutines: one ferries client→upstream, the
// other upstream→client. Close cancels both.
type RealtimeSession interface {
	Read(ctx context.Context) (RealtimeFrame, error)
	Write(ctx context.Context, frame RealtimeFrame) error
	Close(reason string) error
}

// RealtimeProvider opens an upstream realtime session for a given
// model. Phase 3 wires only OpenAI Realtime; ElevenLabs
// Conversational AI lands as a follow-up.
type RealtimeProvider interface {
	Open(ctx context.Context, modelRealID, apiKey string, opts RealtimeOpenOptions) (RealtimeSession, error)
}

// AsUpstream unwraps the chain looking for a provider UpstreamError.
// Implementations satisfy the interface via their own concrete types;
// we accept any of them via the interface contract.
func AsUpstream(err error) (UpstreamError, bool) {
	for err != nil {
		if u, ok := err.(UpstreamError); ok {
			return u, true
		}
		// errors.Unwrap chain — manual walk to avoid pulling errors
		// pkg into this leaf file.
		type unwrapper interface{ Unwrap() error }
		if u, ok := err.(unwrapper); ok {
			err = u.Unwrap()
			continue
		}
		return nil, false
	}
	return nil, false
}
