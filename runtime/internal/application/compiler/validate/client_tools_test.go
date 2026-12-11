package validate

import (
	"slices"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func clientToolsApp(tools ...schema.ClientTool) *schema.AppDefinition {
	return &schema.AppDefinition{Runtime: &schema.RuntimeBlock{Mode: schema.ModeConversation}, UI: &schema.UIBlock{ClientTools: tools}}
}

func TestClientTools_ValidDeclarationsCompile(t *testing.T) {
	def := clientToolsApp(
		schema.ClientTool{Name: "add_to_cart", Description: "Add a product to the cart", Timeout: 30,
			Parameters: map[string]any{"type": "object", "properties": map[string]any{"sku": map[string]any{"type": "string"}}}},
		schema.ClientTool{Name: "show_products", Description: "Show product cards", Display: true},
	)
	if paths := errPaths(runMode(def)); len(paths) > 0 {
		t.Fatalf("valid client tools rejected: %v", paths)
	}
}

func TestClientTools_EveryBadValueIsNamed(t *testing.T) {
	cases := map[string]schema.ClientTool{
		"ui.client_tools.0.name":        {Name: "Add-To-Cart", Description: "x"},
		"ui.client_tools.0.description": {Name: "open_page"},
		"ui.client_tools.0.parameters":  {Name: "open_page", Description: "x", Parameters: map[string]any{"type": "string"}},
		"ui.client_tools.0.timeout":     {Name: "open_page", Description: "x", Timeout: 9999},
	}
	for want, tool := range cases {
		if paths := errPaths(runMode(clientToolsApp(tool))); !slices.Contains(paths, want) {
			t.Fatalf("%s not reported: %v", want, paths)
		}
	}
	dup := clientToolsApp(schema.ClientTool{Name: "a", Description: "x"}, schema.ClientTool{Name: "a", Description: "y"})
	if paths := errPaths(runMode(dup)); !slices.Contains(paths, "ui.client_tools.1.name") {
		t.Fatalf("duplicate not reported: %v", paths)
	}
	bg := &schema.AppDefinition{Runtime: &schema.RuntimeBlock{Mode: schema.ModeBackground}, UI: &schema.UIBlock{ClientTools: []schema.ClientTool{{Name: "a", Description: "x"}}}}
	if paths := errPaths(runMode(bg)); !slices.Contains(paths, "ui.client_tools") {
		t.Fatalf("client tools on a background app not reported: %v", paths)
	}
}
