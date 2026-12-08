package schema_test

import (
	"encoding/json"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestRuntimeBlock_ModesOrderSurvivesJSON(t *testing.T) {
	in := &schema.RuntimeBlock{
		Modes: map[string]schema.ModeDef{
			"plan":  {Label: "Plan"},
			"build": {Label: "Build"},
		},
		ModesOrder:  []string{"plan", "build"},
		DefaultMode: "plan",
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var out schema.RuntimeBlock
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(out.ModesOrder) != 2 || out.ModesOrder[0] != "plan" || out.ModesOrder[1] != "build" {
		t.Fatalf("ModesOrder lost in the round-trip: got %v, want [plan build]", out.ModesOrder)
	}
	if out.DefaultMode != "plan" {
		t.Errorf("DefaultMode = %q, want plan", out.DefaultMode)
	}
}

func TestRuntimeBlock_ModesOrderNotAuthorableInYAML(t *testing.T) {
	raw, err := json.Marshal(&schema.RuntimeBlock{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := string(raw); got != "{}" {
		t.Errorf("empty runtime block should marshal to {}, got %s", got)
	}
}
