package workdir

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolve_UserWorkdir_UsedAsIs(t *testing.T) {
	uw := t.TempDir()
	got, err := Resolve(Request{Mode: ModeAuto, UserWorkdir: uw, Home: t.TempDir(),
		AppID: "app", UserID: "u", SessionID: "s"})
	if err != nil {
		t.Fatalf("user workdir should resolve: %v", err)
	}
	if got != canonical(uw) {
		t.Errorf("got %q, want %q", got, canonical(uw))
	}
}

func TestResolve_UserWorkdir_Invalid(t *testing.T) {
	if _, err := Resolve(Request{UserWorkdir: "relative/dir", Home: t.TempDir()}); err == nil {
		t.Error("relative user workdir must error")
	}
	f := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(Request{UserWorkdir: f, Home: t.TempDir()}); err == nil {
		t.Error("file-as-workdir must error")
	}
}

func TestResolve_UserWorkdir_MissingIsCreated(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "new", "proj")
	got, err := Resolve(Request{UserWorkdir: missing, Home: t.TempDir()})
	if err != nil {
		t.Fatalf("missing user workdir should be created: %v", err)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Errorf("user workdir must exist as a dir after resolve: got=%q err=%v", got, err)
	}
}

func TestResolve_Required_NoWorkdir_Errors(t *testing.T) {
	_, err := Resolve(Request{Mode: ModeRequired, Home: t.TempDir(),
		AppID: "app", UserID: "u", SessionID: "s"})
	if !errors.Is(err, ErrWorkdirRequired) {
		t.Fatalf("required mode with no workdir must return ErrWorkdirRequired, got %v", err)
	}
}

func TestResolve_Required_WithUserWorkdir_OK(t *testing.T) {
	uw := t.TempDir()
	got, err := Resolve(Request{Mode: ModeRequired, UserWorkdir: uw, Home: t.TempDir()})
	if err != nil {
		t.Fatalf("required + supplied workdir must resolve: %v", err)
	}
	if got != canonical(uw) {
		t.Errorf("got %q, want %q", got, canonical(uw))
	}
}

func TestResolve_Fixed_CreatesAndReturns(t *testing.T) {
	base := t.TempDir()
	fixed := filepath.Join(base, "pinned", "proj")
	got, err := Resolve(Request{Mode: ModeFixed, FixedPath: fixed, Home: t.TempDir()})
	if err != nil {
		t.Fatalf("fixed must resolve: %v", err)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Errorf("fixed workdir should exist as a dir: got=%q err=%v", got, err)
	}
}

func TestResolve_Fixed_EmptyPath_Errors(t *testing.T) {
	if _, err := Resolve(Request{Mode: ModeFixed, Home: t.TempDir()}); err == nil {
		t.Error("fixed mode with empty path must error")
	}
}

func TestResolve_None_ReturnsEmpty(t *testing.T) {
	got, err := Resolve(Request{Mode: ModeNone, Home: t.TempDir(),
		AppID: "app", UserID: "u", SessionID: "s"})
	if err != nil || got != "" {
		t.Errorf("none mode must return empty, got=%q err=%v", got, err)
	}
}

func TestResolve_Auto_CreatesManagedPerSessionDir(t *testing.T) {
	home := t.TempDir()
	got, err := Resolve(Request{Mode: ModeAuto, Home: home,
		AppID: "myapp", UserID: "alice", SessionID: "sess-123"})
	if err != nil {
		t.Fatalf("auto must resolve: %v", err)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Fatalf("managed workdir must exist: got=%q err=%v", got, err)
	}
	wantSuffix := filepath.Join("workdirs", "myapp", "alice", "sess-123")
	if !strings.Contains(got, wantSuffix) {
		t.Errorf("managed path %q must contain %q", got, wantSuffix)
	}
}

func TestResolve_Auto_EmptyMode_DefaultsToManaged(t *testing.T) {
	home := t.TempDir()
	got, err := Resolve(Request{Mode: NormalizeMode(""), Home: home, AppID: "a", UserID: "u", SessionID: "s"})
	if err != nil || got == "" {
		t.Fatalf("empty mode should default to a managed workdir, got=%q err=%v", got, err)
	}
}

