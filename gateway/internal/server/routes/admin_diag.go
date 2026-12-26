package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/tidert/tidert/gateway/internal/globalcost"
	"github.com/tidert/tidert/gateway/internal/usage"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/tidert/tidert/gateway/internal/account"
	"github.com/tidert/tidert/gateway/internal/credentials"
	"github.com/tidert/tidert/gateway/internal/models"
	"github.com/tidert/tidert/gateway/internal/safeurl"
)

type DiagHandler struct {
	*AdminHandler
	Credentials *credentials.Repo
	Models      *models.Repo
	Client      *account.Client
	HTTPClient  *http.Client
	Recorder    *usage.Recorder
	GlobalCost  *globalcost.Tracker
}

// TestCredential does a real live probe of ONE specific credential - a
// GET /models (or provider-equivalent) call using its own decrypted
// secret, not just "does a key string exist locally". A previous version
// only checked resolved.APIKey != "" and always answered ok:true for any
// credential with a non-empty key, regardless of whether the upstream
// provider actually accepted it - the dashboard's "Test connection"
// button could never surface an invalid/revoked/wrong-plan key.
func (h *DiagHandler) TestCredential(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	credID := pathParam(r, "cred_id")
	id, err := uuid.Parse(credID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_id", "credential id must be UUID"))
		return
	}
	var providerSlug string
	var encryptedValue []byte
	if err := h.DB.QueryRow(r.Context(),
		`SELECT provider_slug, encrypted_value FROM gateway_credentials WHERE id=$1 AND status='active'`, id,
	).Scan(&providerSlug, &encryptedValue); err != nil {
		writeJSON(w, http.StatusNotFound, errPayload("not_found", "credential not found"))
		return
	}
	var baseURLRaw, compatRaw, authTypeRaw *string
	var metadata json.RawMessage
	if err := h.DB.QueryRow(r.Context(),
		`SELECT base_url, compat, auth_type, COALESCE(metadata, '{}'::jsonb) FROM gateway_providers WHERE slug=$1 AND archived_at IS NULL`,
		providerSlug,
	).Scan(&baseURLRaw, &compatRaw, &authTypeRaw, &metadata); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": "provider_not_found: " + providerSlug,
		})
		return
	}

	cipherInst := h.cipherForUpstream()
	if cipherInst == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": "credential cipher not initialised",
		})
		return
	}
	plaintext, derr := cipherInst.Decrypt(encryptedValue)
	if derr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": "credential could not be decrypted",
		})
		return
	}
	var secret map[string]string
	_ = json.Unmarshal([]byte(plaintext), &secret)
	apiKey := secret["api_key"]
	if apiKey == "" {
		apiKey = secret["value"]
	}
	if apiKey == "" {
		apiKey = secret["access_token"]
	}
	if apiKey == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": "credential has no api_key/value/access_token field",
		})
		return
	}

	url, headers, buildErr := buildUpstreamProbeRequest(
		providerSlug, ptrStrOr(baseURLRaw, ""), ptrStrOr(compatRaw, ""), ptrStrOr(authTypeRaw, "api_key"), apiKey, metadata,
	)
	if buildErr != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": buildErr,
		})
		return
	}

	if err := safeurl.ValidateEndpoint(url, false); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": "blocked_endpoint: " + scrubSecret(err.Error(), apiKey),
		})
		return
	}
	req, rerr := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if rerr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": 0, "error": "request_build: " + scrubSecret(rerr.Error(), apiKey),
		})
		return
	}
	for k, vs := range headers {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	client := h.HTTPClient
	if client == nil {
		client = safeurl.NewClient(15*time.Second, false)
	}
	started := time.Now()
	resp, herr := client.Do(req)
	elapsed := time.Since(started)
	latency, latencyNS := elapsed.Milliseconds(), elapsed.Nanoseconds()
	if herr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": latency, "latency_ns": latencyNS, "error": "upstream_unreachable: " + scrubSecret(herr.Error(), apiKey),
		})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": latency, "latency_ns": latencyNS, "error": fmt.Sprintf("upstream rejected the credential (HTTP %d)", resp.StatusCode),
		})
		return
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		preview := scrubSecret(string(bodyBytes), apiKey)
		if len(preview) > 200 {
			preview = preview[:200]
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "credential_id": id.String(), "provider": providerSlug,
			"latency_ms": latency, "latency_ns": latencyNS, "error": fmt.Sprintf("upstream HTTP %d: %s", resp.StatusCode, preview),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "credential_id": id.String(), "provider": providerSlug,
		"latency_ms": latency, "latency_ns": latencyNS,
	})
}

