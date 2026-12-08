package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/dispatch"
)

func TestShellAuthorship_FilesACommandWritesAreSignedByTheAgent(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	wd := t.TempDir()
	if _, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: "member-sess", AppID: "fluxrt-code", UserID: "alice",
		Meta: &sessionstore.MetaPayload{Workdir: wd},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && d.previewWorkdir("member-sess") == ""; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	old := time.Now().Add(-time.Hour)
	mustWrite(t, filepath.Join(wd, "Notes/old.md"), "old")
	_ = os.Chtimes(filepath.Join(wd, "Notes/old.md"), old, old)
	start := time.Now()
	mustWrite(t, filepath.Join(wd, "Projets/Site/Code/index.html"), "<h1>")
	mustWrite(t, filepath.Join(wd, "Projets/Site/Code/node_modules/x/index.js"), "x")
	mustWrite(t, filepath.Join(wd, "Rapport.md"), "by someone else")
	recordAuthors(wd, userAuthor("alice"), "Rapport.md")

	ctx := dispatch.WithCallStart(context.Background(), start)
	d.afterToolSuccess(ctx, runtime.ToolInvocation{SessionID: "member-sess"}, "bash", "run")

	recs := readAuthors(wd)
	if a := recs["Projets/Site/Code/index.html"].CreatedBy; a == nil || a.Type != "agent" || a.Handle != "code" {
		t.Fatalf("a file the command wrote is signed by the agent: %+v", recs)
	}
	if _, ok := recs["Notes/old.md"]; ok {
		t.Fatal("a file the command did not touch keeps no author")
	}
	if _, ok := recs["Projets/Site/Code/node_modules/x/index.js"]; ok {
		t.Fatal("installed dependencies are never signed")
	}
	if a := recs["Rapport.md"].ModifiedBy; a == nil || a.Type != "user" {
		t.Fatal("a file someone else saved during the command keeps its author")
	}
}
