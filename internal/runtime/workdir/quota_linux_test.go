//go:build linux

package workdir

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func quotaHome(t *testing.T) string {
	t.Helper()
	root := os.Getenv("WORKDIR_QUOTA_TEST_ROOT")
	if root == "" {
		t.Skip("set WORKDIR_QUOTA_TEST_ROOT to a folder on an XFS filesystem mounted with prjquota")
	}
	home, err := os.MkdirTemp(root, "quota-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv(QuotaEnv, "1")
	return home
}

func TestQuota_EachUserSpaceGetsItsOwnProjectAndEverythingInsideCounts(t *testing.T) {
	home := quotaHome(t)
	a1, err := Resolve(Request{AppID: "app", UserID: "alice", SessionID: "s1", Home: home})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := Resolve(Request{AppID: "app", UserID: "alice", SessionID: "s2", Home: home})
	if err != nil {
		t.Fatal(err)
	}
	b1, err := Resolve(Request{AppID: "app", UserID: "bob", SessionID: "s1", Home: home})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(a1, "deep", "er"), 0o755)
	os.WriteFile(filepath.Join(a1, "deep", "er", "f.txt"), []byte("x"), 0o644)
	idA, inh, err := projectOf(filepath.Dir(a1))
	if err != nil || idA == 0 || !inh {
		t.Fatalf("alice's space is tagged and passes its tag down: id=%d inherit=%v err=%v", idA, inh, err)
	}
	for _, p := range []string{a1, a2, filepath.Join(a1, "deep", "er")} {
		if id, _, _ := projectOf(p); id != idA {
			t.Fatalf("every conversation and folder of alice counts in the same quota: %s has %d, want %d", p, id, idA)
		}
	}
	fd, _, err := openNoFollow(filepath.Join(a1, "deep", "er", "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	fa, _ := getXattr(fd)
	syscall.Close(fd)
	if fa.projid != idA {
		t.Fatalf("a new file counts in alice's quota: %d want %d", fa.projid, idA)
	}
	if idB, _, _ := projectOf(filepath.Dir(b1)); idB == 0 || idB == idA {
		t.Fatalf("bob has his own quota: alice=%d bob=%d", idA, idB)
	}
}

func TestQuota_AnExistingSpaceIsTaggedWithAllItsFiles(t *testing.T) {
	home := quotaHome(t)
	old := filepath.Join(home, ".fluxrt", "workdirs", "app", "carol", "s-old", "sub")
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "kept.txt"), []byte("before quotas"), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(old, "link"))
	if _, err := Resolve(Request{AppID: "app", UserID: "carol", SessionID: "s-new", Home: home}); err != nil {
		t.Fatal(err)
	}
	id, _, _ := projectOf(filepath.Join(home, ".fluxrt", "workdirs", "app", "carol"))
	fd, _, err := openNoFollow(filepath.Join(old, "kept.txt"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := getXattr(fd)
	syscall.Close(fd)
	if id == 0 || a.projid != id {
		t.Fatalf("files written before quotas existed count too: file=%d space=%d", a.projid, id)
	}
}

func TestQuota_WritingPastTheLimitFailsClearly(t *testing.T) {
	home := quotaHome(t)
	if os.Getenv("WORKDIR_QUOTA_LIMIT_MB") == "" {
		t.Skip("set WORKDIR_QUOTA_LIMIT_MB to the default project limit of the test filesystem")
	}
	dir, err := Resolve(Request{AppID: "app", UserID: "dave", SessionID: "s1", Home: home})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "big"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	chunk := make([]byte, 1<<20)
	var werr error
	for i := 0; i < 1<<14 && werr == nil; i++ {
		_, werr = f.Write(chunk)
		if werr == nil {
			werr = f.Sync()
		}
	}
	if !errors.Is(werr, syscall.EDQUOT) && (werr == nil || !strings.Contains(werr.Error(), "quota")) {
		t.Fatalf("the write past the quota fails with 'disk quota exceeded', got %v", werr)
	}
}
