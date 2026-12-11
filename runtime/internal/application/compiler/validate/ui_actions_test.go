package validate

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func runUIActions(ui *schema.UIBlock) *diagnostic.Bag {
	bag := diagnostic.NewBag()
	def := &schema.AppDefinition{UI: ui}
	CheckUIActions("app.yaml", def, bag)
	return bag
}

func TestCheckUIActions_Valid(t *testing.T) {
	bag := runUIActions(&schema.UIBlock{
		Widgets: &schema.WidgetsConfig{
			Inline: map[string]map[string]any{"search_card": {"type": "card"}},
		},
		ToolRenderers: &schema.ToolRenderersConfig{
			Enabled: true,
			ByName:  map[string]schema.ToolRendererEntry{"web.search": {Ref: "search_card"}},
			ByPattern: map[string]schema.ToolRendererEntry{
				`web\..*`: {Ref: "search_card"},
			},
		},
		MessageActions: &schema.MessageActionsConfig{
			Enabled: true,
			Rules: []schema.MessageActionsRule{
				{Ref: "search_card", Match: schema.MessageActionsMatch{ToolPattern: `web\..*`}},
			},
		},
	})
	if n := len(bag.Errors()); n != 0 {
		t.Fatalf("valid config produced %d errors: %v", n, bag.Errors())
	}
}

func TestCheckUIActions_UnknownRef(t *testing.T) {
	bag := runUIActions(&schema.UIBlock{
		Widgets: &schema.WidgetsConfig{
			Inline: map[string]map[string]any{"search_card": {"type": "card"}},
		},
		ToolRenderers: &schema.ToolRenderersConfig{
			Enabled: true,
			ByName:  map[string]schema.ToolRendererEntry{"web.search": {Ref: "search_kard"}}, // typo
		},
	})
	if n := len(bag.Errors()); n != 1 {
		t.Fatalf("typo'd ref should produce exactly 1 error, got %d: %v", n, bag.Errors())
	}
	got := bag.Errors()[0]
	if !strings.Contains(got.Message, "search_kard") {
		t.Fatalf("error should name the typo, got: %s", got.Message)
	}
	if got.Suggestion == nil || got.Suggestion.Replacement != "search_card" {
		t.Fatalf("error should suggest the real widget name, got suggestion: %+v", got.Suggestion)
	}
}

func TestCheckUIActions_BadRegex(t *testing.T) {
	bag := runUIActions(&schema.UIBlock{
		Widgets: &schema.WidgetsConfig{
			Inline: map[string]map[string]any{"card": {"type": "card"}},
		},
		ToolRenderers: &schema.ToolRenderersConfig{
			Enabled:   true,
			ByPattern: map[string]schema.ToolRendererEntry{"web.[": {Ref: "card"}}, // unclosed class
		},
	})
	if n := len(bag.Errors()); n != 1 {
		t.Fatalf("invalid regex should produce exactly 1 error, got %d: %v", n, bag.Errors())
	}
}

func TestCheckUIActions_MessageActionsBadRefAndRegex(t *testing.T) {
	bag := runUIActions(&schema.UIBlock{
		Widgets: &schema.WidgetsConfig{
			Inline: map[string]map[string]any{"card": {"type": "card"}},
		},
		MessageActions: &schema.MessageActionsConfig{
			Enabled: true,
			Rules: []schema.MessageActionsRule{
				{Ref: "missing_widget", Match: schema.MessageActionsMatch{ContentRegex: "(unclosed"}},
			},
		},
	})
	if n := len(bag.Errors()); n != 2 {
		t.Fatalf("bad ref + bad regex should produce exactly 2 errors, got %d: %v", n, bag.Errors())
	}
}

func TestCheckUIActions_NilUI(t *testing.T) {
	bag := runUIActions(nil)
	if n := len(bag.Errors()); n != 0 {
		t.Fatalf("nil UI block must not panic or error, got %d: %v", n, bag.Errors())
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
