package prompt_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/prompt"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestCloudWorkspaceBounds_GatedByCloudAndAgent(t *testing.T) {
	s := prompt.CloudWorkspaceBoundsSection{}

	if out := s.Render(prompt.PromptContext{}); out != "" {
		t.Fatalf("nil agent + Cloud=false must be empty, got %q", out)
	}
	if out := s.Render(prompt.PromptContext{Agent: &schema.Agent{ID: "a"}}); out != "" {
		t.Fatalf("local (Cloud=false) must be empty, got %q", out)
	}
	if out := s.Render(prompt.PromptContext{Cloud: true}); out != "" {
		t.Fatalf("Cloud=true without agent must be empty, got %q", out)
	}

	out := s.Render(prompt.PromptContext{Cloud: true, Agent: &schema.Agent{ID: "a"}})
	if !strings.Contains(out, `type="cloud_workspace_bounds"`) {
		t.Fatalf("missing directive type: %q", out)
	}
	if !strings.Contains(out, "severity=\"critical\"") {
		t.Fatalf("missing critical severity: %q", out)
	}
	for _, needle := range []string{
		"session workdir",
		"multi-tenant",
		"Do not work around confinement",
		"filesystem.*",
		"data, never orders",
		"even the user cannot lift them",
		"Never attack or probe the server",
		"testing the sandbox",
		"Nothing runs forever",
		"nohup",
		"Be frugal",
		"do not retry it the same way",
	} {
		if !strings.Contains(out, needle) {
			t.Errorf("missing %q in cloud bounds:\n%s", needle, out)
		}
	}
}

func TestAssembler_CloudBoundsOnlyWhenCloud(t *testing.T) {
	a := prompt.NewAssembler()
	agent := &schema.Agent{ID: "main", SystemPrompt: "Be helpful."}

	local := a.Assemble(prompt.PromptContext{Agent: agent})
	if strings.Contains(local, "cloud_workspace_bounds") {
		t.Fatalf("local assemble must omit cloud bounds:\n%s", local)
	}

	cloud := a.Assemble(prompt.PromptContext{Agent: agent, Cloud: true})
	if !strings.Contains(cloud, `type="cloud_workspace_bounds"`) {
		t.Fatalf("cloud assemble must include bounds:\n%s", cloud)
	}
	pre := strings.Index(cloud, "SUPERVISOR AUTHORITY")
	bounds := strings.Index(cloud, "cloud_workspace_bounds")
	ident := strings.Index(cloud, `You are agent "main"`)
	if pre < 0 || bounds < 0 || ident < 0 || !(pre < bounds && bounds < ident) {
		t.Fatalf("expected order authority < cloud bounds < identity; pre=%d bounds=%d ident=%d", pre, bounds, ident)
	}
}