func (h *DiagHandler) TestRoute(w http.ResponseWriter, r *http.Request) {
	h.testRoute(w, r, 30)
}

func (h *DiagHandler) ProbeRoute(w http.ResponseWriter, r *http.Request) {
	h.testRoute(w, r, 5)
}

func (h *DiagHandler) testRoute(w http.ResponseWriter, r *http.Request, maxTok int) {
	if !h.requireAdmin(w, r) {
		return
	}
	id, err := uuid.Parse(pathParam(r, "route_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_id", "route_id must be UUID"))
		return
	}
	t, status, msg := h.diagTarget(r.Context(), "", id.String())
	if status != http.StatusOK {
		writeJSON(w, status, errPayload(map[bool]string{true: "not_found", false: "not_configured"}[status == http.StatusNotFound], msg))
		return
	}
	out := h.diagCall(r, t, msg, nil, "Reply with the single word OK.", maxTok, nil)
	out["route_id"] = id.String()
	writeJSON(w, http.StatusOK, out)
}

type diagTarget struct {
	alias    string
	routeID  string
	model    *models.Model
	resolved credentials.Resolved
	provider string
	real     string
}

func (h *DiagHandler) diagTarget(ctx context.Context, alias, routeID string) (diagTarget, int, string) {
	t := diagTarget{alias: alias, routeID: routeID}
	if h.Models == nil || h.Credentials == nil || h.Client == nil {
		return t, http.StatusServiceUnavailable, "the gateway has no model catalogue, key store or upstream client"
	}
	if routeID != "" {
		id, err := uuid.Parse(routeID)
		if err != nil {
			return t, http.StatusBadRequest, "route_id must be UUID"
		}
		a, res, err := h.Credentials.ResolveRoute(ctx, id)
		if a == "" {
			return t, http.StatusNotFound, "route not found"
		}
		t.alias = a
		if err != nil {
			return t, http.StatusOK, err.Error()
		}
		t.resolved = res
	}
	if m, err := h.Models.Get(ctx, t.alias); err == nil {
		mm := m
		t.model = &mm
	} else if routeID == "" {
		return t, http.StatusNotFound, fmt.Sprintf("no model named %q in the catalogue", t.alias)
	}
	if routeID == "" {
		res, err := h.Credentials.ResolveForProvider(ctx, t.alias, t.model.ProviderSlug)
		if err != nil {
			return t, http.StatusOK, "no active key can serve " + t.alias + ": " + err.Error()
		}
		t.resolved = res
	}
	t.provider = t.resolved.ProviderSlug
	if t.provider == "" && t.model != nil {
		t.provider = t.model.ProviderSlug
	}
	t.real = t.resolved.RealModelID
	if t.real == "" && t.model != nil {
		t.real = t.model.RealModelID
	}
	return t, http.StatusOK, ""
}

