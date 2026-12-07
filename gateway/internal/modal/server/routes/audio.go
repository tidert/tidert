// Package routes wires HTTP handlers for the modal binary. One file
// per modality keeps the per-request flow easy to follow.
package routes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/auth"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/globalcost"
	"github.com/fluxrt/fluxrt/gateway/internal/modal"
	"github.com/fluxrt/fluxrt/gateway/internal/models"
	"github.com/fluxrt/fluxrt/gateway/internal/quota"
	"github.com/fluxrt/fluxrt/gateway/internal/usage"
)

type AudioHandler struct {
	Registry        *modal.Registry
	RequestTimeoutS int
	Models          *models.Repo
	Recorder        *usage.Recorder
	Quota           *quota.Engine
	GlobalCost      *globalcost.Tracker
}

type speechRequestPayload struct {
	Model          string  `json:"model"`
	Input          string  `json:"input"`
	Voice          string  `json:"voice,omitempty"`
	ResponseFormat string  `json:"response_format,omitempty"`
	Speed          float64 `json:"speed,omitempty"`
}

// Speech handles POST /v1/audio/speech. OpenAI-compat input + output:
// the response body is the raw audio bytes streamed back as fast as
// the upstream produces them — io.Copy keeps the per-request memory
// constant regardless of the audio length.
//
// Every successful call is recorded against gateway_usage_events,
// global cost, and per-user quota counters — same machinery as chat.
func (h *AudioHandler) Speech(w http.ResponseWriter, r *http.Request) {
	startedAt := time.Now()
	var req speechRequestPayload
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_body", err.Error()))
		return
	}
	if strings.TrimSpace(req.Model) == "" || strings.TrimSpace(req.Input) == "" {
		writeJSON(w, http.StatusBadRequest, errPayload("missing_field", "model and input are required"))
		return
	}

	upstreamCtx, cancel := context.WithTimeout(r.Context(), time.Duration(h.RequestTimeoutS)*time.Second)
	defer cancel()

	resolved, err := h.Registry.ResolveAudio(upstreamCtx, req.Model)
	if err != nil {
		if modal.IsUnsupported(err) {
			writeJSON(w, http.StatusBadRequest, errPayload("model_unsupported", err.Error()))
			return
		}
		writeJSON(w, http.StatusBadRequest, errPayload("model_resolve_failed", err.Error()))
		return
	}

	speech, err := resolved.Provider.Speech(upstreamCtx, resolved.RealModelID, resolved.APIKey, modal.AudioSpeechRequest{
		Model:          req.Model,
		Input:          req.Input,
		Voice:          req.Voice,
		ResponseFormat: req.ResponseFormat,
		Speed:          req.Speed,
		BaseURL:        resolved.BaseURL,
	})
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if speech.Stream != nil {
		defer speech.Stream.Close()
	}

	w.Header().Set("Content-Type", speech.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Modal-Provider", "openai")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		select {
		case <-upstreamCtx.Done():
			break
		default:
		}
		if speech.Stream == nil {
			if len(speech.Data) > 0 {
				_, _ = w.Write(speech.Data)
				if flusher != nil {
					flusher.Flush()
				}
			}
			break
		}
		n, readErr := speech.Stream.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			log.Debug().Err(readErr).Msg("audio stream copy stopped")
			return
		}
	}

	// Account the call AFTER the stream finished. We use char count as
	// the "prompt" dimension because TTS providers bill by char (OpenAI
	// $0.015 / 1K chars on tts-1). Mapping char → "prompt token" keeps
	// us aligned with the existing gateway_models.cost_per_1k_input_tokens
	// column without inventing a new pricing dimension.
	h.recordUsage(r.Context(), r, &req, len(req.Input), time.Since(startedAt))
}

func (h *AudioHandler) recordUsage(ctx context.Context, r *http.Request, req *speechRequestPayload, chars int, dur time.Duration) {
	if h.Recorder == nil {
		return
	}
	p, _ := auth.FromContext(r.Context())
	userID := ""
	if p != nil {
		userID = p.UserID
	}

	c := chargeMedia(ctx, modelsOf(h.Models), req.Model, func(models.Model) models.Usage { return models.Usage{PromptTokens: chars} })
	costUSD := c.charge.Billed
	e := db.UsageEvent{
		UserID:               userID,
		Kind:                 "audio.speech",
		PromptTokens:         chars,
		CompletionTokens:     0,
		TotalTokens:          chars,
		EffectiveTokensTotal: chars,
		LatencyMS:            dur.Milliseconds(),
		ServedBy:             "gateway-modal-go",
		Attempts:             1,
	}
	c.bill(&e)
	h.Recorder.Record(e)

	if h.GlobalCost != nil && c.charge.Upstream > 0 {
		h.GlobalCost.Record(c.charge.Upstream)
	}
	if h.Quota != nil && userID != "" {
		h.Quota.Record(userID, []quota.Increment{
			{Metric: "requests", Delta: 1},
			{Metric: "tokens_input", Delta: float64(chars)},
			{Metric: "tokens_total", Delta: float64(chars)},
			{Metric: "cost_usd", Delta: costUSD},
		})
	}
}

func writeUpstreamError(w http.ResponseWriter, err error) {
	if upErr, ok := modal.AsUpstream(err); ok {
		status := upErr.UpstreamStatus()
		// Forward 4xx verbatim (the upstream said "your prompt is bad");
		// mask 5xx behind a generic 502 so the client doesn't have to
		// distinguish "openai down" from "stability down" from
		// "elevenlabs throttled".
		if status >= 400 && status < 500 {
			writeJSON(w, status, errPayload("upstream_error", upErr.UpstreamBody()))
			return
		}
		log.Warn().Int("status", status).Str("body", upErr.UpstreamBody()).Msg("upstream 5xx")
		writeJSON(w, http.StatusBadGateway, errPayload("upstream_unavailable", "provider returned an error"))
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeJSON(w, http.StatusGatewayTimeout, errPayload("upstream_timeout", "provider did not respond in time"))
		return
	}
	writeJSON(w, http.StatusBadGateway, errPayload("upstream_failure", err.Error()))
}

// ── Shared utilities (also used by images.go) ─────────────────────

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func errPayload(code, reason string) map[string]any {
	return map[string]any{
		"detail": map[string]any{"code": code, "reason": reason},
	}
}

// Health is a tiny readiness probe — kept independent of the DB so
// systemd / k8s can distinguish "process up" from "DB up".
type HealthHandler struct{}

func (HealthHandler) Healthz(w http.ResponseWriter, r *http.Request) {
	_ = r
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
