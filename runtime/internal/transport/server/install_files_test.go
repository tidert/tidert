package server

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
)

var installAppIDPattern = regexp.MustCompile(`(?m)^\s*app_id:\s*"?([\w.-]+)"?`)

// installFiles installs an app bundle given as files, for owner, at
// visibility (production or debug), through the app manager: the same install
// every path goes through.
func installFiles(t *testing.T, d *Daemon, owner, visibility string, files map[string]string) *appmgr.App {
	t.Helper()
	id := installAppIDPattern.FindStringSubmatch(files["app.yaml"])
	if id == nil {
		t.Fatal("installFiles: app.yaml names no app_id")
	}
	dir := filepath.Join(t.TempDir(), id[1])
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app, err := d.appMgr.InstallWithOpts(context.Background(), dir, "", appmgr.InstallOpts{Visibility: visibility, OwnerUserID: owner})
	if err != nil {
		t.Fatalf("install %s for %s: %v", visibility, owner, err)
	}
	return app
}
