package appmgr

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func TestAnAppThatNamesItsOwnModelKeyOrServerBringsItsOwnModel(t *testing.T) {
	agent := func(cfg map[string]any, cred any) schema.Agent {
		var a schema.Agent
		a.Brain.Config = cfg
		a.Brain.Credential = cred
		return a
	}
	cases := []struct {
		name string
		def  *schema.AppDefinition
		want bool
	}{
		{"own key from the environment", &schema.AppDefinition{Agents: []schema.Agent{agent(map[string]any{"api_key": "{{env.MODEL_API_KEY}}"}, nil)}}, true},
		{"own server only", &schema.AppDefinition{Agents: []schema.Agent{agent(map[string]any{"base_url": "http://127.0.0.1:11434/v1"}, nil)}}, true},
		{"a credential", &schema.AppDefinition{Agents: []schema.Agent{agent(nil, "sk-x")}}, true},
		{"nothing of its own", &schema.AppDefinition{Agents: []schema.Agent{agent(map[string]any{"temperature": 0.2}, nil)}}, false},
		{"no definition", nil, false},
	}
	for _, tc := range cases {
		if got := bringsOwnModel(tc.def); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
