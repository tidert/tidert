package gitrepo

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/brand"
)

// RunGit runs the real git CLI against workdir/.git ONLY, with the workdir as
// the work tree. GIT_DIR/GIT_WORK_TREE are pinned so git can never discover or
// touch the daemon's internal shadow store (.fluxrt/git) — that stays the
// private baseline for the change/diff view. `.fluxrt/` is also kept in the
// repo's exclude so `git add -A` never stages it.
//
// When a token is supplied it is injected per-invocation, scoped to github.com,
// for authenticated remote operations (push/pull/fetch/ls-remote). The token is
// never written to disk (no credential helper, no URL rewrite) and never
// returned in output.
func RunGit(ctx context.Context, workdir, token string, args []string) (string, error) {
	gitDir := filepath.Join(workdir, ".git")
	ensureExclude(gitDir)

	full := make([]string, 0, len(args)+2)
	if token != "" {
		hdr := "AUTHORIZATION: basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
		// Scoped to github.com so the credential never leaks to another host
		// (e.g. a submodule remote).
		full = append(full, "-c", "http.https://github.com/.extraheader="+hdr)
	}
	full = append(full, args...)

	authorName, authorEmail := brand.GitAuthor()
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = workdir
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+gitDir,
		"GIT_WORK_TREE="+workdir,
		"GIT_TERMINAL_PROMPT=0", // never hang waiting on an interactive prompt
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME="+authorName, "GIT_AUTHOR_EMAIL="+authorEmail,
		"GIT_COMMITTER_NAME="+authorName, "GIT_COMMITTER_EMAIL="+authorEmail,
	)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := buf.String()
	if err != nil {
		if out == "" {
			return out, fmt.Errorf("git %v: %w", args, err)
		}
		return out, fmt.Errorf("git exited with error: %s", out)
	}
	return out, nil
}
