package whatsapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
)

func get(a *Adapter, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w
}

// Toggling a whatsapp trigger off in the dashboard used to have zero effect
// live - whatsapp.Adapter had no Disarm at all - the webhook stayed fully
// reachable regardless of the DB flag.
func TestDisarm_RouteBecomesUnreachable(t *testing.T) {
	a := New([]Provider{{Name: "wa", Path: "/wa"}}, nil)
	a.sink = func(context.Context, adapter.Event) error { return nil }

	live := get(a, "/wa")
	if live.Code == http.StatusNotFound {
		t.Fatalf("armed route should not 404, got %d", live.Code)
	}

	if !a.Disarm("wa") {
		t.Fatal("Disarm on an armed provider should report true")
	}

	dead := get(a, "/wa")
	if dead.Code != http.StatusNotFound {
		t.Fatalf("disarmed route must 404, got %d", dead.Code)
	}
}

func TestDisarm_UnknownProviderReturnsFalse(t *testing.T) {
	a := New(nil, nil)
	if a.Disarm("ghost") {
		t.Fatal("disarming a provider that was never armed should report false")
	}
}
