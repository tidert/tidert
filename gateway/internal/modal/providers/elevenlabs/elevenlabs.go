// Package elevenlabs implements modal.AudioProvider against ElevenLabs'
// text-to-speech v1 API.
//
// ElevenLabs' wire format diverges from OpenAI in three notable ways
// we translate at the edge:
//
//  1. Auth header is "xi-api-key: <key>", NOT "Authorization: Bearer …".
//  2. The voice is part of the URL: POST /v1/text-to-speech/{voice_id}.
//     OpenAI puts it in the body. We accept the OpenAI-style "voice"
//     field and forward it as voice_id verbatim — the caller is
//     expected to pass an ElevenLabs voice_id (UUID or premade name
//     like "Rachel"; ElevenLabs accepts both).
//  3. The model is "model_id" in the body, lowercase snake_case.
//
// Streaming: ElevenLabs returns the audio bytes in the response body
// chunked by HTTP/2; we pipe resp.Body straight to the handler so the
// per-request memory footprint stays at one 32 KB read buffer.
package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/tidert/tidert/gateway/internal/modal"
)

const defaultBaseURL = "https://api.elevenlabs.io"

type Provider struct {
	client *http.Client
}

func New() *Provider {
	return &Provider{
		client: &http.Client{
			Timeout: 0,
			Transport: &http.Transport{
				MaxIdleConns:        128,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     90 * time.Second,
				ForceAttemptHTTP2:   true,
			},
		},
	}
}

// speechRequestBody is the documented v1/text-to-speech shape. We
// expose only the fields the OpenAI-compat translation needs; advanced
// settings (voice_settings.stability, similarity_boost, …) can be
// surfaced later via vendor-specific extensions on the request.
type speechRequestBody struct {
	Text    string `json:"text"`
	ModelID string `json:"model_id"`
	// Output format is passed via query param (?output_format=mp3_44100_128)
	// per ElevenLabs docs; the body field is for future shape changes.
}

func (p *Provider) Speech(ctx context.Context, modelRealID, apiKey string, req modal.AudioSpeechRequest) (*modal.AudioSpeechResponse, error) {
	if apiKey == "" {
		return nil, errors.New("elevenlabs: missing api key")
	}
	voiceID := req.Voice
	if voiceID == "" {
		// ElevenLabs' default premade voice — Rachel.
		voiceID = "21m00Tcm4TlvDq8ikWAM"
	}
	body := speechRequestBody{
		Text:    req.Input,
		ModelID: modelRealID,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	url := defaultBaseURL + "/v1/text-to-speech/" + voiceID
	if fmt := outputFormatQuery(req.ResponseFormat); fmt != "" {
		url += "?output_format=" + fmt
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("xi-api-key", apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", contentTypeFor(req.ResponseFormat))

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
		ct = contentTypeFor(req.ResponseFormat)
	}
	return &modal.AudioSpeechResponse{
		Stream:          resp.Body,
		ContentType:     ct,
		UsageCharacters: len(req.Input),
	}, nil
}

// outputFormatQuery maps OpenAI's response_format to ElevenLabs' query
// param. ElevenLabs default is mp3_44100_128 (free tier ceiling) so
// when the caller omits the field we leave the URL clean and let the
// upstream decide.
func outputFormatQuery(f string) string {
	switch strings.ToLower(f) {
	case "mp3":
		return "mp3_44100_128"
	case "pcm":
		return "pcm_24000"
	case "wav":
		// ElevenLabs has no wav per se; the closest container is ulaw
		// for telephony. Most callers want PCM here.
		return "pcm_24000"
	case "":
		return ""
	default:
		// Forward unknown formats verbatim — ElevenLabs accepts
		// vendor-specific values like "mp3_22050_32" for low-bitrate
		// streaming use cases.
		return f
	}
}

func contentTypeFor(f string) string {
	switch strings.ToLower(f) {
	case "wav", "pcm":
		return "audio/wav"
	case "mp3", "":
		return "audio/mpeg"
	default:
		return "audio/mpeg"
	}
}

// UpstreamError mirrors the OpenAI provider's error shape so the
// handler's error-formatting helper can detect it without per-provider
// branches.
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	return "elevenlabs upstream " + http.StatusText(e.Status) + ": " + e.Body
}

func (e *UpstreamError) UpstreamStatus() int  { return e.Status }
func (e *UpstreamError) UpstreamBody() string { return e.Body }

func upstreamErr(resp *http.Response) error {
	const max = 8 * 1024
	buf := make([]byte, max)
	n, _ := resp.Body.Read(buf)
	return &UpstreamError{
		Status: resp.StatusCode,
		Body:   string(buf[:n]),
	}
}
