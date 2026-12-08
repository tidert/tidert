package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func newTeamsTestHarness(t *testing.T) *appMgrHarness {
	t.Helper()
	h := newAppMgrHarness(t)

	// Wire a real session bus into the same Daemon so /sessions works too,
	// mirroring newAPIHarness (api_test.go) - newAppMgrHarness alone only
	// sets up the DB-backed appmgr side, not session infrastructure.
	paths := sessionstore.NewPaths(t.TempDir())
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:            paths,
		NumShards:        2,
		QueueCapPerShard: 4096,
		BatchMax:         100,
		FlushInterval:    2 * time.Millisecond,
		Fsync:            true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := flusher.Start(); err != nil {
		t.Fatal(err)
	}
	bus, err := sessionstore.NewBus(sessionstore.BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		EvictionInterval:    time.Hour,
		StateIdleEvictAfter: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	rt := newFakeRealtime()
	builder := sessionstore.NewEnvelopeBuilder("inst-teams", []string{"chat", "tools"})
	bridge := NewSocketIOBridge(rt, bus, builder, paths, NullAuth{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	bridge.Start(context.Background())

	h.daemon.sessionStore = bus
	h.daemon.sessionFlusher = flusher
	h.daemon.sessionPaths = paths
	h.daemon.envelopeBuilder = builder
	h.daemon.bridge = bridge
	h.daemon.sessionRunner = newSessionRunner(func(ctx context.Context, in agentrun.TurnInput) error {
		return nil
	}, turnSafetyCutoff, h.daemon.logger)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bridge.Stop(ctx)
		bus.Stop(ctx)
		flusher.Stop(ctx)
	})

	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/api/teams", h.daemon.createTeam)
		r.Get("/api/teams", h.daemon.listMyTeams)
		r.Get("/api/teams/{team_id}", h.daemon.getTeam)
		r.Delete("/api/teams/{team_id}", h.daemon.deleteTeam)
		r.Get("/api/teams/{team_id}/members", h.daemon.listTeamMembers)
		r.Post("/api/teams/{team_id}/members", h.daemon.addTeamMember)
		r.Delete("/api/teams/{team_id}/members/{user_id}", h.daemon.removeTeamMember)
		r.Post("/api/apps/{app_id}/sessions", h.daemon.createSession)
	})
	return h
}

func TestTeams_ShareMakesAppVisibleToMembersOnly(t *testing.T) {
	h := newTeamsTestHarness(t)

	// alice creates a team and adds bob.
	code, team := h.do(t, "POST", "/api/teams", "alice", map[string]any{"name": "Acme"})
	if code != http.StatusOK {
		t.Fatalf("create team: %d %v", code, team)
	}
	teamID, _ := team["id"].(string)
	if teamID == "" {
		t.Fatalf("no team id: %v", team)
	}
	code, _ = h.do(t, "POST", "/api/teams/"+teamID+"/members", "alice", map[string]any{"user_id": "bob"})
	if code != http.StatusOK {
		t.Fatalf("add bob: %d", code)
	}

	// alice publishes an app (production, owned by alice - private by default per Phase 1).
	code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("install: %d %v", code, out)
	}

	// carol (not on the team) must not see it.
	code, list := h.do(t, "GET", "/api/apps", "carol", nil)
	if code != http.StatusOK || containsAppID(list, "chat") {
		t.Fatalf("carol must not see the app before sharing: %d %v", code, list)
	}
	// bob (not yet shared with, just a teammate) must not see it either -
	// sharing is an explicit act, not implied by team membership alone.
	code, list = h.do(t, "GET", "/api/apps", "bob", nil)
	if code != http.StatusOK || containsAppID(list, "chat") {
		t.Fatalf("bob must not see the app before it's shared with the team: %d %v", code, list)
	}

	// alice shares the app with the team.
	code, shareOut := h.do(t, "POST", "/api/apps/chat/share", "alice", map[string]any{"team_id": teamID})
	if code != http.StatusOK {
		t.Fatalf("share: %d %v", code, shareOut)
	}

	// bob now sees it; carol still doesn't.
	code, list = h.do(t, "GET", "/api/apps", "bob", nil)
	if code != http.StatusOK || !containsAppID(list, "chat") {
		t.Fatalf("bob must see the app once it's shared with his team: %d %v", code, list)
	}
	code, list = h.do(t, "GET", "/api/apps", "carol", nil)
	if code != http.StatusOK || containsAppID(list, "chat") {
		t.Fatalf("carol (not on the team) must still not see the app: %d %v", code, list)
	}

	// bob can also actually create a session now (RunnableByCaller path).
	code, bobOut := h.do(t, "POST", "/api/apps/chat/sessions", "bob", map[string]any{})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("bob must be able to create a session on a team-shared app: %d %v", code, bobOut)
	}
	code, _ = h.do(t, "POST", "/api/apps/chat/sessions", "carol", map[string]any{})
	if code == http.StatusCreated || code == http.StatusOK {
		t.Fatalf("carol must NOT be able to create a session on an app not shared with her: %d", code)
	}
}

func TestTeams_OnlyOwnerCanShare(t *testing.T) {
	h := newTeamsTestHarness(t)
	code, team := h.do(t, "POST", "/api/teams", "alice", map[string]any{"name": "Acme"})
	if code != http.StatusOK {
		t.Fatalf("create team: %d", code)
	}
	teamID, _ := team["id"].(string)

	code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("install: %d %v", code, out)
	}

	code, _ = h.do(t, "POST", "/api/apps/chat/share", "mallory", map[string]any{"team_id": teamID})
	if code != http.StatusForbidden {
		t.Fatalf("a non-owner must not be able to share someone else's app: %d", code)
	}
}

func TestTeams_DeletingTeamClearsAppShare(t *testing.T) {
	h := newTeamsTestHarness(t)
	code, team := h.do(t, "POST", "/api/teams", "alice", map[string]any{"name": "Acme"})
	if code != http.StatusOK {
		t.Fatalf("create team: %d", code)
	}
	teamID, _ := team["id"].(string)
	h.do(t, "POST", "/api/teams/"+teamID+"/members", "alice", map[string]any{"user_id": "bob"})

	code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("install: %d %v", code, out)
	}
	code, _ = h.do(t, "POST", "/api/apps/chat/share", "alice", map[string]any{"team_id": teamID})
	if code != http.StatusOK {
		t.Fatalf("share: %d", code)
	}
	code, list := h.do(t, "GET", "/api/apps", "bob", nil)
	if code != http.StatusOK || !containsAppID(list, "chat") {
		t.Fatalf("bob should see it while shared: %d %v", code, list)
	}

	code, _ = h.do(t, "DELETE", "/api/teams/"+teamID, "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("delete team: %d", code)
	}
	code, list = h.do(t, "GET", "/api/apps", "bob", nil)
	if code != http.StatusOK || containsAppID(list, "chat") {
		t.Fatalf("bob must lose access once the team is deleted: %d %v", code, list)
	}
}

func containsAppID(list map[string]any, appID string) bool {
	raw, _ := list["apps"].([]any)
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if m["app_id"] == appID {
			return true
		}
	}
	return false
}
