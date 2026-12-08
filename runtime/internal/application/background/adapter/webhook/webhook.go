package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
)

const (
	defaultMaxBytes  = 1 << 20
	defaultSigHeader = "X-Signature-256"

	SchemeGeneric     = "generic"
	SchemeGitHub      = "github"
	SchemeLinear      = "linear"
	SchemeNotion      = "notion"
	SchemeStripe      = "stripe"
	SchemeSlack       = "slack"
	SchemeShopify     = "shopify"
	SchemeWooCommerce = "woocommerce"
	SchemeDocuSign    = "docusign"
	SchemeCalendly    = "calendly"
	SchemeZoom        = "zoom"

	// signatureTimestampTolerance bounds how old a signed request's
	// timestamp may be for schemes that sign one (Stripe, Slack) - both
	// providers document this as a replay-attack mitigation and recommend
	// a similar window.
	signatureTimestampTolerance = 5 * time.Minute
)

var allowedContentTypes = map[string]struct{}{
	"application/json":                  {},
	"application/x-www-form-urlencoded": {},
	"text/plain":                        {},
}

type Provider struct {
	Name            string
	Path            string
	Auth            string
	Secret          string
	SigHeader       string
	SignatureScheme string
	APIKey          string
	APIKeyHeader    string
	MaxBytes        int64
	CallbackURL     string
	AllowPrivate    bool
}

type Adapter struct {
	byPath map[string]Provider
	byName map[string]Provider
	hc     *http.Client

	mu   sync.RWMutex
	sink adapter.Sink

	AllowPrivate bool
}

func New(providers []Provider) *Adapter {
	byPath := make(map[string]Provider, len(providers))
	byName := make(map[string]Provider, len(providers))
	for _, p := range providers {
		n := normalize(p)
		byPath[n.Path] = n
		byName[n.Name] = n
	}
	return &Adapter{byPath: byPath, byName: byName, hc: &http.Client{Timeout: 15 * time.Second}}
}

func normalize(p Provider) Provider {
	if p.MaxBytes <= 0 {
		p.MaxBytes = defaultMaxBytes
	}
	if p.SignatureScheme == "" {
		p.SignatureScheme = SchemeGeneric
	}
	if p.SigHeader == "" {
		p.SigHeader = defaultSigHeaderFor(p.SignatureScheme)
	}
	if p.APIKeyHeader == "" {
		p.APIKeyHeader = "X-API-Key"
	}
	return p
}

func defaultSigHeaderFor(scheme string) string {
	switch scheme {
	case SchemeGitHub:
		return "X-Hub-Signature-256"
	case SchemeStripe:
		return "Stripe-Signature"
	case SchemeSlack:
		return "X-Slack-Signature"
	case SchemeShopify:
		return "X-Shopify-Hmac-SHA256"
	case SchemeLinear:
		return "Linear-Signature"
	case SchemeNotion:
		return "X-Notion-Signature"
	case SchemeWooCommerce:
		return "X-WC-Webhook-Signature"
	case SchemeDocuSign:
		return "X-DocuSign-Signature-1"
	case SchemeCalendly:
		return "Calendly-Webhook-Signature"
	case SchemeZoom:
		return "x-zm-signature"
	default:
		return defaultSigHeader
	}
}

func (a *Adapter) Arm(p Provider) error {
	if strings.TrimSpace(p.Path) == "" {
		return fmt.Errorf("webhook: provider %q has no inbound path", p.Name)
	}
	n := normalize(p)
	a.mu.Lock()
	a.byPath[n.Path] = n
	a.byName[n.Name] = n
	a.mu.Unlock()
	return nil
}

// Disarm unregisters the route by provider name - after this, the inbound
// path 404s exactly like it never existed, matching cron/rss/telegram/
// discord's Disarm. Toggling a webhook trigger off in the dashboard used to
// only flip a DB flag while the public route stayed live and fully
// reachable; this makes disabling one actually take it offline.
func (a *Adapter) Disarm(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.byName[name]
	if !ok {
		return false
	}
	delete(a.byName, name)
	delete(a.byPath, p.Path)
	return true
}

func (a *Adapter) Name() string { return "webhook" }

func (a *Adapter) Start(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.sink = sink
	a.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *Adapter) currentSink() adapter.Sink {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.sink
}

func (a *Adapter) Handler() http.Handler { return http.HandlerFunc(a.serve) }

