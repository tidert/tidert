package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func appWithGrants(grants ...schema.CapabilityGrant) *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Tools: &schema.ToolsBlock{Capabilities: &schema.CapabilitiesConfig{Grant: grants}},
	}}
}

// request_connection must stay invisible to every existing agent: only an app
// that names it explicitly gets it, never through a wildcard grant.
func TestRequestConnection_OnlyWhenGrantedByName(t *testing.T) {
	cases := []struct {
		name string
		app  *appmgr.RuntimeApp
		want bool
	}{
		{"no app", nil, false},
		{"no grants", appWithGrants(), false},
		{"wildcard context_builder", appWithGrants(schema.CapabilityGrant{Module: "context_builder"}), false},
		{"other tools only", appWithGrants(schema.CapabilityGrant{Module: "context_builder", Tools: []string{"ask_user", "use_skill"}}), false},
		{"named in tools", appWithGrants(schema.CapabilityGrant{Module: "context_builder", Tools: []string{"ask_user", "request_connection"}}), true},
		{"named in actions", appWithGrants(schema.CapabilityGrant{Module: "context_builder", Actions: []string{"request_connection"}}), true},
		{"wrong module", appWithGrants(schema.CapabilityGrant{Module: "connector", Tools: []string{"request_connection"}}), false},
	}
	for _, c := range cases {
		if got := appGrantsToolByName(c.app, "request_connection"); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if appGrantsToolByName(appWithGrants(schema.CapabilityGrant{Module: "context_builder"}), "request_secret") {
		t.Error("wildcard must not grant request_secret")
	}
	if !appGrantsToolByName(appWithGrants(schema.CapabilityGrant{Module: "context_builder", Tools: []string{"request_secret"}}), "request_secret") {
		t.Error("request_secret named in tools must be granted")
	}
	// The wildcard still grants ask_user exactly as before.
	if !appGrantsAskUser(appWithGrants(schema.CapabilityGrant{Module: "context_builder"})) {
		t.Error("wildcard context_builder grant must keep granting ask_user")
	}
}
