package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPINoStore_BrowsersNeverKeepAnAPIAnswer(t *testing.T) {
	gone := apiNoStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
	}))
	rec := httptest.NewRecorder()
	gone.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/team/channels/c/tasks", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("a 410 on /api must not be cached by the browser, Cache-Control=%q", got)
	}
}

func TestAPINoStore_RoutesKeepTheirOwnCachePolicy(t *testing.T) {
	blob := apiNoStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	blob.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/blobs/abc", nil))
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("an immutable blob must keep its own cache policy, got %q", got)
	}
}
