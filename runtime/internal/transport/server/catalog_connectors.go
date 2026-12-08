package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/connector"

	"github.com/fluxrt/fluxrt/runtime/internal/application/credentials"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	catalogmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/catalog"
)

// listGatewayModels reads the models the gateway serves for the calling user
// (the JWT rides in ctx). Mirrors gatewayModelKinds' endpoint + shape, but
// returns the id/kind/context an agent needs to fill brain.model. No JWT ->
// the gateway returns 401 and this returns a clear error, never invented ids.
func (d *Daemon) listGatewayModels(ctx context.Context) ([]catalogmod.GatewayModel, error) {
	base := ""
	if d.cfg != nil {
		base = strings.TrimRight(d.cfg.Workers.LLM.GatewayURL, "/")
	}
	if base == "" {
		return nil, fmt.Errorf("no gateway configured")
	}
	base = strings.TrimSuffix(base, "/v1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models?view=internal", nil)
	if err != nil {
		return nil, err
	}
	if jwt := llm.UserJWTFromContext(ctx); jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gateway HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []struct {
			ID               string   `json:"id"`
			Kind             string   `json:"kind"`
			MaxContextTokens int      `json:"max_context_tokens"`
			Categories       []string `json:"categories"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	out := make([]catalogmod.GatewayModel, 0, len(body.Data))
	for _, m := range body.Data {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		out = append(out, catalogmod.GatewayModel{ID: m.ID, Kind: m.Kind, ContextToken: m.MaxContextTokens, Categories: m.Categories})
	}
	return out, nil
}

// userPlanID reads the id of the plan governing the calling user from the
// gateway (/v1/quota/me), so list_models can tell the agent which plan it's
// building for. Best-effort: any failure returns "" and the agent simply
// doesn't mention a plan — it never blocks or filters on this.
func (d *Daemon) userPlanID(ctx context.Context) string {
	base := ""
	if d.cfg != nil {
		base = strings.TrimRight(d.cfg.Workers.LLM.GatewayURL, "/")
	}
	if base == "" {
		return ""
	}
	base = strings.TrimSuffix(base, "/v1")
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, base+"/v1/quota/me", nil)
	if err != nil {
		return ""
	}
	if jwt := llm.UserJWTFromContext(ctx); jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 7 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var body struct {
		PlanID string `json:"plan_id"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return ""
	}
	return strings.TrimSpace(body.PlanID)
}

// testModelForAgent backs catalog.test_model: does this model actually answer,
// before the agent commits it to brain.model? A custom base_url (BYOK / a
// personal provider) is pinged directly with the shared credential verifier; a
// gateway model is checked with a real minimal chat completion through the
// gateway using the caller's JWT, so a model the user's PLAN can't reach comes
// back as a plain "not available on your plan" instead of a wired-but-dead agent.
func (d *Daemon) testModelForAgent(ctx context.Context, req catalogmod.ModelTest) catalogmod.ModelTestResult {
	// Custom provider / BYOK: reuse the credential verifier (pings /models).
	if strings.TrimSpace(req.BaseURL) != "" {
		r := credentials.RunTest(ctx, "", map[string]string{"base_url": req.BaseURL, "api_key": req.APIKey})
		return catalogmod.ModelTestResult{OK: r.OK, Detail: r.Detail, LatencyMS: r.LatencyMS}
	}
	// Gateway-managed model: a real, tiny completion proves it answers for THIS
	// user (plan-gated). No gateway configured → say so plainly.
	base := ""
	if d.cfg != nil {
		base = strings.TrimRight(d.cfg.Workers.LLM.GatewayURL, "/")
	}
	if base == "" {
		return catalogmod.ModelTestResult{OK: false, Detail: "No model gateway is configured on this daemon."}
	}
	base = strings.TrimSuffix(base, "/v1")
	payload := map[string]any{
		"model":      req.Model,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
	}
	buf, _ := json.Marshal(payload)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	hreq, err := http.NewRequestWithContext(cctx, http.MethodPost, base+"/v1/chat/completions", strings.NewReader(string(buf)))
	if err != nil {
		return catalogmod.ModelTestResult{OK: false, Detail: "Could not build the test request: " + err.Error()}
	}
	if jwt := llm.UserJWTFromContext(ctx); jwt != "" {
		hreq.Header.Set("Authorization", "Bearer "+jwt)
	}
	hreq.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := (&http.Client{Timeout: 16 * time.Second}).Do(hreq)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return catalogmod.ModelTestResult{OK: false, Detail: "Could not reach the gateway: " + err.Error(), LatencyMS: latency}
	}
	defer resp.Body.Close()
	body2, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	switch {
	case resp.StatusCode == http.StatusOK:
		return catalogmod.ModelTestResult{OK: true, Detail: fmt.Sprintf("%q responded (HTTP 200).", req.Model), LatencyMS: latency}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusPaymentRequired:
		return catalogmod.ModelTestResult{OK: false, Detail: fmt.Sprintf("%q is not available on your plan (HTTP %d). Pick another from list_models, or use your own model (BYOK).", req.Model, resp.StatusCode), LatencyMS: latency}
	case resp.StatusCode == http.StatusNotFound:
		return catalogmod.ModelTestResult{OK: false, Detail: fmt.Sprintf("%q is not a known gateway model (HTTP 404). Check the id with list_models.", req.Model), LatencyMS: latency}
	default:
		detail := strings.TrimSpace(string(body2))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		return catalogmod.ModelTestResult{OK: false, Detail: fmt.Sprintf("%q did not respond cleanly (HTTP %d): %s", req.Model, resp.StatusCode, detail), LatencyMS: latency}
	}
}

