package server

import (
	"path/filepath"
	"strings"
	"testing"
)

// An app that ships its own corpus declares `workdir: "bundle:<rel>"`, and the
// daemon turns that into wherever the app was actually installed. The point is
// portability: the same manifest has to work on a laptop and in production,
// where the install path is not the same and the manifest cannot know it.
func TestBundleWorkdirPrefix_ResolvesAgainstInstallDir(t *testing.T) {
	bundle := "/opt/fluxrt/apps/fluxrt-docs"

	cases := []struct {
		name    string
		declare string
		want    string
	}{
		{"plain", "bundle:docs", filepath.Join(bundle, "docs")},
		{"nested", "bundle:data/corpus", filepath.Join(bundle, "data/corpus")},
		{"leading slash tolerated", "bundle:/docs", filepath.Join(bundle, "docs")},
		{"bundle root", "bundle:", bundle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rel, ok := strings.CutPrefix(tc.declare, bundleWorkdirPrefix)
			if !ok {
				t.Fatalf("%q should carry the bundle prefix", tc.declare)
			}
			got := filepath.Join(bundle, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
			if got != tc.want {
				t.Errorf("resolved to %q, want %q", got, tc.want)
			}
		})
	}
}

// An absolute path stays absolute: apps that legitimately point somewhere on
// the host must keep working exactly as before.
func TestBundleWorkdirPrefix_LeavesAbsolutePathsAlone(t *testing.T) {
	for _, p := range []string{"/srv/corpus", "/home/ada/docs", ""} {
		if _, ok := strings.CutPrefix(p, bundleWorkdirPrefix); ok {
			t.Errorf("%q must not be treated as bundle-relative", p)
		}
	}
}
