package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var fluxrtHost = regexp.MustCompile(`"[a-z]+://([a-z0-9-]+\.)*fluxrt\.(ai|app|dev)[/"]`)

func TestNoCodeTalksToFluxRTsServersByDefault(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", "docs-site":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for i, line := range strings.Split(string(b), "\n") {
			if fluxrtHost.MatchString(line) {
				rel, _ := filepath.Rel(root, p)
				found = append(found, rel+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if len(found) > 0 {
		t.Fatalf("code names a FluxRT server; read it from configuration instead:\n%s", strings.Join(found, "\n"))
	}
}
