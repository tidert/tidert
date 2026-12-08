package provision

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// A tool that installs but cannot be run is not installed. On Windows the shell
// resolves a bare "tectonic" through PATHEXT, so publishing it without an
// extension put the binary in bin/ and left every command unable to find it.

func TestLinkName_WindowsCarriesTheExtension(t *testing.T) {
	cases := []struct {
		name, exe, goos, want string
	}{
		{"tectonic", "/tools/tectonic/tectonic.exe", "windows", "tectonic.exe"},
		{"tectonic", "/tools/tectonic/tectonic", "windows", "tectonic.exe"},
		{"tectonic.exe", "/tools/tectonic/tectonic.exe", "windows", "tectonic.exe"},
		{"tectonic", "/tools/tectonic/tectonic", "linux", "tectonic"},
		{"tectonic", "/tools/tectonic/tectonic", "darwin", "tectonic"},
	}
	for _, c := range cases {
		if got := linkName(c.name, c.exe, c.goos); got != c.want {
			t.Errorf("linkName(%q, %q, %q) = %q, want %q", c.name, c.exe, c.goos, got, c.want)
		}
	}
}

// The LaTeX app is unusable without its engine, and the daemon can only fetch
// what the app declares for the platform it is running on. Windows was missing,
// so the agent found an empty tools directory and had to install by hand.
func TestLatexDeclaresEveryDesktopPlatform(t *testing.T) {
	path := filepath.Join("..", "..", "..", "apps", "latex", "app.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("latex builtin not readable here: %v", err)
	}
	var doc struct {
		Requirements []struct {
			ID        string                    `yaml:"id"`
			Platforms map[string]map[string]any `yaml:"platforms"`
		} `yaml:"requirements"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse app.yaml: %v", err)
	}

	// biber is deliberately Linux-only (upstream publishes no other binary).
	needed := map[string]bool{"tectonic": true, "texlab": true}
	seen := map[string]bool{}
	for _, r := range doc.Requirements {
		if !needed[r.ID] {
			continue
		}
		seen[r.ID] = true
		for _, p := range []string{"linux/amd64", "darwin/arm64", "darwin/amd64", "windows/amd64"} {
			art, ok := r.Platforms[p]
			if !ok {
				t.Errorf("%s declares no artifact for %s", r.ID, p)
				continue
			}
			if s, _ := art["sha256"].(string); s == "" {
				t.Errorf("%s/%s has no sha256, so it will be refused as unverified", r.ID, p)
			}
		}
	}
	for id := range needed {
		if !seen[id] {
			t.Errorf("requirement %q vanished from the latex app", id)
		}
	}
}
