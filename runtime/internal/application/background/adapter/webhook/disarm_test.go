package webhook

import (
	"context"
	"net/http"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
)

// Toggling a webhook trigger off in the dashboard used to only flip a DB
// flag - the route stayed live and fully publicly reachable regardless.
// Disarm must actually take the route offline.
func TestDisarm_RouteBecomesUnreachable(t *testing.T) {
	a := New([]Provider{{Name: "gh", Path: "/hook/gh", Auth: "none"}})
	a.sink = func(context.Context, adapter.Event) error { return nil }

	live := post(a, "/hook/gh", `{}`, nil)
	if live.Code != http.StatusAccepted {
		t.Fatalf("armed route should accept, got %d", live.Code)
	}

	if !a.Disarm("gh") {
		t.Fatal("Disarm on an armed provider should report true")
	}

	dead := post(a, "/hook/gh", `{}`, nil)
	if dead.Code != http.StatusNotFound {
		t.Fatalf("disarmed route must 404, got %d", dead.Code)
	}
}

func TestDisarm_UnknownProviderReturnsFalse(t *testing.T) {
	a := New(nil)
	if a.Disarm("ghost") {
		t.Fatal("disarming a provider that was never armed should report false")
	}
}

// Re-arming after a disarm must bring the route back, same as production.
func TestArm_AfterDisarm_RouteComesBack(t *testing.T) {
	a := New([]Provider{{Name: "gh", Path: "/hook/gh", Auth: "none"}})
	a.sink = func(context.Context, adapter.Event) error { return nil }
	a.Disarm("gh")
	if code := post(a, "/hook/gh", `{}`, nil).Code; code != http.StatusNotFound {
		t.Fatalf("should be disarmed, got %d", code)
	}

	if err := a.Arm(Provider{Name: "gh", Path: "/hook/gh", Auth: "none"}); err != nil {
		t.Fatalf("re-arm: %v", err)
	}
	if code := post(a, "/hook/gh", `{}`, nil).Code; code != http.StatusAccepted {
		t.Fatalf("re-armed route should accept again, got %d", code)
	}
}
