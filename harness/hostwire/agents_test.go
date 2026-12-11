package hostwire

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/harness/appmgr"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
)

type oneApp struct {
	appmgr.Manager
	id  string
	def *schema.AppDefinition
}

func (a oneApp) Get(_ context.Context, appID string) (*appmgr.RuntimeApp, error) {
	if appID != a.id {
		return nil, errors.New("app not found")
	}
	return &appmgr.RuntimeApp{Definition: a.def}, nil
}

func TestSubAgentSettingsComeFromTheAppItself(t *testing.T) {
	three := 3
	apps := oneApp{id: "writer-team", def: &schema.AppDefinition{Runtime: &schema.RuntimeBlock{SubAgents: &schema.SubAgentsConfig{
		MaxDepth: &three, MaxParallel: 8, MaxRuns: 500, RunTimeout: 90.5, RunMaxTokens: 150000,
	}}}}
	got := subAgentSettings(apps)("writer-team")
	if got.MaxDepth == nil || *got.MaxDepth != 3 || got.MaxParallel != 8 || got.MaxRuns != 500 || got.RunTimeout != 90500*time.Millisecond || got.RunMaxTokens != 150000 {
		t.Fatalf("the app's settings: %+v", got)
	}
	if got := subAgentSettings(oneApp{id: "plain", def: &schema.AppDefinition{}})("plain"); got.MaxDepth != nil || got.MaxParallel != 0 || got.MaxRuns != 0 || got.RunTimeout != 0 || got.RunMaxTokens != 0 {
		t.Fatalf("an app that sets nothing has no limit: %+v", got)
	}
	if got := subAgentSettings(apps)("unknown"); got.MaxParallel != 0 || got.MaxDepth != nil {
		t.Fatalf("an unknown app has no settings: %+v", got)
	}
}
