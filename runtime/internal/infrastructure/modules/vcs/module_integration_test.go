package vcs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/gitrepo"
)

// TestVCS_EndToEnd drives the module the way the runtime does — a context
// carrying the session workdir (PathPolicy) and identity — through the full
// branch → commit → push → open-PR flow against a real local git repo and a
// local bare "origin". Only the GitHub /pulls call is stubbed (via OpenPR);
// everything else is real git.
func TestVCS_EndToEnd(t *testing.T) {
	origin := t.TempDir()
	if _, err := git.PlainInit(origin, true); err != nil {
		t.Fatal(err)
	}
	wd := t.TempDir()
	r, err := git.PlainInit(wd, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt, _ := r.Worktree()
	if _, err := wt.Add("README.md"); err != nil {
		t.Fatal(err)
	}
	sig := &object.Signature{Name: "t", Email: "t@test", When: time.Now()}
	if _, err := wt.Commit("init", &git.CommitOptions{Author: sig}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{origin}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Push(&git.PushOptions{RemoteName: "origin",
		RefSpecs: []gitconfig.RefSpec{"refs/heads/master:refs/heads/master"}}); err != nil {
		t.Fatal(err)
	}

	var prHead, prBase, prTitle, prBody, prFull string
	Setup(Resolvers{
		Token: func(context.Context, string) (string, error) { return "dummy-token", nil },
		RepoLink: func(string) (RepoInfo, bool) {
			return RepoInfo{FullName: "owner/repo", URL: "https://github.com/owner/repo", Branch: "master"}, true
		},
		OpenPR: func(_ context.Context, _, full, head, base, title, body string) (string, int, error) {
			prFull, prHead, prBase, prTitle, prBody = full, head, base, title, body
			return "https://github.com/owner/repo/pull/1", 1, nil
		},
	})

	ctx := workdir.WithPathPolicy(context.Background(), workdir.NewPolicy(workdir.Options{Root: wd}))
	ctx = tool.WithIdentity(ctx, tool.Identity{UserID: "u1", SessionID: "s1"})
	m := New()

	// 1) status — reads workdir from ctx, reports repo + branch.
	res, err := m.status(ctx, nil)
	if err != nil || !res.Success {
		t.Fatalf("status: err=%v success=%v error=%q", err, res.Success, res.Error)
	}
	if mapOf(t, res)["branch"] != "master" {
		t.Fatalf("status branch = %v, want master", mapOf(t, res)["branch"])
	}
	if mapOf(t, res)["repo"] != "owner/repo" {
		t.Fatalf("status repo = %v, want owner/repo", mapOf(t, res)["repo"])
	}

	// 2) create_branch
	res, err = m.createBranch(ctx, json.RawMessage(`{"name":"feature/x"}`))
	if err != nil || !res.Success {
		t.Fatalf("create_branch: err=%v error=%q", err, res.Error)
	}
	if cur, _ := gitrepo.NativeCurrentBranch(wd); cur != "feature/x" {
		t.Fatalf("after create_branch, current = %q, want feature/x", cur)
	}

	// 3) make a change, then commit_push — real commit + push to the bare origin.
	if err := os.WriteFile(filepath.Join(wd, "feature.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = m.commitPush(ctx, json.RawMessage(`{"message":"add feature"}`))
	if err != nil || !res.Success {
		t.Fatalf("commit_push: err=%v error=%q", err, res.Error)
	}
	if mapOf(t, res)["committed"] != true {
		t.Fatalf("commit_push committed = %v, want true", mapOf(t, res)["committed"])
	}
	if mapOf(t, res)["branch"] != "feature/x" {
		t.Fatalf("commit_push branch = %v, want feature/x", mapOf(t, res)["branch"])
	}
	// The branch really landed on origin.
	oRepo, err := git.PlainOpen(origin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oRepo.Reference(plumbing.NewBranchReferenceName("feature/x"), false); err != nil {
		t.Fatalf("feature/x not pushed to origin: %v", err)
	}

	// 4) open_pr — stubbed GitHub call receives the right head/base/title/body.
	res, err = m.openPR(ctx, json.RawMessage(`{"title":"My PR","body":"did stuff"}`))
	if err != nil || !res.Success {
		t.Fatalf("open_pr: err=%v error=%q", err, res.Error)
	}
	if mapOf(t, res)["url"] != "https://github.com/owner/repo/pull/1" {
		t.Fatalf("open_pr url = %v", mapOf(t, res)["url"])
	}
	if prFull != "owner/repo" || prHead != "feature/x" || prBase != "master" || prTitle != "My PR" || prBody != "did stuff" {
		t.Fatalf("OpenPR got full=%q head=%q base=%q title=%q body=%q", prFull, prHead, prBase, prTitle, prBody)
	}
}

func mapOf(t *testing.T, r tool.Result) map[string]any {
	t.Helper()
	m, ok := r.Data.(map[string]any)
	if !ok {
		t.Fatalf("result data is not a map: %#v", r.Data)
	}
	return m
}
