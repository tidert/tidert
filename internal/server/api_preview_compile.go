package server

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

const previewCompileTimeout = 120 * time.Second

// postPreviewCompile runs the app-declared build command (runtime.preview_compile,
// e.g. `tectonic main.tex`) in the session workdir, so the SDK `useCompile()`
// primitive can rebuild the current document without spending an agent turn.
//
// The command comes from the app manifest (author-defined, same trust as the
// agent's bash) — never from the request. Auth: the preview iframe carries the
// per-session preview token (`?t=`), so we accept that OR a signed-in caller,
// like the other preview endpoints. The existing preview watcher shows the
// fresh output.
func (d *Daemon) postPreviewCompile(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sessionID := sessionIDParam(r)

	// Accept the preview token (the SDK iframe's auth) OR a signed-in, app-
	// visible caller.
	if !d.checkPreviewToken(appID, sessionID, r.URL.Query().Get("t")) {
		if !d.appVisibleGate(w, r, appID) {
			return
		}
		uid := userIDOf(r.Context())
		if d.cfg != nil && d.cfg.Auth.Enabled && (uid == "" || uid == "anonymous") {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
	}

	cmdStr := d.previewCompileCommand(r.Context(), appID)
	if cmdStr == "" {
		writeError(w, http.StatusBadRequest, "no_compile", "this app declares no preview_compile command")
		return
	}
	wd := d.previewWorkdir(sessionID)
	if wd == "" {
		writeError(w, http.StatusNotFound, "no_workspace", "session has no workdir yet")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), previewCompileTimeout)
	defer cancel()

	shell, flag := "/bin/sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}
	cmd := exec.CommandContext(ctx, shell, flag, cmdStr)
	cmd.Dir = wd
	// Put the app's provisioned requirements (tectonic, …) on PATH, exactly like
	// the agent's bash sees them.
	env := os.Environ()
	if d.provisioner != nil {
		if bin := strings.TrimSpace(d.provisioner.BinDir()); bin != "" {
			env = append(env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
	}
	cmd.Env = env

	out, runErr := cmd.CombinedOutput()
	log := string(out)
	if len(log) > 6000 {
		log = "…" + log[len(log)-6000:]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        runErr == nil,
		"log":       log,
		"timed_out": ctx.Err() == context.DeadlineExceeded,
	})
}

// previewCompileCommand reads the app-declared build command
// (runtime.preview_compile) from the manifest, or "" when none is declared.
func (d *Daemon) previewCompileCommand(ctx context.Context, appID string) string {
	if d.appMgr == nil {
		return ""
	}
	def, err := d.appMgr.GetManifest(ctx, appID)
	if err != nil || def == nil || def.Runtime == nil {
		return ""
	}
	return strings.TrimSpace(def.Runtime.PreviewCompile)
}
