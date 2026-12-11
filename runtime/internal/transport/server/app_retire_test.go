package server

import (
	"net/http"

	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func installOwned(t *testing.T, h *appMgrHarness, appID, owner string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), appID)
	writeMinimalAppForHarness(t, src, appID)
	if code, out := h.do(t, "POST", "/api/apps/install", owner, map[string]any{"source": src}); code != http.StatusOK {
		t.Fatalf("install %s: %d %v", appID, code, out)
	}
	if err := h.daemon.gdb.Model(&models.App{}).Where("app_id = ?", appID).Update("owner_user_id", owner).Error; err != nil {
		t.Fatal(err)
	}
}

func disabledIDs(t *testing.T, h *appMgrHarness, user string) map[string]bool {
	t.Helper()
	code, out := h.do(t, "GET", "/api/apps/disabled", user, nil)
	if code != http.StatusOK {
		t.Fatalf("list disabled: %d %v", code, out)
	}
	got := map[string]bool{}
	raw, _ := out["apps"].([]any)
	for _, a := range raw {
		m, _ := a.(map[string]any)
		if id, _ := m["app_id"].(string); id != "" {
			got[id] = true
		}
	}
	return got
}

func TestRemoveApp_KeepsEverythingOnDisk(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.cfg.Auth.Enabled = true
	installOwned(t, h, "keepme", "alice")
	bundle := filepath.Join(h.root, "keepme")
	marker := filepath.Join(bundle, "audit.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code, _ := h.do(t, "POST", "/api/apps/keepme/remove", "bob", nil); code == http.StatusOK {
		t.Fatal("another user must not remove alice's app")
	}
	if code, out := h.do(t, "POST", "/api/apps/keepme/remove", "alice", nil); code != http.StatusOK {
		t.Fatalf("remove: %d %v", code, out)
	}

	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("remove must not erase files on disk: %v", err)
	}
	var row models.App
	if err := h.daemon.gdb.First(&row, "app_id = ?", "keepme").Error; err != nil {
		t.Fatalf("remove must keep the app row: %v", err)
	}
	if row.Enabled || row.RemovedAt == nil {
		t.Fatalf("removed app must be disabled and marked, got enabled=%v removed_at=%v", row.Enabled, row.RemovedAt)
	}
	if code, _ := h.do(t, "POST", "/api/apps/keepme/enable", "alice", nil); code != http.StatusConflict {
		t.Fatalf("a removed app cannot be re-enabled, got %d", code)
	}
	if disabledIDs(t, h, "alice")["keepme"] {
		t.Fatal("a removed app must not show among archived apps")
	}
	_, all := h.do(t, "GET", "/api/apps?include_disabled=true", "alice", nil)
	raw, _ := all["apps"].([]any)
	for _, a := range raw {
		if m, _ := a.(map[string]any); m["app_id"] == "keepme" {
			t.Fatal("a removed app must not show even when disabled apps are included")
		}
	}
}

func TestArchiveApp_IsReversibleAndOwnerScoped(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.cfg.Auth.Enabled = true
	installOwned(t, h, "archived", "alice")
	if code, out := h.do(t, "POST", "/api/apps/archived/disable", "alice", nil); code != http.StatusOK {
		t.Fatalf("archive: %d %v", code, out)
	}
	if !disabledIDs(t, h, "alice")["archived"] {
		t.Fatal("the owner must see the archived app")
	}
	if disabledIDs(t, h, "bob")["archived"] {
		t.Fatal("another user must not see alice's archived app")
	}
	if code, out := h.do(t, "POST", "/api/apps/archived/enable", "alice", nil); code != http.StatusOK {
		t.Fatalf("unarchive: %d %v", code, out)
	}
	var row models.App
	if err := h.daemon.gdb.First(&row, "app_id = ?", "archived").Error; err != nil || !row.Enabled || row.RemovedAt != nil {
		t.Fatalf("unarchive must restore the app as it was, got %+v err=%v", row, err)
	}
}