func (h *DiagHandler) diagCall(r *http.Request, t diagTarget, failure string, system *string, prompt string, maxTok int, temperature *float64) map[string]any {
	out := map[string]any{
		"ok": false, "model_alias": t.alias, "alias": t.alias,
		"provider": t.provider, "provider_slug": t.provider,
		"real_model": t.real, "real_model_id": t.real,
		"credential_id": nullableStr(t.resolved.CredentialID), "credential_label": nullableStr(t.resolved.Label),
		"route_id": nullableStr(t.routeID), "latency_ms": int64(0),
	}
	if failure != "" {
		out["error"] = failure
		return out
	}
	credCtx := credentials.WithResolved(r.Context(), t.resolved)
	bfCtx := schemas.NewBifrostContext(credCtx, time.Now().Add(60*time.Second))
	defer bfCtx.Cancel()
	applyOAuthHeaders(bfCtx, credCtx)
	if needsRawResponse(t.provider) {
		bfCtx.SetValue(schemas.BifrostContextKeyAllowPerRequestRawOverride, true)
		bfCtx.SetValue(schemas.BifrostContextKeySendBackRawResponse, true)
	}
	var input []schemas.ChatMessage
	if system != nil && strings.TrimSpace(*system) != "" {
		sys := *system
		input = append(input, schemas.ChatMessage{Role: "system", Content: &schemas.ChatMessageContent{ContentStr: &sys}})
	}
	input = append(input, schemas.ChatMessage{Role: "user", Content: &schemas.ChatMessageContent{ContentStr: &prompt}})
	req := &schemas.BifrostChatRequest{
		Provider: schemas.ModelProvider(t.provider),
		Model:    t.real,
		Input:    input,
		Params:   &schemas.ChatParameters{MaxCompletionTokens: &maxTok, Temperature: temperature},
	}
	started := time.Now()
	resp, bfErr := h.Client.ChatCompletionRequest(bfCtx, req)
	elapsed := time.Since(started)
	out["latency_ms"], out["latency_ns"] = elapsed.Milliseconds(), elapsed.Nanoseconds()
	h.recordDiag(r, req, started, t.model, resp, bfErr)
	if bfErr != nil {
		out["error"] = errMessageBf(bfErr)
		if bfErr.Error != nil && bfErr.Error.Type != nil && *bfErr.Error.Type == schemas.ProviderConnectionFailed {
			out["error_class"] = "connection"
			if bfErr.Error.Error != nil {
				out["error"] = errMessageBf(bfErr) + ": " + bfErr.Error.Error.Error()
			}
		} else if bfErr.StatusCode != nil {
			out["http_status"] = *bfErr.StatusCode
			out["upstream_status"] = *bfErr.StatusCode
		}
		return out
	}
	out["ok"] = true
	text := ""
	if resp != nil && len(resp.Choices) > 0 && resp.Choices[0].Message != nil && resp.Choices[0].Message.Content != nil && resp.Choices[0].Message.Content.ContentStr != nil {
		text = *resp.Choices[0].Message.Content.ContentStr
	}
	out["response_preview"] = text
	if resp != nil && resp.Usage != nil {
		in, o := resp.Usage.PromptTokens, resp.Usage.CompletionTokens
		out["input_tokens"], out["output_tokens"], out["total_tokens"] = in, o, in+o
		out["prompt_tokens"], out["completion_tokens"] = in, o
		if t.model != nil {
			out["cost_usd"] = round6(t.model.ListPrice(models.Usage{PromptTokens: in, CompletionTokens: o}))
		}
	}
	if resp != nil {
		out["raw_response"] = bifrostToLiteLLM(resp)
	}
	return out
}

func (h *DiagHandler) recordDiag(r *http.Request, req *schemas.BifrostChatRequest, started time.Time, m *models.Model, resp *schemas.BifrostChatResponse, bfErr *schemas.BifrostError) {
	if h.Recorder == nil {
		return
	}
	uid := userIDFromCtx(r)
	if uid == "" {
		return
	}
	errClass := ""
	if bfErr != nil {
		errClass = "upstream_error"
		if bfErr.IsBifrostError {
			errClass = "gateway_error"
		}
	}
	event := buildEvent(uid, req, started, errClass)
	event.Kind = "diagnostic"
	attachAPIKeyID(&event, r)
	reported := 0.0
	if resp != nil && resp.Usage != nil {
		event.PromptTokens = resp.Usage.PromptTokens
		event.CompletionTokens = resp.Usage.CompletionTokens
		if d := resp.Usage.PromptTokensDetails; d != nil {
			event.CacheReadTokens = d.CachedReadTokens
			event.CacheWriteTokens = d.CachedWriteTokens
		}
		event.EffectiveTokensTotal = event.PromptTokens + event.CompletionTokens
		reported = reportedCost(resp.Usage, resp.ExtraFields)
	}
	attachCost(&event, m, reported)
	enrichEventError(&event, bfErr)
	h.Recorder.Record(event)
	if h.GlobalCost != nil && event.UpstreamCostUSD > 0 {
		h.GlobalCost.Record(event.UpstreamCostUSD)
	}
}

type quickChatRequest struct {
	Model       string           `json:"model"`
	Message     string           `json:"message"`
	System      *string          `json:"system"`
	Messages    []map[string]any `json:"messages"`
	MaxTokens   int              `json:"max_tokens"`
	Temperature *float64         `json:"temperature"`
	Tools       []map[string]any `json:"tools"`
	RouteID     string           `json:"route_id"`
}