// connectorCatalog fetches and caches the Connector Hub's connector list, then
// answers the agent's search_connectors calls by filtering it locally. The cache
// keeps a slow/unreachable hub from stalling a tool call and avoids hammering it.
type connectorCatalog struct {
	mu       sync.Mutex
	cached   []catalogmod.Connector
	fetched  time.Time
	cacheTTL time.Duration
}

func newConnectorCatalog() *connectorCatalog {
	return &connectorCatalog{
		cacheTTL: 10 * time.Minute,
	}
}

func (cc *connectorCatalog) all(ctx context.Context) ([]catalogmod.Connector, error) {
	cc.mu.Lock()
	if cc.cached != nil && time.Since(cc.fetched) < cc.cacheTTL {
		out := cc.cached
		cc.mu.Unlock()
		return out, nil
	}
	cc.mu.Unlock()

	// The Connector Hub is the single source of connectors. With no user/app
	// context it returns the full catalogue.
	client, ok := connector.NewClient()
	if !ok {
		return nil, fmt.Errorf("connector hub not configured")
	}
	items, err := client.Connectors(ctx, "", "")
	if err != nil {
		return nil, err
	}
	out := make([]catalogmod.Connector, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" {
			continue
		}
		cat := ""
		if len(it.Categories) > 0 {
			cat = it.Categories[0]
		}
		out = append(out, catalogmod.Connector{
			ID:          it.ID,
			DisplayName: it.DisplayName,
			Description: it.Description,
			Category:    cat,
		})
	}
	cc.mu.Lock()
	cc.cached = out
	cc.fetched = time.Now()
	cc.mu.Unlock()
	return out, nil
}

// search filters the cached catalog by a free-text query over id, name,
// description and category. Empty query returns a representative sample (the
// first entries the hub orders by featured priority).
func (cc *connectorCatalog) search(ctx context.Context, query string) ([]catalogmod.Connector, error) {
	all, err := cc.all(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		if len(all) > 30 {
			return all[:30], nil
		}
		return all, nil
	}
	terms := strings.Fields(q)
	type scored struct {
		c     catalogmod.Connector
		score int
	}
	var hits []scored
	for _, c := range all {
		hay := strings.ToLower(c.ID + " " + c.DisplayName + " " + c.Description + " " + c.Category)
		score := 0
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
			// weight an id/name hit above a description-only hit
			if strings.Contains(strings.ToLower(c.ID+" "+c.DisplayName), t) {
				score += 2
			} else {
				score++
			}
		}
		if ok {
			hits = append(hits, scored{c, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]catalogmod.Connector, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.c)
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out, nil
}
