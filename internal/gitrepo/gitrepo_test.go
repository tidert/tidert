package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(tb testing.TB, r *Repo, msg string) string {
	tb.Helper()
	if err := r.StageAll(); err != nil {
		tb.Fatalf("StageAll: %v", err)
	}
	sha, err := r.Commit(msg, nil)
	if err != nil {
		tb.Fatalf("Commit: %v", err)
	}
	return sha
}

func TestShadowRepo_TracksAgentChanges(t *testing.T) {
	dir := t.TempDir()
	r, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	created, err := r.EnsureBaseline()
	if err != nil || !created {
		t.Fatalf("baseline: created=%v err=%v", created, err)
	}
	if ch, _ := r.Changes(); len(ch) != 0 {
		t.Fatalf("fresh baseline must be clean, got %+v", ch)
	}

	writeFile(t, dir, "src/app.js", "const a = 1\nconst b = 2\n")
	ch, err := r.Changes()
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0].Path != "src/app.js" || ch[0].Status != "added" {
		t.Fatalf("expected src/app.js added, got %+v", ch)
	}
	diff, ins, del, err := r.FileDiff("src/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if ins != 2 || del != 0 {
		t.Fatalf("numstat ins/del = %d/%d, want 2/0", ins, del)
	}
	if !strings.Contains(diff, "+const a = 1") {
		t.Fatalf("unified diff missing added line:\n%s", diff)
	}

	if sha := commitAll(t, r, "ship"); sha == "" {
		t.Fatalf("commit returned no sha")
	}
	if ch, _ := r.Changes(); len(ch) != 0 {
		t.Fatalf("must be clean after commit, got %+v", ch)
	}

	writeFile(t, dir, "src/app.js", "const a = 1\nconst b = 99\n")
	ch, _ = r.Changes()
	if len(ch) != 1 || ch[0].Status != "modified" {
		t.Fatalf("expected modified, got %+v", ch)
	}
	if _, ins, del, _ = r.FileDiff("src/app.js"); ins != 1 || del != 1 {
		t.Fatalf("edit numstat ins/del = %d/%d, want 1/1", ins, del)
	}

	if err := os.Remove(filepath.Join(dir, "src", "app.js")); err != nil {
		t.Fatal(err)
	}
	ch, _ = r.Changes()
	if len(ch) != 1 || ch[0].Status != "deleted" {
		t.Fatalf("expected deleted, got %+v", ch)
	}
}

func TestRealRepo_OpeningLeavesTheUserRepoAlone(t *testing.T) {
	dir := t.TempDir()

	userRepo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("user PlainInit: %v", err)
	}
	writeFile(t, dir, "user.txt", "hello from the user\n")
	uwt, _ := userRepo.Worktree()
	if _, err := uwt.Add("user.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := uwt.Commit("user baseline", &git.CommitOptions{
		Author: &object.Signature{Name: "user", Email: "user@x", When: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	userHeadBefore, _ := userRepo.Head()

	r, err := Open(dir)
	if err != nil {
		t.Fatalf("shadow open: %v", err)
	}
	if _, err := r.EnsureBaseline(); err != nil {
		t.Fatalf("shadow baseline: %v", err)
	}

	writeFile(t, dir, "agent.js", "agent code\n")
	ch, err := r.Changes()
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0].Path != "agent.js" {
		t.Fatalf("shadow must show only agent.js, got %+v", ch)
	}

	userHeadAfter, err := userRepo.Head()
	if err != nil {
		t.Fatalf("user repo broke: %v", err)
	}
	if userHeadBefore.Hash() != userHeadAfter.Hash() {
		t.Fatalf("user HEAD moved: %s -> %s", userHeadBefore.Hash(), userHeadAfter.Hash())
	}

	if _, err := os.Stat(filepath.Join(dir, ".fluxrt", "git", "HEAD")); err == nil {
		t.Fatal("a workspace with its own .git never gets a second, shadow store")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "HEAD")); err != nil {
		t.Fatalf("user .git was damaged: %v", err)
	}
}
