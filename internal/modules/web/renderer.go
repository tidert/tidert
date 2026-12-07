package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// rendererBreaker is a small circuit breaker around the remote renderer, so a
// provider outage (Cloudflare down, token revoked, rate-limited, hanging) does
// not slow EVERY fetch. After too many consecutive failures the circuit "opens":
// fetches skip the renderer and go straight to the direct GET for a cooldown,
// then it probes the renderer once more (half-open) and closes again on success.
// Zero config, safe under concurrency, and it self-heals — the durability the
// user asked for ("if Cloudflare fails, no problem tomorrow").
type rendererBreaker struct {
	failures atomic.Int32
	openTill atomic.Int64 // unix-nano; while now < openTill the circuit is open
}

const (
	breakerThreshold = 3               // consecutive failures before opening
	breakerCooldown  = 2 * time.Minute // how long to bypass the renderer once open
)

// allow reports whether a fetch should try the renderer now.
func (b *rendererBreaker) allow() bool {
	till := b.openTill.Load()
	return till == 0 || time.Now().UnixNano() >= till
}

func (b *rendererBreaker) onSuccess() {
	b.failures.Store(0)
	b.openTill.Store(0)
}

// onFailure records a renderer failure and opens the circuit at the threshold.
// Returns true when THIS failure just opened it (for a one-time log).
func (b *rendererBreaker) onFailure() (justOpened bool) {
	n := b.failures.Add(1)
	if n >= breakerThreshold && b.openTill.Load() < time.Now().UnixNano() {
		b.openTill.Store(time.Now().Add(breakerCooldown).UnixNano())
		return true
	}
	return false
}

// pageRenderer loads a URL and returns fully-rendered HTML (JavaScript executed),
// abstracting HOW it is rendered. The web module depends ONLY on this interface;
// the concrete backend (Cloudflare Browser Rendering today, a self-hosted
// headless service tomorrow) is selected by config. Swapping providers is a
// config change — never a code change in the fetch path. This is what keeps the
// module from being locked to any one vendor.
type pageRenderer interface {
	// render fetches url and returns its rendered HTML in fetchedDoc.body.
	render(ctx context.Context, url string) (fetchedDoc, error)
	// name identifies the backend for logs and error messages.
	name() string
}

// credFromConfig reads a credential the DURABLE way: prefer a literal value in
// config (handy for tests / dev), else read the OS environment variable NAMED by
// the `<key>_env` config entry. The secret itself never lives in the app schema
// or the repo — only the NAME of the env var does. In production that var comes
// from the systemd EnvironmentFile, which the daemon loads on every start and
// the worker inherits via os.Environ(); nothing here depends on app-definition
// templating, so it cannot silently break tomorrow.
func credFromConfig(keys map[string]string, literalKey, envKey string) string {
	if v := strings.TrimSpace(keys[literalKey]); v != "" {
		return v
	}
	if name := strings.TrimSpace(keys[envKey]); name != "" {
		return strings.TrimSpace(os.Getenv(name))
	}
	return ""
}