func (h *DiagHandler) QuickChat(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var body quickChatRequest
	if err := decodeJSON(r, &body); err != nil {
		badJSON(w, err)
		return
	}
	if body.Model == "" && body.RouteID == "" {
		writeJSON(w, http.StatusBadRequest, errPayload("missing_field", "model or route_id"))
		return
	}
	if len(body.Tools) > 0 {
		writeJSON(w, http.StatusBadRequest, errPayload("unsupported", "a test call sends no tools"))
		return
	}
	if body.MaxTokens <= 0 || body.MaxTokens > 4000 {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_field", "max_tokens must be between 1 and 4000"))
		return
	}
	if body.Temperature != nil && (*body.Temperature < 0 || *body.Temperature > 2) {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_field", "temperature must be between 0 and 2"))
		return
	}
	prompt, system := body.Message, body.System
	for _, m := range body.Messages {
		c, _ := m["content"].(string)
		switch m["role"] {
		case "system":
			if system == nil {
				system = &c
			}
		case "user":
			prompt = c
		}
	}
	if strings.TrimSpace(prompt) == "" {
		writeJSON(w, http.StatusBadRequest, errPayload("missing_field", "message"))
		return
	}
	t, status, msg := h.diagTarget(r.Context(), body.Model, body.RouteID)
	if status != http.StatusOK {
		code := map[int]string{http.StatusBadRequest: "invalid_id", http.StatusServiceUnavailable: "not_configured"}[status]
		if code == "" {
			code = "not_found"
		}
		writeJSON(w, status, errPayload(code, msg))
		return
	}
	out := h.diagCall(r, t, msg, system, prompt, body.MaxTokens, body.Temperature)
	out["served_by"] = t.provider
	out["attempts"] = 1
	out["failover_trail"] = []string{}
	writeJSON(w, http.StatusOK, out)
}

func errMessageBf(bfErr *schemas.BifrostError) string {
	if bfErr == nil {
		return "unknown error"
	}
	if bfErr.Error != nil && bfErr.Error.Message != "" {
		return bfErr.Error.Message
	}
	return "upstream call failed"
}

func (h *DiagHandler) RefreshCache(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	t0 := time.Now()
	failed := map[string]string{}
	if err := account.Reload(r.Context()); err != nil {
		failed["providers"] = err.Error()
	}
	if h.Credentials != nil {
		h.Credentials.InvalidateAll()
	}
	if h.Models != nil {
		h.Models.InvalidateAll()
		h.Models.ReloadSettings(r.Context())
	}
	if h.Plans != nil {
		if err := h.Plans.ReloadPlans(r.Context()); err != nil {
			failed["plans"] = err.Error()
		}
	}
	cache := map[string]int{}
	plans := 0
	if h.DB != nil {
		for _, q := range []struct{ key, sql string }{
			{"providers", `SELECT COUNT(*) FROM gateway_providers WHERE archived_at IS NULL`},
			{"credentials", `SELECT COUNT(*) FROM gateway_credentials WHERE status = 'active'`},
			{"models", `SELECT COUNT(*) FROM gateway_models WHERE archived_at IS NULL`},
			{"routes", `SELECT COUNT(*) FROM gateway_routes`},
			{"plans", `SELECT COUNT(*) FROM gateway_plans WHERE archived_at IS NULL`},
		} {
			var n int
			if err := h.DB.QueryRow(r.Context(), q.sql).Scan(&n); err != nil {
				failed[q.key] = err.Error()
				continue
			}
			cache[q.key] = n
		}
		plans = cache["plans"]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         len(failed) == 0,
		"latency_ms": time.Since(t0).Milliseconds(), "latency_ns": time.Since(t0).Nanoseconds(),
		"plans_reloaded": plans,
		"cache":          cache,
		"failed":         failed,
		"instance":       instanceID(),
	})
}

