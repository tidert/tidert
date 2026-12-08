package httplimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNilLimiterAlwaysAllows(t *testing.T) {
	var l *Limiter // disabled
	for i := 0; i < 1000; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatal("nil limiter must always allow")
		}
	}
}

func TestBurstThenBlock(t *testing.T) {
	l := New(1, 3) // 1 rps, burst 3
	defer l.Stop()
	ip := "10.0.0.1"
	// First 3 (burst) pass instantly.
	for i := 0; i < 3; i++ {
		if !l.Allow(ip) {
			t.Fatalf("request %d within burst should pass", i+1)
		}
	}
	// 4th within the same instant is blocked.
	if l.Allow(ip) {
		t.Fatal("4th request beyond burst should be blocked")
	}
	// A different IP is unaffected (per-key isolation).
	if !l.Allow("10.0.0.2") {
		t.Fatal("a different IP must have its own bucket")
	}
}

func TestMiddleware429(t *testing.T) {
	l := New(1, 1)
	defer l.Stop()
	key := func(r *http.Request) string { return "same" }
	h := Middleware(l, key)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", rec1.Code)
	}
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: got %d, want 429", rec2.Code)
	}
	if rec2.Header().Get("Retry-After") == "" {
		t.Error("429 should carry a Retry-After header")
	}
}

func TestNilMiddlewareIsPassthrough(t *testing.T) {
	var l *Limiter
	called := false
	h := Middleware(l, func(r *http.Request) string { return "x" })(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if !called {
		t.Fatal("nil limiter middleware must pass through to next")
	}
}
