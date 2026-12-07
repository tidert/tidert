package gitrepo

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestNativeCheckoutBranch(t *testing.T) {
	dir := t.TempDir()
	r, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt, _ := r.Worktree()
	if _, err := wt.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	sig := &object.Signature{Name: "t", Email: "t@test", When: time.Now()}
	if _, err := wt.Commit("first", &git.CommitOptions{Author: sig}); err != nil {
		t.Fatal(err)
	}

	base, err := NativeCurrentBranch(dir)
	if err != nil || base == "" {
		t.Fatalf("NativeCurrentBranch base = %q, err=%v; want non-empty", base, err)
	}

	if err := NativeCheckoutBranch(dir, "feature/x"); err != nil {
		t.Fatalf("create branch: %v", err)
	}
	if cur, _ := NativeCurrentBranch(dir); cur != "feature/x" {
		t.Fatalf("current branch = %q, want feature/x", cur)
	}

	// Idempotent: checking out the current branch is a no-op.
	if err := NativeCheckoutBranch(dir, "feature/x"); err != nil {
		t.Fatalf("re-checkout same branch: %v", err)
	}

	// Switch back to the existing base branch (no Create).
	if err := NativeCheckoutBranch(dir, base); err != nil {
		t.Fatalf("switch back to base: %v", err)
	}
	if cur, _ := NativeCurrentBranch(dir); cur != base {
		t.Fatalf("current branch = %q, want %q", cur, base)
	}

	if err := NativeCheckoutBranch(dir, ""); err == nil {
		t.Fatal("expected error for empty branch name")
	}
}
