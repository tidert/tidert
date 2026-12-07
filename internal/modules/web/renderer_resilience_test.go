package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A renderer whose failure mode we control, to prove every Cloudflare failure
// shape degrades to the direct GET rather than breaking the fetch.
type flakyRenderer struct {
	calls atomic.Int32
	fail  func(n int32) (fetchedDoc, error)
}

func (f *flakyRenderer) name() string { return "flaky" }
func (f *flakyRenderer) render(ctx context.Context, url string) (fetchedDoc, error) {
	n := f.calls.Add(1)
	return f.fail(n)
}

func directPageServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
}

func moduleWith(t *testing.T, r pageRenderer) *Module {
	t.Helper()
	m := &Module{}
	m.apply(Config{
		FetchBackend:      "browser",
		FetchFallback:     "direct",
		AllowPrivateHosts: true,
		MaxContentLength:  1 << 20,
	})
	m.renderer = r
	return m
}

// Every realistic Cloudflare failure → the fetch still succeeds via direct GET.
func TestResilience_AllRendererFailuresFallBack(t *testing.T) {
	page := directPageServer(t, "<html>DIRECT-OK</html>")
	defer page.Close()

	failures := map[string]error{
		"provider down (network)": errors.New("cloudflare: dial tcp: connection refused"),
		"timeout":                 context.DeadlineExceeded,
		"token revoked (403)":     errors.New("cloudflare: HTTP 403: permission denied"),
		"rate limited (429)":      errors.New("cloudflare: HTTP 429: too many requests"),
		"server error (500)":      errors.New("cloudflare: HTTP 500"),
		"success=false envelope":  errors.New("cloudflare: HTTP 200: invalid url"),
	}
	for name, e := range failures {
		t.Run(name, func(t *testing.T) {
			m := moduleWith(t, &flakyRenderer{fail: func(int32) (fetchedDoc, error) {
				return fetchedDoc{}, e
			}})
			doc, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg)
			if err != nil {
				t.Fatalf("fetch must survive %q via fallback, got err: %v", name, err)
			}
			if !strings.Contains(doc.body, "DIRECT-OK") {
				t.Fatalf("expected direct fallback body, got %q", doc.body)
			}
		})
	}
}

// Empty renderer result (rendered nothing) also falls back.
func TestResilience_EmptyResultFallsBack(t *testing.T) {
	page := directPageServer(t, "<html>DIRECT-EMPTY</html>")
	defer page.Close()
	m := moduleWith(t, &flakyRenderer{fail: func(int32) (fetchedDoc, error) {
		return fetchedDoc{body: "   "}, nil // whitespace-only → treated as empty
	}})
	doc, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg)
	if err != nil {
		t.Fatalf("empty result should fall back, got: %v", err)
	}
	if !strings.Contains(doc.body, "DIRECT-EMPTY") {
		t.Fatalf("got %q", doc.body)
	}
}

// After breakerThreshold consecutive failures, the renderer is bypassed: further
// fetches go straight to direct WITHOUT calling the renderer at all (no latency
// from a down provider). It self-heals after the cooldown.
func TestResilience_CircuitBreakerBypassesAfterRepeatedFailures(t *testing.T) {
	page := directPageServer(t, "<html>DIRECT</html>")
	defer page.Close()

	fr := &flakyRenderer{fail: func(int32) (fetchedDoc, error) {
		return fetchedDoc{}, errors.New("cloudflare down")
	}}
	m := moduleWith(t, fr)

	// Drive it past the threshold; every fetch still succeeds via fallback.
	for i := 0; i < breakerThreshold; i++ {
		if _, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg); err != nil {
			t.Fatalf("fetch %d should succeed via fallback: %v", i, err)
		}
	}
	callsAtOpen := fr.calls.Load()
	if callsAtOpen != int32(breakerThreshold) {
		t.Fatalf("expected %d renderer calls before open, got %d", breakerThreshold, callsAtOpen)
	}

	// Circuit now open: the next fetches must NOT call the renderer.
	for i := 0; i < 5; i++ {
		if _, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg); err != nil {
			t.Fatalf("fetch while open should still succeed via direct: %v", err)
		}
	}
	if fr.calls.Load() != callsAtOpen {
		t.Fatalf("renderer was called while circuit open (calls %d → %d)", callsAtOpen, fr.calls.Load())
	}
}

// The breaker self-heals: once the cooldown passes, a successful render closes it.
func TestResilience_CircuitBreakerSelfHeals(t *testing.T) {
	var b rendererBreaker
	for i := 0; i < breakerThreshold; i++ {
		b.onFailure()
	}
	if b.allow() {
		t.Fatal("circuit should be open after threshold failures")
	}
	// Simulate cooldown elapsed.
	b.openTill.Store(time.Now().Add(-time.Second).UnixNano())
	if !b.allow() {
		t.Fatal("circuit should allow a probe after cooldown")
	}
	b.onSuccess()
	if !b.allow() || b.failures.Load() != 0 {
		t.Fatal("a success after cooldown must fully close the circuit")
	}
}

// With fallback disabled the renderer error surfaces (loud), never a silent hang.
func TestResilience_NoFallbackSurfacesError(t *testing.T) {
	page := directPageServer(t, "<html>DIRECT</html>")
	defer page.Close()
	m := &Module{}
	m.apply(Config{FetchBackend: "browser", FetchFallback: "none", AllowPrivateHosts: true, MaxContentLength: 1 << 20})
	m.renderer = &flakyRenderer{fail: func(int32) (fetchedDoc, error) {
		return fetchedDoc{}, errors.New("cloudflare down")
	}}
	if _, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg); err == nil {
		t.Fatal("expected the error to surface when fallback is off")
	}
}
