package workdir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureManaged_AnswersTheFullyResolvedPath(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "via-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	for _, sid := range []string{"s1", "s2"} {
		dir := filepath.Join(link, sid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			t.Fatal(err)
		}
		if got, want := filepath.Join(canonicalBase(link), sid), canonical(dir); got != want {
			t.Fatalf("%s: %q, full resolution gives %q", sid, got, want)
		}
	}
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(link, "planted")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(filepath.Join(link, "planted")); fi.IsDir() {
		t.Fatal("a planted link must not pass as a plain directory")
	}
}
