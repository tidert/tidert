package wiring_test

import (
	"reflect"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/harness/internal/runtime/context/injection"
	"github.com/tidert/tidert/harness/internal/runtime/context/wiring"
	"github.com/tidert/tidert/runtime/pkg/harness/appmgr"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
)

func TestFocus_AnAgentsOwnCoreReplacesTheAppsForThatAgentOnly(t *testing.T) {
	writer := schema.Agent{ID: "writer", ToolFocus: &schema.ToolFocus{Core: []string{"create_draft", "get_thread"}, Budget: 3000}}
	coordinator := schema.Agent{ID: "coordinator"}
	reader := schema.Agent{ID: "reader", ToolFocus: &schema.ToolFocus{Core: []string{"get_deal"}}}
	app := &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Runtime: &schema.RuntimeBlock{ToolFocus: &schema.ToolFocus{Core: []string{"agent", "search"}, Budget: 9000}},
		Agents:  []schema.Agent{coordinator, writer, reader},
	}}
	cases := []struct {
		agent  *schema.Agent
		core   []string
		budget int
	}{
		{&writer, []string{"create_draft", "get_thread"}, 3000},
		{&coordinator, []string{"agent", "search"}, 9000},
		{&reader, []string{"get_deal"}, injection.DefaultFocusBudget},
		{nil, []string{"agent", "search"}, 9000},
	}
	for _, c := range cases {
		core, budget := wiring.FocusOfForTest(runtime.ContextRequest{App: app, Agent: c.agent})
		if !reflect.DeepEqual(core, c.core) || budget != c.budget {
			t.Fatalf("agent %v: core %v budget %d, want %v %d", c.agent, core, budget, c.core, c.budget)
		}
	}
	if core, budget := wiring.FocusOfForTest(runtime.ContextRequest{}); core != nil || budget != injection.DefaultFocusBudget {
		t.Fatalf("no app: core %v budget %d", core, budget)
	}
}
