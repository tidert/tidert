package compiler_test

import (
	"os"
	"testing"
)

// Compiles YAML from the web builder's from-zero TideRT Code simulation.
// Driven by app-surfaces.selftest.ts via BUILDER_FROM_ZERO_DIR (app bundle dir).
func TestBuilderFromZeroCompileHonest(t *testing.T) {
	dir := os.Getenv("BUILDER_FROM_ZERO_DIR")
	if dir == "" {
		t.Skip("BUILDER_FROM_ZERO_DIR not set")
	}
	c := newCompilerForFixtures(t)
	res, err := c.Compile(dir)
	if err != nil {
		t.Fatalf("Compile(%s): %v", dir, err)
	}
	if !res.OK() {
		t.Fatalf("from-zero scaffold errors:\n%s", formatDiags(res.Diagnostics))
	}
}