func TestListSessions_HidesMembersOfRetiredChannels(t *testing.T) {
	h := newTeamsTestHarness(t)
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/sessions", h.daemon.listSessions)
	})
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	dir := filepath.Join(t.TempDir(), "team-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	installChannelWithRole(t, h, dir, "1.0.0", "r")
	if err := h.daemon.gdb.Model(&models.App{}).Where("app_id = ?", "team-x").Update("owner_user_id", "alice").Error; err != nil {
		t.Fatal(err)
	}
	sidOf := func(out map[string]any) string {
		if s, _ := out["session_id"].(string); s != "" {
			return s
		}
		if data, ok := out["data"].(map[string]any); ok {
			s, _ := data["session_id"].(string)
			return s
		}
		return ""
	}
	_, ch := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	_, mem := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	_, solo := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	chSid, memSid, soloSid := sidOf(ch), sidOf(mem), sidOf(solo)
	mkSession(t, h.daemon, memSid, "alice", "chat")
	mkSession(t, h.daemon, soloSid, "alice", "chat")
	if err := h.daemon.gdb.AutoMigrate(&models.ChannelMemberSession{}); err != nil {
		t.Fatal(err)
	}
	if err := h.daemon.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: chSid, Handle: "chat", Principal: "alice", MemberApp: "chat", MemberSession: memSid, CreatedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	listed := func() map[string]bool {
		_, out := h.do(t, "GET", "/api/apps/chat/sessions", "alice", nil)
		got := map[string]bool{}
		raw, _ := out["sessions"].([]any)
		for _, s := range raw {
			m, _ := s.(map[string]any)
			if id, _ := m["session_id"].(string); id != "" {
				got[id] = true
			}
		}
		return got
	}
	if got := listed(); !got[memSid] || !got[soloSid] {
		t.Fatalf("live channel: both sessions listed, got %v", got)
	}
	h.do(t, "POST", "/api/apps/team-x/disable", "alice", nil)
	if got := listed(); got[memSid] || !got[soloSid] {
		t.Fatalf("archived channel: member session hidden, own session kept, got %v", got)
	}
	h.do(t, "POST", "/api/apps/team-x/enable", "alice", nil)
	if got := listed(); !got[memSid] {
		t.Fatalf("unarchived channel: member session back, got %v", got)
	}
}

func TestDisabledList_FlagsArchivedChannels(t *testing.T) {
	h := newAppMgrHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	dir := filepath.Join(t.TempDir(), "team-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	installChannelWithRole(t, h, dir, "1.0.0", "r")
	h.do(t, "POST", "/api/apps/team-x/disable", "alice", nil)
	h.do(t, "POST", "/api/apps/chat/disable", "alice", nil)
	code, out := h.do(t, "GET", "/api/apps/disabled", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d", code)
	}
	flags := map[string]any{}
	raw, _ := out["apps"].([]any)
	for _, a := range raw {
		m, _ := a.(map[string]any)
		flags[m["app_id"].(string)] = m["channel"]
	}
	if flags["team-x"] != true || flags["chat"] != false {
		t.Fatalf("archived channel must be flagged, got %v", flags)
	}
}

func TestCreateSession_ThreadOfSharesChannelWorkdirSafely(t *testing.T) {
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	dir := filepath.Join(t.TempDir(), "team-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	installChannelWithRole(t, h, dir, "1.0.0", "r")
	field := func(out map[string]any, k string) string {
		if s, _ := out[k].(string); s != "" {
			return s
		}
		if data, ok := out["data"].(map[string]any); ok {
			s, _ := data[k].(string)
			return s
		}
		return ""
	}
	_, parent := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	parentSid, parentWD := field(parent, "session_id"), field(parent, "workdir")
	if parentSid == "" || parentWD == "" {
		t.Fatalf("parent session: %v", parent)
	}

	code, thread := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{"thread_of": parentSid})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("thread: %d %v", code, thread)
	}
	if got := field(thread, "workdir"); got != parentWD {
		t.Fatalf("thread must share the channel workdir %q, got %q", parentWD, got)
	}
	if code, _ := h.do(t, "POST", "/api/apps/team-x/sessions", "bob", map[string]any{"thread_of": parentSid}); code == http.StatusCreated || code == http.StatusOK {
		t.Fatal("another user must not open a thread on alice's channel session")
	}
	if code, _ := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{"thread_of": parentSid}); code == http.StatusCreated || code == http.StatusOK {
		t.Fatal("a thread must belong to the same channel app")
	}
	_, solo := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	if code, _ := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{"thread_of": field(solo, "session_id")}); code == http.StatusCreated || code == http.StatusOK {
		t.Fatal("threads are only for channel apps")
	}
}
