package injection

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/index"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestMcpWireAlias(t *testing.T) {
	cases := []struct {
		fqn, alias, canon string
		ok                bool
	}{
		{"mcp_everything.echo", "echo", "mcp_everything.echo", true},
		{"mcp_everything__echo", "echo", "mcp_everything.echo", true},
		{"mcp_sequential_thinking.sequentialthinking", "sequentialthinking", "mcp_sequential_thinking.sequentialthinking", true},
		{"filesystem.read", "", "", false},
		{"mcp_x", "", "", false},
	}
	for _, c := range cases {
		a, canon, ok := mcpWireAlias(c.fqn)
		if a != c.alias || canon != c.canon || ok != c.ok {
			t.Errorf("mcpWireAlias(%q) = (%q,%q,%v), want (%q,%q,%v)", c.fqn, a, canon, ok, c.alias, c.canon, c.ok)
		}
	}
}

func TestDisambiguateMCPAliases(t *testing.T) {
	specs := []llm.ToolSpec{
		{Name: "read"},
		{Name: "echo", Canonical: "mcp_a.echo"},
		{Name: "echo", Canonical: "mcp_b.echo"},
		{Name: "read", Canonical: "mcp_c.read"},
	}
	disambiguateMCPAliases(specs)

	if specs[0].Name != "read" {
		t.Errorf("native read must never be renamed, got %q", specs[0].Name)
	}
	if specs[3].Name == "read" {
		t.Errorf("MCP read must yield to the native read, got %q", specs[3].Name)
	}
	seen := map[string]int{}
	for _, s := range specs {
		seen[s.Name]++
	}
	for n, c := range seen {
		if c > 1 {
			t.Errorf("wire name %q is not unique (%d occurrences)", n, c)
		}
	}
}

func TestBuildDirectSchemas_MCPGetsBareWireName(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}
	universe := []policy.AvailableAction{
		{Module: "mcp_everything", Action: "echo", Spec: &tool.Spec{Name: "mcp_everything.echo", Description: "Echo back a message.", RiskLevel: tool.RiskLow}},
		{Module: "filesystem", Action: "read", Spec: &tool.Spec{Name: "filesystem.read", Description: "Read a file.", RiskLevel: tool.RiskLow}},
	}
	idx := index.NewBuilder().Build(true, caps, &schema.Agent{ID: "main"}, universe)

	specs := buildDirectSchemas(idx)
	var mcp, fs *llm.ToolSpec
	for i := range specs {
		if specs[i].Canonical == "mcp_everything.echo" {
			mcp = &specs[i]
		}
		if specs[i].Name == "filesystem__read" {
			fs = &specs[i]
		}
	}
	if mcp == nil {
		t.Fatal("MCP tool missing from direct schemas")
	}
	if mcp.Name != "echo" {
		t.Errorf("MCP wire name = %q, want bare %q", mcp.Name, "echo")
	}
	if fs == nil {
		t.Error("native filesystem.read must keep wire name filesystem__read")
	}
}