func (h *DiagHandler) PreviewProviderModel(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	slug := pathParam(r, "slug")
	var body struct {
		RealModelID string `json:"real_model_id"`
		IsCustom    bool   `json:"is_custom"`
		Message     string `json:"message"`
	}
	if err := decodeJSON(r, &body); err != nil {
		badJSON(w, err)
		return
	}
	body.RealModelID = strings.TrimSpace(body.RealModelID)
	if body.RealModelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "missing_field: real_model_id"})
		return
	}
	if body.Message == "" {
		body.Message = "Reply exactly OK"
	}

	// Provider lookup
	var providerCompat string
	var baseURLRaw *string
	if err := h.DB.QueryRow(r.Context(),
		`SELECT compat, base_url FROM gateway_providers WHERE slug=$1 AND archived_at IS NULL`, slug,
	).Scan(&providerCompat, &baseURLRaw); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "provider_not_found: " + slug})
		return
	}

	respondErr := func(class, msg string) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            false,
			"error_class":   class,
			"error":         msg,
			"latency_ms":    0,
			"real_model_id": body.RealModelID,
		})
	}

	if body.IsCustom {
		respondErr("preview_not_supported_for_custom",
			"is_custom models route via CustomRouter which has its own registry. Preview is only supported for standard dispatch.")
		return
	}

	// Resolve default credential for the provider
	ctx := r.Context()
	var credLabel string
	if h.Credentials != nil {
		// Build a synthetic alias to satisfy ResolveForProvider's expectation.
		probe := slug + "/" + body.RealModelID
		cred, err := h.Credentials.ResolveForProvider(ctx, probe, slug)
		if err != nil {
			respondErr("no_active_credential",
				fmt.Sprintf("No active credential for provider '%s'. Add one in Credentials first.", slug))
			return
		}
		credLabel = cred.Label
		ctx = credentials.WithResolved(ctx, cred)
	}

	if h.Client == nil {
		respondErr("not_configured", "bifrost client unavailable")
		return
	}

	started := time.Now()
	bfCtx := schemas.NewBifrostContext(ctx, time.Now().Add(30*time.Second))
	defer bfCtx.Cancel()
	applyOAuthHeaders(bfCtx, ctx)
	// Ask Bifrost to hand back the exact bytes it sent/received so a failed
	// preview can show what actually happened upstream, not just a
	// classified/paraphrased message - this is what a poorly-behaved
	// provider's error text (e.g. a wrong status/message pairing) needs to
	// be diagnosable without SSH-ing into the box to add temporary logging.
	bfCtx.SetValue(schemas.BifrostContextKeyAllowPerRequestRawOverride, true)
	bfCtx.SetValue(schemas.BifrostContextKeySendBackRawResponse, true)

	maxTok := 30
	temp := float64(0)
	resp, bfErr := h.Client.ChatCompletionRequest(bfCtx, &schemas.BifrostChatRequest{
		Provider: schemas.ModelProvider(slug),
		Model:    body.RealModelID,
		Input: []schemas.ChatMessage{{
			Role:    "user",
			Content: &schemas.ChatMessageContent{ContentStr: &body.Message},
		}},
		Params: &schemas.ChatParameters{MaxCompletionTokens: &maxTok, Temperature: &temp},
	})
	elapsed := time.Since(started)
	latency, latencyNS := elapsed.Milliseconds(), elapsed.Nanoseconds()

	if bfErr != nil {
		upstreamStatus := 0
		if bfErr.StatusCode != nil {
			upstreamStatus = *bfErr.StatusCode
		}
		errClass := "upstream_error"
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               false,
			"provider":         slug,
			"real_model_id":    body.RealModelID,
			"credential_label": credLabel,
			"latency_ms":       latency, "latency_ns": latencyNS,
			"error":           errMessageBf(bfErr),
			"error_class":     errClass,
			"error_hint":      errMessageBf(bfErr),
			"upstream_status": upstreamStatus,
			"raw_response":    bfErr.ExtraFields.RawResponse,
		})
		return
	}

	preview := ""
	if resp != nil && len(resp.Choices) > 0 && resp.Choices[0].Message != nil &&
		resp.Choices[0].Message.Content != nil &&
		resp.Choices[0].Message.Content.ContentStr != nil {
		preview = *resp.Choices[0].Message.Content.ContentStr
	}

	// compat is unused for now in the success branch but kept for future error
	// classification based on dialect.
	_ = providerCompat
	_ = baseURLRaw

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"provider":         slug,
		"real_model_id":    body.RealModelID,
		"credential_label": credLabel,
		"latency_ms":       latency, "latency_ns": latencyNS,
		"response_preview": preview,
	})
}

func (h *DiagHandler) System(w http.ResponseWriter, r *http.Request) {
	h.DiagSystem(w, r)
}

var _ = bytes.NewBuffer
var _ = json.Marshal
var _ = fmt.Sprintf
