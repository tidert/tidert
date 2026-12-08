package wiring_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/wiring"
)

func TestBuildFor_CloudInjectsWorkspaceBounds(t *testing.T) {
	app := skillsApp()
	agent := &app.Definition.Agents[0]

	local := wiring.New(&staticActions{})
	localRes, err := local.BuildFor(context.Background(), runtime.ContextRequest{
		App: app, Agent: agent, AppName: "Skilled", AppVersion: "1.0",
	})
	if err != nil {
		t.Fatalf("local BuildFor: %v", err)
	}
	if strings.Contains(localRes.SystemPrompt, "cloud_workspace_bounds") {
		t.Fatalf("local builder must omit cloud bounds:\n%s", localRes.SystemPrompt)
	}

	cloud := wiring.New(&staticActions{}).WithCloud(true)
	cloudRes, err := cloud.BuildFor(context.Background(), runtime.ContextRequest{
		App: app, Agent: agent, AppName: "Skilled", AppVersion: "1.0",
	})
	if err != nil {
		t.Fatalf("cloud BuildFor: %v", err)
	}
	if !strings.Contains(cloudRes.SystemPrompt, `type="cloud_workspace_bounds"`) {
		t.Fatalf("cloud builder must inject workspace bounds:\n%s", cloudRes.SystemPrompt)
	}
	if !strings.Contains(cloudRes.SystemPrompt, "Do not work around confinement") {
		t.Fatalf("cloud bounds body incomplete:\n%s", cloudRes.SystemPrompt)
	}
}
