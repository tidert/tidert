package gitrepo

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// nativeRepoWithLocalCommit builds a standard on-disk git repo (dir/.git) with
// one commit and NO remote — exactly the state of a workspace the user
// committed to before connecting GitHub. This is what the native git flow
// (NativeOrigin / NativeSync / InitRepo) operates on.
func nativeRepoWithLocalCommit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("PlainInit: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("bonjour\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatalf("Worktree: %v", err)
	}
	if _, err := wt.Add("hello.txt"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := wt.Commit("local work before connecting github", &git.CommitOptions{
		Author: &object.Signature{Name: "Dev", Email: "dev@example.com", When: time.Now()},
	}); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return dir
}

// A workspace committed locally BEFORE connecting GitHub has a .git but no
// "origin" remote. InitRepo refuses such a repo, which used to leave it with no
// remote — so the local commits could never push. NativeSetOrigin attaches the
// remote to the existing repo, which is what unblocks the push.
func TestNativeSetOrigin_AttachesToRepoWithLocalCommits(t *testing.T) {
	dir := nativeRepoWithLocalCommit(t)

	if !HasGitRepo(dir) {
		t.Fatal("workspace with local commits must report HasGitRepo=true")
	}
	if o := NativeOrigin(dir); o != "" {
		t.Fatalf("expected no origin before connecting, got %q", o)
	}

	const url = "https://github.com/acme/widget.git"
	if err := NativeSetOrigin(dir, url); err != nil {
		t.Fatalf("NativeSetOrigin: %v", err)
	}
	if o := NativeOrigin(dir); o != url {
		t.Fatalf("origin = %q, want %q", o, url)
	}

	// Idempotent: same URL again is a no-op, not an error.
	if err := NativeSetOrigin(dir, url); err != nil {
		t.Fatalf("NativeSetOrigin (repeat): %v", err)
	}
	if o := NativeOrigin(dir); o != url {
		t.Fatalf("origin after repeat = %q, want %q", o, url)
	}

	// A different URL replaces the old one.
	const url2 = "https://github.com/acme/widget-2.git"
	if err := NativeSetOrigin(dir, url2); err != nil {
		t.Fatalf("NativeSetOrigin (update): %v", err)
	}
	if o := NativeOrigin(dir); o != url2 {
		t.Fatalf("origin after update = %q, want %q", o, url2)
	}
}
