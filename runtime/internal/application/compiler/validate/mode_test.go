package validate

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func armedBackgroundDef(ui *schema.UIBlock) *schema.AppDefinition {
	return &schema.AppDefinition{
		Runtime: &schema.RuntimeBlock{Mode: schema.ModeBackground},
		Tools: &schema.ToolsBlock{
			Modules: map[string]schema.ModuleBlock{
				"channels": {
					Config: map[string]any{
						"providers": map[string]any{
							"my_cron": map[string]any{"adapter": "cron"},
						},
					},
				},
			},
		},
		UI: ui,
	}
}

func runMode(def *schema.AppDefinition) *diagnostic.Bag {
	bag := diagnostic.NewBag()
	Check("app.yaml", nil, def, bag)
	return bag
}

func errPaths(bag *diagnostic.Bag) []string {
	var out []string
	for _, e := range bag.Errors() {
		out = append(out, e.Path)
	}
	return out
}

// A background app has no chat client to ever open its composer - a UI node
// wired onto it in the builder canvas used to compile clean anyway.
func TestCheckMode_Background_RejectsComposerOnlyUIFields(t *testing.T) {
	cases := []struct {
		name string
		ui   *schema.UIBlock
		want string
	}{
		{"composer", &schema.UIBlock{Composer: &schema.ChatComposerBlock{}}, "ui.composer"},
		{"widgets", &schema.UIBlock{Widgets: &schema.WidgetsConfig{}}, "ui.widgets"},
		{"slots", &schema.UIBlock{Slots: &schema.SlotsConfig{}}, "ui.slots"},
		{"tool_renderers", &schema.UIBlock{ToolRenderers: &schema.ToolRenderersConfig{}}, "ui.tool_renderers"},
		{"message_actions", &schema.UIBlock{MessageActions: &schema.MessageActionsConfig{}}, "ui.message_actions"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := runMode(armedBackgroundDef(c.ui))
			paths := errPaths(bag)
			found := false
			for _, p := range paths {
				if p == c.want {
					found = true
				}
			}
			if !found {
				t.Errorf("errors = %v, want one at path %q", paths, c.want)
			}
		})
	}
}

// lead-triage (a shipped builtin) uses ui.greeting + ui.workspace in
// mode: background - these must stay valid, they're not composer-specific.
// ui.features must stay valid too: the builder's from-zero scaffold stamps
// it (all features explicitly off) on every new app regardless of mode.
func TestCheckMode_Background_AllowsNonComposerUIFields(t *testing.T) {
	def := armedBackgroundDef(&schema.UIBlock{
		Greeting:  "wire POST /hook/leads",
		Workspace: &schema.WorkspaceBlock{Position: "hidden"},
		Theme:     map[string]string{"accent": "purple"},
		Activity:  &schema.ActivityPanelBlock{},
		Features:  map[string]bool{"voice": false, "markdown": false},
	})
	bag := runMode(def)
	if errs := bag.Errors(); len(errs) != 0 {
		t.Errorf("greeting/workspace/theme/activity in mode: background produced errors: %v", errs)
	}
}

// The same composer fields are perfectly valid outside mode: background.
func TestCheckMode_Conversation_AllowsComposerFields(t *testing.T) {
	def := &schema.AppDefinition{
		Runtime: &schema.RuntimeBlock{Mode: schema.ModeConversation},
		UI:      &schema.UIBlock{Composer: &schema.ChatComposerBlock{}},
	}
	bag := runMode(def)
	for _, e := range bag.Errors() {
		if strings.HasPrefix(e.Path, "ui.") {
			t.Errorf("ui.composer in mode: conversation produced an error: %v", e)
		}
	}
}

// pushTriggersAs (internal/transport/server/api_apps_bg.go) arms every enabled provider
// under tools.modules.channels on install/publish regardless of runtime.mode -
// left behind after switching away from background, it would arm real
// triggers against an app that no longer claims to be background at all.
func TestCheckMode_NonBackground_RejectsChannelsModule(t *testing.T) {
	for _, m := range []schema.Mode{schema.ModeConversation, schema.ModeOneShot} {
		t.Run(string(m), func(t *testing.T) {
			def := &schema.AppDefinition{
				Runtime: &schema.RuntimeBlock{Mode: m},
				Tools: &schema.ToolsBlock{
					Modules: map[string]schema.ModuleBlock{
						"channels": {
							Config: map[string]any{
								"providers": map[string]any{
									"my_cron": map[string]any{"adapter": "cron"},
								},
							},
						},
					},
				},
			}
			bag := runMode(def)
			found := false
			for _, p := range errPaths(bag) {
				if p == "tools.modules.channels" {
					found = true
				}
			}
			if !found {
				t.Errorf("mode %s: errors = %v, want one at tools.modules.channels", m, errPaths(bag))
			}
		})
	}
}

// mode: background is of course still where tools.modules.channels belongs.
func TestCheckMode_Background_AllowsChannelsModule(t *testing.T) {
	bag := runMode(armedBackgroundDef(nil))
	for _, p := range errPaths(bag) {
		if p == "tools.modules.channels" {
			t.Errorf("tools.modules.channels in mode: background produced an error: %v", errPaths(bag))
		}
	}
}
