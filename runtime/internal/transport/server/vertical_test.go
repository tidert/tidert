package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
)

func routesOf(t *testing.T, mount func(chi.Router)) map[string]bool {
	t.Helper()
	r := chi.NewRouter()
	mount(r)
	out := map[string]bool{}
	if err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		out[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// fakeVertical brings one public route, one authenticated route, and holds
// every customer turn.
type fakeVertical struct{ started *bool }

func (fakeVertical) Name() string { return "fake" }
func (fakeVertical) MountPublic(r chi.Router) {
	r.Get("/api/public/fake", func(http.ResponseWriter, *http.Request) {})
}
func (fakeVertical) MountAuthed(r chi.Router) {
	r.Get("/api/fake", func(http.ResponseWriter, *http.Request) {})
}
func (v fakeVertical) Start(context.Context) { *v.started = true }
func (fakeVertical) AdmitsCustomerTurn(context.Context, string, string, string, string, string) bool {
	return true
}
func (fakeVertical) HoldsCustomerTurn(context.Context, string, string, string) bool { return true }

func daemonWith(vs ...Vertical) *Daemon {
	d := &Daemon{}
	d.verticalsOnce.Do(func() { d.verticalList = vs })
	return d
}

// A vertical's routes are mounted where the platform puts them: its public
// ones on the root router, its own API behind authentication.
func TestVerticals_TheDaemonMountsAndStartsEachVertical(t *testing.T) {
	started := false
	d := daemonWith(fakeVertical{started: &started})
	public := routesOf(t, d.mountVerticalsPublic)
	authed := routesOf(t, d.mountVerticalsAuthed)
	if !public["GET /api/public/fake"] || public["GET /api/fake"] {
		t.Fatalf("public routes: %v", public)
	}
	if !authed["GET /api/fake"] || authed["GET /api/public/fake"] {
		t.Fatalf("authenticated routes: %v", authed)
	}
	d.startVerticals(context.Background())
	if !started {
		t.Fatal("the vertical's jobs were not started")
	}
}

// A vertical that implements a hook is asked; the platform keeps its default otherwise.
func TestVerticals_AHookIsAskedOnlyOfTheVerticalsThatImplementIt(t *testing.T) {
	started := false
	d := daemonWith(fakeVertical{started: &started})
	if !d.holdsCustomerTurn(context.Background(), "owner", "app", "s1") {
		t.Fatal("the vertical holds the turn, the platform must hold it too")
	}
	if got := d.shapeCustomerMessage(context.Background(), "u1", "bonjour"); got != "bonjour" {
		t.Fatalf("a hook the vertical does not implement changed the message: %q", got)
	}
}

// Verticals are built once per daemon, so a vertical keeps its own state.
func TestVerticals_AreBuiltOncePerDaemon(t *testing.T) {
	saved := verticalFactories
	t.Cleanup(func() { verticalFactories = saved })
	built := 0
	registerVertical(func(*Daemon) Vertical { built++; return fakeVertical{started: new(bool)} })
	d := &Daemon{}
	d.verticals()
	d.verticals()
	if built != 1 {
		t.Fatalf("the vertical was built %d times, want once", built)
	}
}

// Without any vertical, customer messages reach the agent unchanged, nothing
// holds a turn and the customer guard is on with its default threshold.
func TestVerticals_HooksKeepTheirDefaultsWithoutAVertical(t *testing.T) {
	d := daemonWith()
	ctx := context.Background()
	if got := d.shapeCustomerMessage(ctx, "u1", "bonjour"); got != "bonjour" {
		t.Fatalf("message changed without a vertical: %q", got)
	}
	if off, reports := d.guardSettings(ctx, "owner"); off || reports != 0 {
		t.Fatalf("guard settings without a vertical: off=%v reports=%d", off, reports)
	}
	if !d.admitsCustomerTurn(ctx, "o", "a", "s", "whatsapp", "l") || d.holdsCustomerTurn(ctx, "o", "a", "s") {
		t.Fatal("without a vertical every customer turn is admitted and none is held")
	}
	if isVerticalBoard("Commandes") || len(hiddenCompanyKeys()) != 0 {
		t.Fatal("without a vertical no board is locked and no company key is hidden")
	}
}
