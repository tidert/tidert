package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
)

func sign(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func post(a *Adapter, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w
}

func TestInbound_HMAC(t *testing.T) {
	p := Provider{Name: "gh", Path: "/hook/gh", Auth: "signature", Secret: "s3cr3t", SigHeader: "X-Sig"}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"user":"bob"}`

	if w := post(a, "/hook/gh", body, map[string]string{"Content-Type": "application/json", "X-Sig": sign("s3cr3t", body)}); w.Code != http.StatusAccepted {
		t.Fatalf("valid sig: code=%d", w.Code)
	}
	if len(got) != 1 || got[0].Payload["user"] != "bob" {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/gh", body, map[string]string{"Content-Type": "application/json", "X-Sig": "sha256=deadbeef"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("bad-sig event leaked: %+v", got)
	}
}

func TestInbound_SizeAndContentType(t *testing.T) {
	a := New([]Provider{{Name: "p", Path: "/h", MaxBytes: 16}})
	a.sink = func(context.Context, adapter.Event) error { return nil }

	if w := post(a, "/h", strings.Repeat("x", 100), map[string]string{"Content-Type": "application/json"}); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: code=%d", w.Code)
	}
	if w := post(a, "/h", "x", map[string]string{"Content-Type": "application/xml"}); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("bad content-type: code=%d", w.Code)
	}
	if w := post(a, "/unknown", "x", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown path: code=%d", w.Code)
	}
}

func TestInbound_DeliveryIDDedup(t *testing.T) {
	a := New([]Provider{{Name: "p", Path: "/h", Auth: "none"}})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }
	post(a, "/h", `{}`, map[string]string{"Content-Type": "application/json", "X-Delivery-Id": "abc123"})
	if len(got) != 1 || got[0].DedupKey != "abc123" {
		t.Fatalf("delivery id not used as dedup key: %+v", got)
	}
}

func TestOutbound_SendAndSSRF(t *testing.T) {
	var mu sync.Mutex
	var received string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		received = string(b)
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()

	a := New(nil)
	a.AllowPrivate = true
	if err := a.Send(context.Background(), map[string]any{"url": srv.URL}, "the reply"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !strings.Contains(received, "the reply") {
		t.Fatalf("server did not receive reply: %q", received)
	}

	a.AllowPrivate = false
	if err := a.Send(context.Background(), map[string]any{"url": srv.URL}, "x"); err == nil {
		t.Fatal("loopback destination should be blocked by SSRF guard")
	}
	if err := a.Send(context.Background(), map[string]any{"url": "http://169.254.169.254/latest/meta-data/"}, "x"); err == nil {
		t.Fatal("metadata endpoint should be blocked")
	}
	if err := a.Send(context.Background(), map[string]any{"url": "file:///etc/passwd"}, "x"); err == nil {
		t.Fatal("non-http scheme should be blocked")
	}
}

func TestInbound_GitHubSignature_DefaultsHeaderName(t *testing.T) {
	p := Provider{Name: "gh", Path: "/hook/gh", Auth: "signature", Secret: "s3cr3t", SignatureScheme: SchemeGitHub}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"repo":"fluxrt"}`
	if w := post(a, "/hook/gh", body, map[string]string{"Content-Type": "application/json", "X-Hub-Signature-256": sign("s3cr3t", body)}); w.Code != http.StatusAccepted {
		t.Fatalf("valid github sig on the default header: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}
}

func TestInbound_StripeSignature(t *testing.T) {
	p := Provider{Name: "st", Path: "/hook/stripe", Auth: "signature", Secret: "whsec_test", SignatureScheme: SchemeStripe}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"id":"evt_1"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("whsec_test"))
	mac.Write([]byte(ts + "." + body))
	v1 := hex.EncodeToString(mac.Sum(nil))
	header := "t=" + ts + ",v1=" + v1

	if w := post(a, "/hook/stripe", body, map[string]string{"Content-Type": "application/json", "Stripe-Signature": header}); w.Code != http.StatusAccepted {
		t.Fatalf("valid stripe sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/stripe", body, map[string]string{"Content-Type": "application/json", "Stripe-Signature": "t=" + ts + ",v1=deadbeef"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad stripe sig: code=%d", w.Code)
	}

	oldTS := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	mac2 := hmac.New(sha256.New, []byte("whsec_test"))
	mac2.Write([]byte(oldTS + "." + body))
	v1old := hex.EncodeToString(mac2.Sum(nil))
	if w := post(a, "/hook/stripe", body, map[string]string{"Content-Type": "application/json", "Stripe-Signature": "t=" + oldTS + ",v1=" + v1old}); w.Code != http.StatusUnauthorized {
		t.Fatalf("stale timestamp should be rejected (replay guard): code=%d", w.Code)
	}
}

func TestInbound_SlackSignature(t *testing.T) {
	p := Provider{Name: "sl", Path: "/hook/slack", Auth: "signature", Secret: "slacksecret", SignatureScheme: SchemeSlack}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"type":"event_callback"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("slacksecret"))
	mac.Write([]byte("v0:" + ts + ":" + body))
	sig := "v0=" + hex.EncodeToString(mac.Sum(nil))

	if w := post(a, "/hook/slack", body, map[string]string{"Content-Type": "application/json", "X-Slack-Signature": sig, "X-Slack-Request-Timestamp": ts}); w.Code != http.StatusAccepted {
		t.Fatalf("valid slack sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/slack", body, map[string]string{"Content-Type": "application/json", "X-Slack-Signature": "v0=deadbeef", "X-Slack-Request-Timestamp": ts}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad slack sig: code=%d", w.Code)
	}
}

func TestInbound_ShopifySignature(t *testing.T) {
	p := Provider{Name: "sh", Path: "/hook/shopify", Auth: "signature", Secret: "shopifysecret", SignatureScheme: SchemeShopify}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"order_id":42}`
	mac := hmac.New(sha256.New, []byte("shopifysecret"))
	mac.Write([]byte(body))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	if w := post(a, "/hook/shopify", body, map[string]string{"Content-Type": "application/json", "X-Shopify-Hmac-SHA256": sig}); w.Code != http.StatusAccepted {
		t.Fatalf("valid shopify sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/shopify", body, map[string]string{"Content-Type": "application/json", "X-Shopify-Hmac-SHA256": "bm90dGhlcmVhbHNpZw=="}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad shopify sig: code=%d", w.Code)
	}
}

func TestInbound_LinearSignature(t *testing.T) {
	p := Provider{Name: "li", Path: "/hook/linear", Auth: "signature", Secret: "linearsecret", SignatureScheme: SchemeLinear}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"action":"create","type":"Issue"}`
	if w := post(a, "/hook/linear", body, map[string]string{"Content-Type": "application/json", "Linear-Signature": sign("linearsecret", body)[len("sha256="):]}); w.Code != http.StatusAccepted {
		t.Fatalf("valid linear sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/linear", body, map[string]string{"Content-Type": "application/json", "Linear-Signature": "deadbeef"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad linear sig: code=%d", w.Code)
	}
}

func TestInbound_NotionSignature(t *testing.T) {
	p := Provider{Name: "no", Path: "/hook/notion", Auth: "signature", Secret: "notionsecret", SignatureScheme: SchemeNotion}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"type":"page.created"}`
	if w := post(a, "/hook/notion", body, map[string]string{"Content-Type": "application/json", "X-Notion-Signature": sign("notionsecret", body)}); w.Code != http.StatusAccepted {
		t.Fatalf("valid notion sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/notion", body, map[string]string{"Content-Type": "application/json", "X-Notion-Signature": "sha256=deadbeef"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad notion sig: code=%d", w.Code)
	}
}

func TestInbound_WooCommerceSignature(t *testing.T) {
	p := Provider{Name: "wc", Path: "/hook/woo", Auth: "signature", Secret: "woosecret", SignatureScheme: SchemeWooCommerce}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"id":7}`
	mac := hmac.New(sha256.New, []byte("woosecret"))
	mac.Write([]byte(body))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	if w := post(a, "/hook/woo", body, map[string]string{"Content-Type": "application/json", "X-WC-Webhook-Signature": sig}); w.Code != http.StatusAccepted {
		t.Fatalf("valid woocommerce sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/woo", body, map[string]string{"Content-Type": "application/json", "X-WC-Webhook-Signature": "bm90dGhlcmVhbHNpZw=="}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad woocommerce sig: code=%d", w.Code)
	}
}

func TestInbound_DocuSignSignature(t *testing.T) {
	p := Provider{Name: "ds", Path: "/hook/docusign", Auth: "signature", Secret: "docusignsecret", SignatureScheme: SchemeDocuSign}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"envelopeId":"abc"}`
	mac := hmac.New(sha256.New, []byte("docusignsecret"))
	mac.Write([]byte(body))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	if w := post(a, "/hook/docusign", body, map[string]string{"Content-Type": "application/json", "X-DocuSign-Signature-1": sig}); w.Code != http.StatusAccepted {
		t.Fatalf("valid docusign sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/docusign", body, map[string]string{"Content-Type": "application/json", "X-DocuSign-Signature-1": "bm90dGhlcmVhbHNpZw=="}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad docusign sig: code=%d", w.Code)
	}
}

func TestInbound_CalendlySignature(t *testing.T) {
	p := Provider{Name: "cl", Path: "/hook/calendly", Auth: "signature", Secret: "calendlysecret", SignatureScheme: SchemeCalendly}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"event":"invitee.created"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("calendlysecret"))
	mac.Write([]byte(ts + "." + body))
	v1 := hex.EncodeToString(mac.Sum(nil))
	header := "t=" + ts + ",v1=" + v1

	if w := post(a, "/hook/calendly", body, map[string]string{"Content-Type": "application/json", "Calendly-Webhook-Signature": header}); w.Code != http.StatusAccepted {
		t.Fatalf("valid calendly sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/calendly", body, map[string]string{"Content-Type": "application/json", "Calendly-Webhook-Signature": "t=" + ts + ",v1=deadbeef"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad calendly sig: code=%d", w.Code)
	}
}

func TestInbound_ZoomSignature(t *testing.T) {
	p := Provider{Name: "zm", Path: "/hook/zoom", Auth: "signature", Secret: "zoomsecret", SignatureScheme: SchemeZoom}
	a := New([]Provider{p})
	var got []adapter.Event
	a.sink = func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	body := `{"event":"meeting.started"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("zoomsecret"))
	mac.Write([]byte("v0:" + ts + ":" + body))
	sig := "v0=" + hex.EncodeToString(mac.Sum(nil))

	if w := post(a, "/hook/zoom", body, map[string]string{"Content-Type": "application/json", "x-zm-signature": sig, "x-zm-request-timestamp": ts}); w.Code != http.StatusAccepted {
		t.Fatalf("valid zoom sig: code=%d", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("event not delivered: %+v", got)
	}

	if w := post(a, "/hook/zoom", body, map[string]string{"Content-Type": "application/json", "x-zm-signature": "v0=deadbeef", "x-zm-request-timestamp": ts}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad zoom sig: code=%d", w.Code)
	}
}

func TestAuthFailClosedOnEmptyCredentials(t *testing.T) {
	a := New([]Provider{
		{Name: "k", Path: "/hook/k", Auth: "api_key", APIKey: ""},
		{Name: "s", Path: "/hook/s", Auth: "signature", Secret: ""},
	})
	a.sink = func(context.Context, adapter.Event) error { return nil }
	for _, path := range []string{"/hook/k", "/hook/s"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with empty credential: status %d, want 401 (fail closed)", path, rec.Code)
		}
	}
}