// buildRenderer constructs the configured page renderer, or nil when the module
// is on the default direct-GET backend (in which case fetch uses download()).
//
// Config lives under the module's `api_keys` map. Credentials are given as the
// NAME of an environment variable (durable, no secret in the repo), or as a
// literal (dev/tests). The only provider-specific knowledge is here, keyed on
// `render_provider`; adding a provider = one case + one pageRenderer impl.
//
//	fetch_backend: browser
//	api_keys:
//	  render_provider:    cloudflare                 # default when omitted
//	  render_account_env: CLOUDFLARE_ACCOUNT_ID      # env var NAME (durable)
//	  render_token_env:   CLOUDFLARE_DEPLOY_API_TOKEN # env var NAME (durable)
//	  # or literals for dev: render_account_id / render_token
//	  # or override endpoint directly: render_endpoint
func buildRenderer(c Config, timeout time.Duration) pageRenderer {
	if !strings.EqualFold(strings.TrimSpace(c.FetchBackend), "browser") {
		return nil // direct backend: download() handles fetch
	}
	keys := c.APIKeys
	provider := strings.ToLower(strings.TrimSpace(keys["render_provider"]))
	// A renderer that reaches out to a public provider API can be slow (it drives
	// a real browser). Give it generous headroom over the plain-fetch timeout.
	rt := timeout
	if rt < 30*time.Second {
		rt = 30 * time.Second
	}
	switch provider {
	case "cloudflare", "":
		endpoint := strings.TrimSpace(keys["render_endpoint"])
		token := credFromConfig(keys, "render_token", "render_token_env")
		if endpoint == "" {
			acct := credFromConfig(keys, "render_account_id", "render_account_env")
			if acct == "" {
				slog.Warn("web: fetch_backend=browser but no Cloudflare account resolved (render_account_env/render_account_id) — staying on the direct fetch backend")
				return nil
			}
			endpoint = "https://api.cloudflare.com/client/v4/accounts/" + acct + "/browser-rendering"
		}
		if token == "" {
			slog.Warn("web: fetch_backend=browser but no render token resolved (render_token_env/render_token) — staying on the direct fetch backend")
			return nil
		}
		slog.Info("web: browser fetch backend ACTIVE", slog.String("provider", "cloudflare-browser-rendering"))
		return &cloudflareRenderer{
			endpoint: strings.TrimRight(endpoint, "/"),
			token:    token,
			ua:       c.UserAgent,
			client:   &http.Client{Timeout: rt},
			timeout:  rt,
		}
	}
	slog.Warn("web: unknown render_provider — staying on the direct fetch backend", slog.String("provider", provider))
	return nil
}

// cloudflareRenderer renders pages via Cloudflare Browser Rendering's REST
// `/content` endpoint, which returns the fully-rendered HTML of a URL. Doc:
// https://developers.cloudflare.com/browser-rendering/rest-api/content-endpoint/
type cloudflareRenderer struct {
	endpoint string // .../accounts/<id>/browser-rendering
	token    string
	ua       string
	client   *http.Client
	timeout  time.Duration
}

func (r *cloudflareRenderer) name() string { return "cloudflare-browser-rendering" }

func (r *cloudflareRenderer) render(ctx context.Context, target string) (fetchedDoc, error) {
	payload := map[string]any{
		"url": target,
		// Wait for the network to settle so JS-rendered content is present, but
		// bound it so a hung page can't stall the tool for the whole timeout.
		"gotoOptions": map[string]any{
			"waitUntil": "networkidle0",
			"timeout":   int(r.timeout / time.Millisecond),
		},
	}
	if r.ua != "" {
		payload["userAgent"] = r.ua
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fetchedDoc{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint+"/content", bytes.NewReader(raw))
	if err != nil {
		return fetchedDoc{}, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		return fetchedDoc{}, fmt.Errorf("%s: %w", r.name(), err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes))
	if err != nil {
		return fetchedDoc{}, fmt.Errorf("%s: read body: %w", r.name(), err)
	}

	// The API always answers with {success, result, errors[]} — even on HTTP 200
	// with success=false — so parse the envelope rather than trusting the status.
	var out struct {
		Success bool   `json:"success"`
		Result  string `json:"result"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		// A non-JSON body (e.g. a plain 403/500 from an edge) — surface a short,
		// useful slice rather than the whole page.
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return fetchedDoc{}, fmt.Errorf("%s: HTTP %d, non-JSON response: %s", r.name(), resp.StatusCode, snippet)
	}
	if !out.Success || strings.TrimSpace(out.Result) == "" {
		msg := "unknown error"
		if len(out.Errors) > 0 {
			msg = out.Errors[0].Message
		}
		return fetchedDoc{}, fmt.Errorf("%s: HTTP %d: %s", r.name(), resp.StatusCode, msg)
	}

	return fetchedDoc{
		body:        out.Result,
		finalURL:    target,
		contentType: "text/html",
	}, nil
}
