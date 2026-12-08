package compiler_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCoreApps_EveryBuiltinAndExampleCompilesClean(t *testing.T) {
	var dirs []string
	for _, pattern := range []string{"../appmgr/builtins/*/app.yaml", "../../../examples/*/app.yaml", "../../../examples/*/*/app.yaml"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			dirs = append(dirs, filepath.Dir(f))
		}
	}
	if len(dirs) < 3 {
		t.Fatalf("expected the core builtins and examples, found %v", dirs)
	}
	c := newCompilerForFixtures(t)
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(abs, "app.yaml")); err != nil {
			t.Fatal(err)
		}
		res, err := c.Compile(abs)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		for _, d := range res.Diagnostics.Errors() {
			t.Errorf("%s: %s %s: %s", dir, d.Code, d.Pos, d.Message)
		}
	}
}
