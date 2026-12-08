package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestAPI_JoinApp_GrantsCanBindOwnConnection(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.cfg.Auth.Enabled = true

	code, _ := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("alice install: %d", code)
	}

	// This test is about the join/leave mechanism itself (a non-owner opting
	// into an app they can already see), not about owner-only privacy -
	// model "chat" as the shared app it's meant to represent.
	if err := h.daemon.gdb.Model(&models.App{}).
		Where("app_id = ?", "chat").
		Update("legacy_public", true).Error; err != nil {
		t.Fatalf("mark chat legacy_public: %v", err)
	}
	h.daemon.forgetApp("chat")

	app, err := h.daemon.appMgr.GetApp(context.Background(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	bobCtx := withUserID(context.Background(), "bob")
	if h.daemon.canBindOwnConnection(bobCtx, app) {
		t.Fatal("bob must not be able to bind a connection before joining")
	}

	code, body := h.do(t, "POST", "/api/apps/chat/join", "bob", nil)
	if code != http.StatusOK {
		t.Fatalf("bob join: %d body=%v", code, body)
	}

	if !h.daemon.canBindOwnConnection(bobCtx, app) {
		t.Fatal("bob must be able to bind a connection after joining")
	}

	code, body = h.do(t, "POST", "/api/apps/chat/leave", "bob", nil)
	if code != http.StatusOK {
		t.Fatalf("bob leave: %d body=%v", code, body)
	}
	if h.daemon.canBindOwnConnection(bobCtx, app) {
		t.Fatal("bob must lose the ability to bind a connection after leaving")
	}
}

func TestAPI_JoinApp_OwnerNeedsNoMembershipRow(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.cfg.Auth.Enabled = true

	code, _ := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("alice install: %d", code)
	}
	app, err := h.daemon.appMgr.GetApp(context.Background(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	aliceCtx := withUserID(context.Background(), "alice")
	if !h.daemon.canBindOwnConnection(aliceCtx, app) {
		t.Fatal("the owner must always be able to bind a connection, no join needed")
	}
}

func TestAPI_TeamAgents_FollowsJoinAndLeave(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.cfg.Auth.Enabled = true
	if code, _ := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install: %d", code)
	}
	if err := h.daemon.gdb.Model(&models.App{}).Where("app_id = ?", "chat").Update("legacy_public", true).Error; err != nil {
		t.Fatal(err)
	}
	h.daemon.forgetApp("chat")
	team := func(user string) []any {
		t.Helper()
		code, body := h.do(t, "GET", "/api/team/agents", user, nil)
		if code != http.StatusOK {
			t.Fatalf("team %s: %d %v", user, code, body)
		}
		ids, _ := body["app_ids"].([]any)
		return ids
	}
	if got := team("carol"); len(got) != 0 {
		t.Fatalf("a new account starts with no agent: %v", got)
	}
	if code, _ := h.do(t, "POST", "/api/apps/chat/join", "bob", nil); code != http.StatusOK {
		t.Fatalf("join: %d", code)
	}
	if got := team("bob"); len(got) != 1 || got[0] != "chat" {
		t.Fatalf("a joined agent is in the team: %v", got)
	}
	if code, _ := h.do(t, "POST", "/api/apps/chat/leave", "bob", nil); code != http.StatusOK {
		t.Fatalf("leave: %d", code)
	}
	if got := team("bob"); len(got) != 0 {
		t.Fatalf("leaving takes it out: %v", got)
	}
	if code, _ := h.do(t, "POST", "/api/apps/chat/join", "bob", nil); code != http.StatusOK {
		t.Fatalf("join again: %d", code)
	}
	if err := h.daemon.gdb.Model(&models.App{}).Where("app_id = ?", "chat").Update("visibility", "debug").Error; err != nil {
		t.Fatal(err)
	}
	h.daemon.forgetApp("chat")
	if got := team("bob"); len(got) != 0 {
		t.Fatalf("a draft or test app is never part of a team: %v", got)
	}
}
