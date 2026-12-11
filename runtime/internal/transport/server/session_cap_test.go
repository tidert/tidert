package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func writeSessionMeta(t *testing.T, root, sid, appID, userID string, preview string) {
	t.Helper()
	dir := sessionstore.Paths{Root: root}.SessionDir(sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := sessionstore.Meta{
		SessionID: sid,
		AppID:     appID,
		UserID:    userID,
		Preview:   preview,
	}
	b, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func capDaemon(t *testing.T, root string) *Daemon {
	t.Helper()
	return &Daemon{
		sessionPaths: sessionstore.Paths{Root: root},
		logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func appWithCap(n int) *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Definition: &schema.AppDefinition{
			Runtime: &schema.RuntimeBlock{MaxSessionsPerUser: n},
		},
	}
}

func TestSessionCap_UnsetAllowsAny(t *testing.T) {
	root := t.TempDir()
	for _, sid := range []string{"s1", "s2", "s3"} {
		writeSessionMeta(t, root, sid, "demo", "alice", "hi")
	}
	d := capDaemon(t, root)

	if over, _ := d.overSessionCap(appWithCap(0), "demo", "alice"); over {
		t.Error("cap 0 means unlimited: must not block")
	}
	if over, _ := d.overSessionCap(nil, "demo", "alice"); over {
		t.Error("a nil app must not block session creation")
	}
}

func TestSessionCap_BlocksAtLimit(t *testing.T) {
	root := t.TempDir()
	writeSessionMeta(t, root, "s1", "demo", "alice", "hi")
	writeSessionMeta(t, root, "s2", "demo", "alice", "hi")
	d := capDaemon(t, root)

	if over, _ := d.overSessionCap(appWithCap(3), "demo", "alice"); over {
		t.Error("2 open sessions under a cap of 3 must be allowed")
	}
	over, limit := d.overSessionCap(appWithCap(2), "demo", "alice")
	if !over {
		t.Fatal("2 open sessions at a cap of 2 must block")
	}
	if limit != 2 {
		t.Errorf("reported cap = %d, want 2", limit)
	}
}

func TestSessionCap_IsPerUserAndPerApp(t *testing.T) {
	root := t.TempDir()
	writeSessionMeta(t, root, "a1", "demo", "alice", "hi")
	writeSessionMeta(t, root, "a2", "demo", "alice", "hi")
	writeSessionMeta(t, root, "b1", "demo", "bob", "hi")
	writeSessionMeta(t, root, "o1", "other", "alice", "hi")
	d := capDaemon(t, root)

	if over, _ := d.overSessionCap(appWithCap(2), "demo", "bob"); over {
		t.Error("bob has 1 session in demo: another user's sessions must not count")
	}
	if over, _ := d.overSessionCap(appWithCap(2), "other", "alice"); over {
		t.Error("alice has 1 session in other: another app's sessions must not count")
	}
	if over, _ := d.overSessionCap(appWithCap(2), "demo", "alice"); !over {
		t.Error("alice has 2 sessions in demo and the cap is 2: must block")
	}
}

func TestSessionCap_UnreadableRootDoesNotLockOut(t *testing.T) {
	d := capDaemon(t, filepath.Join(t.TempDir(), "missing"))
	if over, _ := d.overSessionCap(appWithCap(1), "demo", "alice"); over {
		t.Error("a session store we cannot read must fail open, never lock the user out")
	}
}
