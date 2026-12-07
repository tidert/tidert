package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func TestUserTimezone_EveryUserHasOneAndAChosenOneWins(t *testing.T) {
	h := newTeamsTestHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.UserPreference{}); err != nil {
		t.Fatal(err)
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/me/timezone", d.getMyTimezone)
		r.Put("/api/me/timezone", d.putMyTimezone)
	})
	ctx := context.Background()
	user := "tz-owner-1"
	forget := func() {
		userTZCache.Delete(user)
		userTimezones.Delete(user)
	}
	defer forget()

	if got := d.userTimezone(ctx, user); got != "" {
		t.Fatalf("a user nobody told us about has no time zone yet: %q", got)
	}
	d.browserTimezone(user, "Europe/Paris")
	forget()
	if got := d.userTimezone(ctx, user); got != "Europe/Paris" {
		t.Fatalf("the browser's time zone is kept across a restart: %q", got)
	}
	if loc := d.ruleLocationFor(ctx, "", user); loc.String() != "Europe/Paris" {
		t.Fatalf("a rule with no time zone runs on its owner's clock: %s", loc)
	}
	if loc := d.ruleLocationFor(ctx, "America/Montreal", user); loc.String() != "America/Montreal" {
		t.Fatalf("a rule's own time zone wins: %s", loc)
	}

	code, out := h.do(t, http.MethodPut, "/api/me/timezone", user, map[string]any{"timezone": "Africa/Douala", "manual": true})
	if code != http.StatusOK {
		t.Fatalf("choose a time zone: %d %v", code, out)
	}
	d.browserTimezone(user, "Asia/Tokyo")
	forget()
	code, out = h.do(t, http.MethodGet, "/api/me/timezone", user, nil)
	if code != http.StatusOK || out["timezone"] != "Africa/Douala" || out["manual"] != true {
		t.Fatalf("a time zone set by hand is never replaced by the browser's: %d %v", code, out)
	}
	if got := UserTimezone(user); got != "Africa/Douala" {
		t.Fatalf("every part of the daemon reads the same time zone, even after a restart: %q", got)
	}

	if code, _ := h.do(t, http.MethodPut, "/api/me/timezone", user, map[string]any{"timezone": "Mars/Olympus", "manual": true}); code != http.StatusBadRequest {
		t.Fatalf("an unknown time zone is refused: %d", code)
	}
	if code, out := h.do(t, http.MethodPut, "/api/me/timezone", user, map[string]any{"timezone": "", "manual": false}); code != http.StatusOK {
		t.Fatalf("back to automatic: %d %v", code, out)
	}
	d.browserTimezone(user, "Asia/Tokyo")
	if got := d.userTimezone(ctx, user); got != "Asia/Tokyo" {
		t.Fatalf("in automatic mode the browser's time zone is followed again: %q", got)
	}
}
