//go:build livegithub

// Live end-to-end proof of the source-control path against REAL GitHub, using
// the exact production functions the vcs agent module calls: gitrepo.CloneRepo
// / NativeCheckoutBranch / NativeSync (real HTTPS push with the token) and
// Daemon.githubOpenPR (real POST /pulls). It is tag-gated (`-tags livegithub`)
// and skips unless you provide your own throwaway repo + token in the shell —
// the token never appears in code and is never seen by anyone but your shell:
//
//	FLUXRT_GH_TOKEN=ghp_xxx FLUXRT_GH_REPO=you/throwaway \
//	  go test -tags livegithub ./internal/transport/server/ -run TestLiveGitHubPR -v
//
// It cleans up after itself: it closes the PR it opened and deletes the branch.
package server

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/gitrepo"
)

func TestLiveGitHubPR(t *testing.T) {
	token := os.Getenv("FLUXRT_GH_TOKEN")
	repo := os.Getenv("FLUXRT_GH_REPO") // "owner/name"
	if token == "" || repo == "" {
		t.Skip("set FLUXRT_GH_TOKEN and FLUXRT_GH_REPO (a throwaway repo) to run the live test")
	}
	ctx := context.Background()
	wd := t.TempDir()

	// 1) Real clone of the default branch, authenticated with the token.
	base, _, err := gitrepo.CloneRepo(ctx, wd, "https://github.com/"+repo+".git", "", token, false)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	t.Logf("cloned %s (default branch %q)", repo, base)

	// 2) New feature branch.
	branch := fmt.Sprintf("fluxrt-e2e-%d", time.Now().Unix())
	if err := gitrepo.NativeCheckoutBranch(wd, branch); err != nil {
		t.Fatalf("checkout branch: %v", err)
	}

	// 3) A real change, then a real commit + push over HTTPS.
	stamp := time.Now().Format(time.RFC3339)
	if err := os.WriteFile(wd+"/FLUXRT_E2E.md", []byte("FluxRT Code E2E "+stamp+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head, committed, err := gitrepo.NativeSync(ctx, wd, token, "fluxrt: e2e test commit", "", "", branch)
	if err != nil {
		t.Fatalf("commit+push: %v", err)
	}
	if !committed {
		t.Fatal("expected a commit")
	}
	t.Logf("pushed %s @ %s", branch, head)

	// 4) The REAL production PR call.
	d := &Daemon{}
	url, number, err := d.githubOpenPR(ctx, token, repo, branch, base,
		"FluxRT Code E2E", "Automated end-to-end test — safe to close.")
	if err != nil {
		t.Fatalf("open PR: %v", err)
	}
	if url == "" || number == 0 {
		t.Fatalf("expected a PR url + number, got url=%q number=%d", url, number)
	}
	t.Logf("opened PR #%d: %s", number, url)

	// 5) Cleanup: close the PR and delete the branch so nothing lingers.
	if _, code, err := githubAPI(token, "PATCH", fmt.Sprintf("/repos/%s/pulls/%d", repo, number),
		map[string]any{"state": "closed"}); err != nil || code >= 300 {
		t.Logf("cleanup: could not close PR #%d (code=%d err=%v) — close it manually", number, code, err)
	}
	if _, code, err := githubAPI(token, "DELETE", fmt.Sprintf("/repos/%s/git/refs/heads/%s", repo, branch), nil); err != nil || code >= 300 {
		t.Logf("cleanup: could not delete branch %s (code=%d err=%v) — delete it manually", branch, code, err)
	}
}
