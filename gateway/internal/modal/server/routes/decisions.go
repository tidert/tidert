package routes

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/auth"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/globalcost"
	"github.com/fluxrt/fluxrt/gateway/internal/modal"
	"github.com/fluxrt/fluxrt/gateway/internal/models"
	"github.com/fluxrt/fluxrt/gateway/internal/quota"
	"github.com/fluxrt/fluxrt/gateway/internal/usage"
)

type DecisionsHandler struct {
	Registry        *modal.Registry
	RequestTimeoutS int
	Models          *models.Repo
	Recorder        *usage.Recorder
	Quota           *quota.Engine
	GlobalCost      *globalcost.Tracker
}

type decidePayload struct {
	Model     string          `json:"model"`
	State     json.RawMessage `json:"state"`
	Questions json.RawMessage `json:"questions"`
	Images    json.RawMessage `json:"images,omitempty"`
}

const maxDecisionBody = 13 << 20

func (h *DecisionsHandler) Decide(w http.ResponseWriter, r *http.Request) {
	var req decidePayload
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDecisionBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_body", err.Error()))
		return
	}
	if strings.TrimSpace(req.Model) == "" || len(req.State) == 0 || len(req.Questions) == 0 || string(req.Questions) == "{}" || string(req.Questions) == "null" {
		writeJSON(w, http.StatusBadRequest, errPayload("missing_field", "model, state and questions are required"))
		return
	}
	if len(req.Images) > 0 && string(req.Images) != "null" {
		var images []json.RawMessage
		if err := json.Unmarshal(req.Images, &images); err != nil {
			writeJSON(w, http.StatusBadRequest, errPayload("invalid_images", "images must be an array"))
			return
		}
		if len(images) > modal.MaxDecisionImages {
			writeJSON(w, http.StatusBadRequest, errPayload("too_many_images", "a decision takes at most 4 images"))
			return
		}
		if len(images) == 0 {
			req.Images = nil
		}
	} else {
		req.Images = nil
	}
	timeout := h.RequestTimeoutS
	if timeout <= 0 {
		timeout = 30
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	resolved, err := h.Registry.ResolveDecision(ctx, req.Model)
	if err != nil {
		if modal.IsUnsupported(err) {
			writeJSON(w, http.StatusBadRequest, errPayload("model_unsupported", err.Error()))
			return
		}
		writeJSON(w, http.StatusBadRequest, errPayload("model_resolve_failed", err.Error()))
		return
	}
	started := time.Now()
	out, err := resolved.Provider.Decide(ctx, resolved.RealModelID, resolved.APIKey, modal.DecideRequest{State: req.State, Questions: req.Questions, Images: req.Images, BaseURL: resolved.BaseURL})
	if err != nil {
		writeUpstreamImageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"model":   req.Model,
		"answers": out.Answers,
		"usage":   map[string]int{"input_tokens": out.InputTokens, "output_tokens": out.OutputTokens},
	})
	h.recordUsage(r, req.Model, out, time.Since(started))
}

func (h *DecisionsHandler) recordUsage(r *http.Request, alias string, out *modal.DecideResponse, dur time.Duration) {
	if h.Recorder == nil {
		return
	}
	userID := ""
	if p, _ := auth.FromContext(r.Context()); p != nil {
		userID = p.UserID
	}
	c := chargeMedia(r.Context(), modelsOf(h.Models), alias, func(models.Model) models.Usage {
		return models.Usage{PromptTokens: out.InputTokens, CompletionTokens: out.OutputTokens}
	})
	cost := c.charge.Billed
	e := db.UsageEvent{
		UserID:               userID,
		Kind:                 "decision",
		PromptTokens:         out.InputTokens,
		CompletionTokens:     out.OutputTokens,
		TotalTokens:          out.InputTokens + out.OutputTokens,
		EffectiveTokensTotal: out.InputTokens + out.OutputTokens,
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
		h.Quota.Record(userID, []quota.Increment{{Metric: "requests", Delta: 1}, {Metric: "cost_usd", Delta: cost}})
	}
}
