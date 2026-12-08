// Package archtest checks the dependency rules of the hexagonal layout.
package archtest

import (
	"bufio"
	"flag"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath    = "github.com/fluxrt/fluxrt/runtime/"
	harnessModule = modulePath + "harness"
)

// forbidden lists, per layer, the layers and libraries its packages must not import.
// No core layer may import the default harness.
var forbidden = map[string][]string{
	"domain":         {"application", "infrastructure", "transport", "platform", "harness", "gorm.io/"},
	"platform":       {"domain", "application", "infrastructure", "transport", "harness"},
	"application":    {"infrastructure", "transport", "harness", "gorm.io/"},
	"infrastructure": {"transport", "harness"},
	"transport":      {"harness"},
}

var update = flag.Bool("update", false, "rewrite known_violations.txt from the current code")

const (
	// layout.txt maps each package not yet moved to its place in the layout. A move PR
	// moves packages and removes their lines; the test classifies the rest by it.
	layoutFile = "layout.txt"
	// known_violations.txt is a ratchet: a new violation fails, and so does a fixed one
	// until its line is removed.
	knownFile = "known_violations.txt"
)

func readPairs(t *testing.T, name string) map[string]string {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) == 2 {
			out[fields[0]] = fields[1]
		}
	}
	return out
}

// layerOf returns the layer of a package given by its path inside the runtime module,
// or "" for a package outside the layout (pkg/, cmd/, a third-party library).
func layerOf(pkg string, layout map[string]string) string {
	if to, ok := layout[pkg]; ok {
		pkg = to
	}
	if pkg == "harness" || strings.HasPrefix(pkg, "harness/") {
		return "harness"
	}
	parts := strings.SplitN(pkg, "/", 3)
	if len(parts) >= 2 && parts[0] == "internal" {
		if _, ok := forbidden[parts[1]]; ok {
			return parts[1]
		}
	}
	return ""
}

func TestLayerRules(t *testing.T) {
	layout := readPairs(t, layoutFile)
	got := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "archtest") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		pkg := "internal/" + filepath.ToSlash(filepath.Dir(strings.TrimPrefix(path, "../")))
		layer := layerOf(pkg, layout)
		if layer == "" || layer == "harness" {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			target := p
			switch {
			case p == harnessModule || strings.HasPrefix(p, harnessModule+"/"):
				target = "harness"
			case strings.HasPrefix(p, modulePath):
				target = layerOf(strings.TrimPrefix(p, modulePath), layout)
			}
			for _, bad := range forbidden[layer] {
				if target == bad || (strings.HasSuffix(bad, "/") && strings.HasPrefix(target, bad)) {
					got[pkg+" -> "+p] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if *update {
		lines := make([]string, 0, len(got))
		for l := range got {
			lines = append(lines, l)
		}
		sort.Strings(lines)
		if err := os.WriteFile(knownFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	raw, err := os.ReadFile(knownFile)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l != "" {
			known[l] = true
		}
	}
	for l := range got {
		if !known[l] {
			t.Errorf("new layer violation: %s", l)
		}
	}
	for l := range known {
		if !got[l] {
			t.Errorf("violation fixed, remove it from %s: %s", knownFile, l)
		}
	}
}

// TestLayoutIsCurrent fails when layout.txt names a package that no longer exists, so a
// move PR cannot leave a stale line behind.
func TestLayoutIsCurrent(t *testing.T) {
	for from := range readPairs(t, layoutFile) {
		if _, err := os.Stat(filepath.Join("..", strings.TrimPrefix(from, "internal/"))); err != nil {
			t.Errorf("%s: %s no longer exists; remove its line", layoutFile, from)
		}
	}
}