func (a *Adapter) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	p, ok := a.byPath[r.URL.Path]
	a.mu.RUnlock()
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	sink := a.currentSink()
	if sink == nil {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if ct := contentType(r.Header.Get("Content-Type")); ct != "" {
		if _, allowed := allowedContentTypes[ct]; !allowed {
			http.Error(w, "unsupported content type", http.StatusUnsupportedMediaType)
			return
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, p.MaxBytes+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > p.MaxBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !a.authOK(p, r, body) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	payload := map[string]any{}
	if len(body) > 0 {
		_ = json.Unmarshal(body, &payload)
	}
	ev := adapter.Event{
		Provider: p.Name,
		Adapter:  "webhook",
		DedupKey: deliveryID(r, body),
		Source:   clientIP(r),
		Payload:  payload,
		Metadata: map[string]any{"path": p.Path},
	}
	if cb, _ := payload["callback_url"].(string); cb != "" {
		ev.ReplyRef = map[string]any{"url": cb, "allow_private": p.AllowPrivate}
	} else if p.CallbackURL != "" {
		ev.ReplyRef = map[string]any{"url": p.CallbackURL, "allow_private": p.AllowPrivate}
	}
	if err := sink(r.Context(), ev); err != nil {
		http.Error(w, "intake failed", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"status":"accepted"}`))
}

func (a *Adapter) authOK(p Provider, r *http.Request, body []byte) bool {
	switch p.Auth {
	case "", "none":
		return true
	case "signature":
		if p.Secret == "" {
			return false
		}
		switch p.SignatureScheme {
		case SchemeStripe, SchemeCalendly:
			return verifyStripeSignature(p, r, body)
		case SchemeSlack:
			return verifySlackSignature(p, r, body)
		case SchemeZoom:
			return verifyZoomSignature(p, r, body)
		case SchemeShopify, SchemeWooCommerce, SchemeDocuSign:
			return verifyShopifySignature(p, r, body)
		default:
			return verifyGenericSignature(p, r, body)
		}
	case "api_key":
		if p.APIKey == "" {
			return false
		}
		return subtle.ConstantTimeCompare([]byte(p.APIKey), []byte(r.Header.Get(p.APIKeyHeader))) == 1
	default:
		return false
	}
}

func verifyGenericSignature(p Provider, r *http.Request, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(p.Secret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	got := strings.TrimPrefix(r.Header.Get(p.SigHeader), "sha256=")
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func verifyStripeSignature(p Provider, r *http.Request, body []byte) bool {
	ts, v1 := "", ""
	for _, part := range strings.Split(r.Header.Get(p.SigHeader), ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			ts = kv[1]
		case "v1":
			v1 = kv[1]
		}
	}
	if ts == "" || v1 == "" || !withinSignatureTolerance(ts) {
		return false
	}
	mac := hmac.New(sha256.New, []byte(p.Secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(want), []byte(v1)) == 1
}

func verifySlackSignature(p Provider, r *http.Request, body []byte) bool {
	return verifyTimestampedV0Signature(p, r, body, "X-Slack-Request-Timestamp")
}

func verifyZoomSignature(p Provider, r *http.Request, body []byte) bool {
	return verifyTimestampedV0Signature(p, r, body, "x-zm-request-timestamp")
}

func verifyTimestampedV0Signature(p Provider, r *http.Request, body []byte, tsHeader string) bool {
	ts := r.Header.Get(tsHeader)
	if ts == "" || !withinSignatureTolerance(ts) {
		return false
	}
	mac := hmac.New(sha256.New, []byte(p.Secret))
	mac.Write([]byte("v0:"))
	mac.Write([]byte(ts))
	mac.Write([]byte(":"))
	mac.Write(body)
	want := "v0=" + hex.EncodeToString(mac.Sum(nil))
	got := r.Header.Get(p.SigHeader)
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func verifyShopifySignature(p Provider, r *http.Request, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(p.Secret))
	mac.Write(body)
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	got := r.Header.Get(p.SigHeader)
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func withinSignatureTolerance(unixTS string) bool {
	sec, err := strconv.ParseInt(unixTS, 10, 64)
	if err != nil {
		return false
	}
	diff := time.Since(time.Unix(sec, 0))
	if diff < 0 {
		diff = -diff
	}
	return diff <= signatureTimestampTolerance
}

func (a *Adapter) Send(ctx context.Context, ref map[string]any, text string) error {
	raw, _ := ref["url"].(string)
	if raw == "" {
		return fmt.Errorf("webhook: no reply url")
	}
	allowPrivate, _ := ref["allow_private"].(bool)
	if err := a.safeURL(raw, allowPrivate); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook: reply POST %d", resp.StatusCode)
	}
	return nil
}

func (a *Adapter) safeURL(raw string, allowPrivate bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("webhook: bad url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("webhook: scheme %q not allowed", u.Scheme)
	}
	if a.AllowPrivate || allowPrivate {
		return nil
	}
	host := u.Hostname()
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("webhook: resolve %q: %w", host, err)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("webhook: destination %s is not allowed", ip)
		}
		if ip.String() == "169.254.169.254" {
			return fmt.Errorf("webhook: metadata endpoint blocked")
		}
	}
	return nil
}

func contentType(h string) string {
	if i := strings.IndexByte(h, ';'); i >= 0 {
		h = h[:i]
	}
	return strings.ToLower(strings.TrimSpace(h))
}

func deliveryID(r *http.Request, body []byte) string {
	for _, h := range []string{"X-Delivery-Id", "X-GitHub-Delivery", "X-Request-Id", "Idempotency-Key"} {
		if v := r.Header.Get(h); v != "" {
			return v
		}
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:16])
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.LastIndexByte(xff, ','); i >= 0 {
			return strings.TrimSpace(xff[i+1:])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
