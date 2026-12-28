package rag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestChroma_URLRequired(t *testing.T) {
	for _, raw := range []string{"", " \t\n"} {
		be, err := newBackend(Config{Backend: Backend{Type: "chroma", URL: raw}})
		if be != nil {
			defer be.Close()
		}
		if err == nil || err.Error() != "rag/chroma: url is required" || be != nil {
			t.Errorf("missing URL %q: backend=%v, err=%v", raw, be, err)
		}
	}
}

func TestChroma_URLValidation(t *testing.T) {
	for _, raw := range []string{"file:///tmp/chroma", "http://user:pass@localhost:8000", "http://localhost:8000?token=x", "http://localhost:8000#frag"} {
		if _, err := newChromaBackend(Backend{URL: raw}); err == nil {
			t.Errorf("accepted invalid URL %q", raw)
		}
	}
	if _, err := newChromaBackend(Backend{URL: "http://localhost:8000", Tenant: ".."}); err == nil {
		t.Fatal("accepted invalid tenant")
	}
}

func TestChroma_HTTPErrorAndToken(t *testing.T) {
	var redirected atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Store(true); w.WriteHeader(http.StatusOK) }))
	defer destination.Close()
	var status atomic.Int32
	status.Store(http.StatusForbidden)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-chroma-token") != "test-token" {
			t.Error("missing configured Chroma token")
		}
		if r.URL.Path != "/api/v2/tenants/team/databases/knowledge/collections/docs" {
			t.Errorf("wrong path %s", r.URL.Path)
		}
		code := int(status.Load())
		if code == http.StatusTemporaryRedirect {
			http.Redirect(w, r, destination.URL, code)
			return
		}
		w.WriteHeader(code)
	}))
	defer source.Close()
	be, err := newChromaBackend(Backend{URL: source.URL, APIKey: "test-token", Tenant: "team", Database: "knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	defer be.Close()
	ctx := context.Background()
	if _, err = be.KBInfo(ctx, "docs"); err == nil {
		t.Fatal("authorization failure mistaken for nonexistence")
	}
	status.Store(http.StatusNotFound)
	if info, err := be.KBInfo(ctx, "docs"); err != nil || info.Exists {
		t.Fatalf("not-found behavior %+v %v", info, err)
	}
	status.Store(http.StatusTemporaryRedirect)
	if _, err = be.KBInfo(ctx, "docs"); err == nil || redirected.Load() {
		t.Fatal("followed unexpected redirect")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = be.KBInfo(canceled, "docs"); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestChroma_ManagedEgressGuard(t *testing.T) {
	t.Setenv("TIDE_EGRESS_GUARD", "1")
	var reached atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true) }))
	defer server.Close()
	be, err := newChromaBackend(Backend{URL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer be.Close()
	if _, err = be.KBInfo(context.Background(), "docs"); err == nil || reached.Load() {
		t.Fatal("managed egress guard did not block loopback")
	}
}
