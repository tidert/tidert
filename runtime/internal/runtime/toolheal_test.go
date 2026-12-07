package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func globSpec() *tool.Spec {
	return &tool.Spec{
		Name: "glob",
		Params: []tool.ParamSpec{
			{Name: "pattern", Type: "string", Required: true},
			{Name: "type", Type: "string"},
			{Name: "max_results", Type: "integer"},
		},
	}
}

func TestHealToolArgs_ToolNameAlias(t *testing.T) {
	args := map[string]any{"glob": "**/*.go"}
	if !healToolArgs(globSpec(), "filesystem.glob", args) {
		t.Fatal("expected heal to fire")
	}
	if args["pattern"] != "**/*.go" {
		t.Fatalf("pattern not healed from tool-name key: %v", args)
	}
	if _, ok := args["glob"]; ok {
		t.Fatalf("misused alias key should be removed: %v", args)
	}
}

func TestHealToolArgs_NeverOverwritesProvided(t *testing.T) {
	args := map[string]any{"pattern": "*.ts", "glob": "**/*"}
	healToolArgs(globSpec(), "filesystem.glob", args)
	if args["pattern"] != "*.ts" {
		t.Fatalf("a supplied required value must win, got %v", args)
	}
}

func TestHealToolArgs_OneUnambiguousStray(t *testing.T) {

	args := map[string]any{"query": "*.md"}
	if !healToolArgs(globSpec(), "filesystem.glob", args) {
		t.Fatal("expected one-stray heal to fire")
	}
	if args["pattern"] != "*.md" {
		t.Fatalf("pattern not healed from the lone stray key: %v", args)
	}
}

func TestHealToolArgs_AmbiguousStrayLeftAlone(t *testing.T) {

	args := map[string]any{"a": "x", "b": "y"}
	if healToolArgs(globSpec(), "filesystem.glob", args) {
		t.Fatalf("ambiguous strays must NOT be remapped: %v", args)
	}
	if _, ok := args["pattern"]; ok {
		t.Fatalf("pattern must stay missing under ambiguity: %v", args)
	}
}

func TestHealToolArgs_EmptyStillEmpty(t *testing.T) {

	args := map[string]any{}
	if healToolArgs(globSpec(), "filesystem.glob", args) {
		t.Fatal("empty call must not be healed into anything")
	}
}

func TestHealToolArgs_NonStringRequiredUntouched(t *testing.T) {
	spec := &tool.Spec{Name: "x", Params: []tool.ParamSpec{{Name: "count", Type: "integer", Required: true}}}
	args := map[string]any{"x": "5"}
	if healToolArgs(spec, "mod.x", args) {
		t.Fatalf("non-string required params must not be string-healed: %v", args)
	}
}