func TestResolve_Auto_HostileIdsCannotTraverse(t *testing.T) {
	home := t.TempDir()
	got, err := Resolve(Request{Mode: ModeAuto, Home: home,
		AppID: "../../../etc", UserID: "..", SessionID: "a/b"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	base := canonical(filepath.Join(home, ".fluxrt", "workdirs"))
	if !within(base, got) {
		t.Errorf("hostile ids escaped the workdirs tree: got=%q base=%q", got, base)
	}
}

func TestNormalizeMode(t *testing.T) {
	cases := map[string]Mode{"": ModeAuto, "auto": ModeAuto, "none": ModeNone,
		"fixed": ModeFixed, "required": ModeRequired, "bogus": ModeAuto}
	for in, want := range cases {
		if got := NormalizeMode(in); got != want {
			t.Errorf("NormalizeMode(%q)=%q want %q", in, got, want)
		}
	}
}

func TestResolve_OwnAreaOnly(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".fluxrt", "workdirs")
	own := filepath.Join(root, "chat", "alice", "s1")
	other := filepath.Join(root, "chat", "bob", "s2")
	for _, d := range []string{own, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	escape := filepath.Join(root, "chat", "alice", "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	req := func(p string) Request {
		return Request{Mode: ModeAuto, UserWorkdir: p, AppID: "chat", UserID: "alice", SessionID: "s9", Home: home, OwnAreaOnly: true}
	}

	if got, err := Resolve(req(own)); err != nil || got != canonical(own) {
		t.Fatalf("own workdir must be accepted, got %q %v", got, err)
	}
	fresh := filepath.Join(root, "docs", "alice", "s3", "project")
	if _, err := Resolve(req(fresh)); err != nil {
		t.Fatalf("a new folder inside the caller's own area must be accepted: %v", err)
	}
	for name, p := range map[string]string{
		"another user":        other,
		"the user root":       filepath.Join(root, "chat", "alice"),
		"outside the area":    outside,
		"host path":           "/etc",
		"dot-dot escape":      filepath.Join(own, "..", "..", "bob", "s2"),
		"symlink out of area": filepath.Join(escape, "x"),
	} {
		if _, err := Resolve(req(p)); !errors.Is(err, ErrWorkdirOutsideUserArea) {
			t.Fatalf("%s must be refused, got %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "x")); !os.IsNotExist(err) {
		t.Fatalf("a refused path must never be created, stat err=%v", err)
	}

	open := Request{Mode: ModeAuto, UserWorkdir: outside, AppID: "chat", UserID: "alice", SessionID: "s9", Home: home}
	if got, err := Resolve(open); err != nil || got != canonical(outside) {
		t.Fatalf("without the cloud guard a local path stays allowed, got %q %v", got, err)
	}
}

func TestResolve_Shared_OneFolderForEveryConversation(t *testing.T) {
	home := t.TempDir()
	req := func(sid string) Request {
		return Request{Mode: ModeAuto, Home: home, AppID: "team", UserID: "alice", SessionID: sid, Shared: true}
	}
	a, err := Resolve(req("s1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Resolve(req("s2"))
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("shared folder must not depend on the conversation: %q vs %q", a, b)
	}
	if !HasSharedFolder(req("s3")) {
		t.Fatal("the shared folder must be remembered")
	}
	bob, err := Resolve(Request{Mode: ModeAuto, Home: home, AppID: "team", UserID: "bob", SessionID: "s1", Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if bob == a {
		t.Fatal("each user must get their own shared folder")
	}
}

func TestResolve_Shared_AdoptsAnExistingFolderWithoutMovingIt(t *testing.T) {
	home := t.TempDir()
	old, err := Resolve(Request{Mode: ModeAuto, Home: home, AppID: "team", UserID: "alice", SessionID: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "hello.py"), []byte("print(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(Request{Mode: ModeAuto, Home: home, AppID: "team", UserID: "alice", SessionID: "new", Shared: true, AdoptFrom: old})
	if err != nil {
		t.Fatal(err)
	}
	if got != old {
		t.Fatalf("the channel must keep working in its existing folder %q, got %q", old, got)
	}
	if _, err := os.Stat(filepath.Join(got, "hello.py")); err != nil {
		t.Fatalf("existing files must stay in place: %v", err)
	}
}

func TestResolve_Shared_RefusesToAdoptAFolderOutsideItsArea(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	got, err := Resolve(Request{Mode: ModeAuto, Home: home, AppID: "team", UserID: "alice", SessionID: "s", Shared: true, AdoptFrom: outside})
	if err != nil {
		t.Fatal(err)
	}
	if got == canonical(outside) || !strings.HasSuffix(got, filepath.Join("team", "alice", "files")) {
		t.Fatalf("adoption must stay inside the user's own area, got %q", got)
	}
}
