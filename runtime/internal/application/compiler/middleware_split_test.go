package compiler_test

import (
	"sort"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/application/core/middleware"
)

func TestMiddlewareNamesSplitCleanly(t *testing.T) {
	cat := catalog.Empty()
	known := map[string]bool{}
	for _, n := range cat.MiddlewareNames() {
		known[n] = true
	}
	declared := map[string]bool{}
	for _, n := range middleware.AppNames() {
		declared[n] = true
	}
	for _, n := range middleware.ToolCallNames {
		if declared[n] {
			t.Errorf("%q is declared both app-level and tool-call", n)
		}
		declared[n] = true
	}
	var missing, extra []string
	for n := range known {
		if !declared[n] {
			missing = append(missing, n)
		}
	}
	for n := range declared {
		if !known[n] {
			extra = append(extra, n)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("the catalog knows %v but neither list declares them: the builder would never offer them", missing)
	}
	if len(extra) > 0 {
		t.Errorf("%v are declared but the catalog refuses them: offering them produces an app that does not compile", extra)
	}
}
