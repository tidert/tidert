package workdir

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestNewPolicy_ResolvesASessionFolderOnceAMinute(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	saved := evalSymlinks
	evalSymlinks = func(p string) (string, error) {
		calls.Add(1)
		return saved(p)
	}
	t.Cleanup(func() { evalSymlinks = saved })
	resetRecentCanonical()

	first := NewPolicy(Options{Root: link})
	after := calls.Load()
	for i := 0; i < 20; i++ {
		NewPolicy(Options{Root: link})
	}
	if calls.Load() != after {
		t.Fatalf("each turn resolved the folder again: %d more lookups", calls.Load()-after)
	}
	wantRoot, _ := filepath.EvalSymlinks(real)
	if first.root != wantRoot {
		t.Fatalf("root %q, want the real folder %q", first.root, wantRoot)
	}
}

func TestRecentCanonical_StaysBounded(t *testing.T) {
	resetRecentCanonical()
	base := t.TempDir()
	for i := 0; i < recentCanonicalMax+10; i++ {
		canonicalRecent(filepath.Join(base, "s", string(rune('a'+i%26)), filepath.Base(base), "x", string(rune('0'+i%10)), filepath.Join("n", itoa(i))))
	}
	recentCanonical.mu.Lock()
	n := len(recentCanonical.m)
	recentCanonical.mu.Unlock()
	if n > recentCanonicalMax {
		t.Fatalf("the cache holds %d folders, more than %d", n, recentCanonicalMax)
	}
}

func itoa(i int) string {
	return filepath.Base(filepath.Join("x", string(rune('a'+i%26))+string(rune('a'+(i/26)%26))+string(rune('a'+(i/676)%26))))
}
