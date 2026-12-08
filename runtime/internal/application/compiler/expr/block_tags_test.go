package expr

import "testing"

func TestResolve_RuntimeBlocksPassThroughUntouched(t *testing.T) {
	e := NewEngine()
	in := "{{#if company.website}}Site : {{company.website}}{{else}}Pas de site{{/if}}"
	got, err := e.ResolveStringIn(in, "system_prompt")
	if err != nil || got != in {
		t.Fatalf("a runtime block is left for the engine: %q %v", got, err)
	}
	if _, err := e.ResolveStringIn("{{#if nope.x}}y{{/if}}", "system_prompt"); err == nil {
		t.Fatal("a block on a namespace nobody resolves is still an error")
	}
}
