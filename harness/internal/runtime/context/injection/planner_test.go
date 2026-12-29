package injection_test

import (
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime/context/index"
	"github.com/tidert/tidert/harness/internal/runtime/context/injection"
	"github.com/tidert/tidert/runtime/pkg/harness/policy"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
	"github.com/tidert/tidert/runtime/pkg/harness/tool"
)

func makeUniverse(n int) []policy.AvailableAction {
	out := make([]policy.AvailableAction, 0, n)
	modules := []string{"filesystem", "shell", "memory", "web", "http", "database"}
	for i := 0; i < n; i++ {
		mod := modules[i%len(modules)]
		out = append(out, policy.AvailableAction{
			Module: mod,
			Action: actionName(i),
			Spec: &tool.Spec{
				Name:        mod + "." + actionName(i),
				Description: "Operation #" + actionName(i) + " on " + mod + " — does the thing it advertises.",
				RiskLevel:   tool.RiskLow,
				Params: []tool.ParamSpec{
					{Name: "input", Type: "string", Description: "the thing to operate on", Required: true},
				},
			},
		})
	}
	return out
}

func actionName(i int) string {
	letters := []byte("abcdefghijklmnopqrstuvwxyz")
	if i < 26 {
		return string(letters[i])
	}
	var buf []byte
	n := i
	for {
		buf = append([]byte{letters[n%26]}, buf...)
		n = n/26 - 1
		if n < 0 {
			break
		}
	}
	return string(buf)
}

func buildIndex(t *testing.T, n int) *index.ToolIndex {
	t.Helper()
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}
	return index.NewBuilder().Build(true, caps, &schema.Agent{ID: "main"}, makeUniverse(n))
}

func agentWithWindow(window int) *schema.Agent {
	return &schema.Agent{
		ID: "main",
		Brain: schema.Brain{
			Provider: "openai",
			Model:    "gpt-4o-mini",
			Context: &schema.ContextConfig{
				MaxTokens: window,
			},
		},
	}
}

func TestPlan_SmallToolset_ChoosesDirect(t *testing.T) {
	idx := buildIndex(t, 3)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(8000), nil)
	if d.Mode != injection.ModeDirect {
		t.Fatalf("mode = %v, want direct (budget=%d, tool_tokens=%d)",
			d.Mode, d.Budget, d.ToolTokens)
	}
}

func TestPlan_MediumToolset_ChoosesCompactDirect(t *testing.T) {
	idx := buildIndex(t, 80)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(12000), nil)
	if d.Mode != injection.ModeCompactDirect {
		t.Fatalf("mode = %v, want compact_direct (budget=%d, tool_tokens=%d, compact_tokens=%d)",
			d.Mode, d.Budget, d.ToolTokens, d.CompactTokens)
	}
}

func TestPlan_LargeToolset_ChoosesDiscovery(t *testing.T) {
	idx := buildIndex(t, 500)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(8000), nil)
	if d.Mode != injection.ModeDiscovery {
		t.Fatalf("mode = %v, want discovery (budget=%d, tool_tokens=%d, compact_tokens=%d)",
			d.Mode, d.Budget, d.ToolTokens, d.CompactTokens)
	}
}

func TestPlan_OverrideForceDirect(t *testing.T) {
	idx := buildIndex(t, 1000)
	rt := &schema.RuntimeBlock{ToolInjection: schema.ToolInjectionDirect}
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(8000), rt)
	if d.Mode != injection.ModeDirect {
		t.Fatalf("mode = %v, want direct (override)", d.Mode)
	}
	if !d.OverrideUsed {
		t.Error("OverrideUsed should be true")
	}
}

func TestPlan_OverrideForceDiscovery(t *testing.T) {
	idx := buildIndex(t, 3)
	rt := &schema.RuntimeBlock{ToolInjection: schema.ToolInjectionDiscovery}
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(128000), rt)
	if d.Mode != injection.ModeDiscovery {
		t.Fatalf("mode = %v, want discovery (override)", d.Mode)
	}
}

func TestPlan_DirectMode_AppendsDomainTools(t *testing.T) {
	idx := buildIndex(t, 3)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(8000), nil)

	if d.Mode != injection.ModeDirect {
		t.Fatalf("setup error : want direct, got %v", d.Mode)
	}

	if d.Tools[0].Name != "context_builder__run_parallel" {
		t.Errorf("first tool = %s, want context_builder__run_parallel", d.Tools[0].Name)
	}
	names := map[string]bool{}
	for _, ts := range d.Tools {
		names[ts.Name] = true
	}
	for _, gone := range []string{"context_builder__search_tools", "context_builder__get_tool", "context_builder__execute_tool"} {
		if names[gone] {
			t.Errorf("direct mode must NOT inject discovery meta-tool %q", gone)
		}
	}
	if len(d.Tools) != 9 {
		var got []string
		for _, ts := range d.Tools {
			got = append(got, ts.Name)
		}
		t.Errorf("len(Tools) = %d, want 9 (3 primitives + 3 universal + 3 domain): %v", len(d.Tools), got)
	}
	found := false
	for _, ts := range d.Tools {
		if ts.Name == "filesystem__a" {
			found = true
			if ts.Parameters == nil {
				t.Error("filesystem.a missing Parameters in direct mode")
			}
		}
	}
	if !found {
		t.Error("filesystem.a missing from direct mode output")
	}
}

func TestPlan_DirectMode_InjectsDiscoveryToolsForDynamicCatalog(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}
	universe := []policy.AvailableAction{
		{Module: "filesystem", Action: "read", Spec: &tool.Spec{
			Name: "filesystem.read", Description: "Read a file.", RiskLevel: tool.RiskLow,
		}},
		{Module: "ap_github", Action: "custom_api_call", DiscoveryOnly: true, Spec: &tool.Spec{
			Name: "ap_github.custom_api_call", Description: "Call the GitHub API.", RiskLevel: tool.RiskLow,
		}},
	}
	idx := index.NewBuilder().Build(true, caps, &schema.Agent{ID: "main"}, universe)
	d := (&injection.Planner{}).Plan(idx, agentWithWindow(128000), nil)
	if d.Mode != injection.ModeDirect {
		t.Fatalf("setup: tiny toolset should stay ModeDirect, got %v", d.Mode)
	}
	names := map[string]bool{}
	for _, ts := range d.Tools {
		names[ts.Name] = true
	}
	for _, want := range []string{"context_builder__search_tools", "context_builder__get_tool", "context_builder__execute_tool"} {
		if !names[want] {
			t.Errorf("direct mode with a discovery-only catalog must inject %q; got %v", want, names)
		}
	}
}

func TestPlan_CompactDirectMode_DomainToolsHaveNoParams(t *testing.T) {
	idx := buildIndex(t, 80)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(12000), nil)

	if d.Mode != injection.ModeCompactDirect {
		t.Fatalf("setup : want compact_direct, got %v", d.Mode)
	}
	for _, ts := range d.Tools {
		if ts.Name == "filesystem__a" && ts.Parameters != nil {
			t.Error("compact_direct domain tools must not carry Parameters")
		}
	}
}

func TestPlan_DiscoveryMode_OnlyBuiltins(t *testing.T) {
	idx := buildIndex(t, 500)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(8000), nil)

	if d.Mode != injection.ModeDiscovery {
		t.Fatalf("setup : want discovery, got %v", d.Mode)
	}
	if len(d.Tools) != 9 {
		t.Errorf("len(Tools) = %d, want 9 (search_tools+get_tool+execute_tool+run_parallel+background_run+wait + 3 universal)", len(d.Tools))
	}
	const prefix = "context_builder__"
	for _, ts := range d.Tools {
		if ts.Name != "knowledge__search" && (len(ts.Name) < len(prefix) || ts.Name[:len(prefix)] != prefix) {
			t.Errorf("discovery mode emitted non-builtin %q", ts.Name)
		}
	}
}

func TestPlan_BuiltinsRelevantPerMode(t *testing.T) {
	idx := buildIndex(t, 3)
	p := &injection.Planner{}
	cases := map[injection.Mode]struct {
		want, absent []string
	}{
		injection.ModeDirect: {
			want:   []string{"context_builder__run_parallel", "context_builder__background_run"},
			absent: []string{"context_builder__search_tools", "context_builder__get_tool", "context_builder__execute_tool"},
		},
		injection.ModeCompactDirect: {
			want:   []string{"context_builder__get_tool", "context_builder__execute_tool", "context_builder__run_parallel", "context_builder__background_run"},
			absent: []string{"context_builder__search_tools"},
		},
		injection.ModeDiscovery: {
			want:   []string{"context_builder__search_tools", "context_builder__get_tool", "context_builder__execute_tool", "context_builder__run_parallel", "context_builder__background_run"},
			absent: []string{"context_builder__list_categories", "context_builder__browse_category"},
		},
	}
	for mode, exp := range cases {
		rt := &schema.RuntimeBlock{ToolInjection: schema.ToolInjection(mode)}
		d := p.Plan(idx, agentWithWindow(8000), rt)
		names := map[string]bool{}
		for _, ts := range d.Tools {
			names[ts.Name] = true
		}
		for _, w := range exp.want {
			if !names[w] {
				t.Errorf("mode %s : builtin %q missing", mode, w)
			}
		}
		for _, a := range exp.absent {
			if names[a] {
				t.Errorf("mode %s : builtin %q must NOT be injected (pollution)", mode, a)
			}
		}
	}
}

func TestPlan_NilIndex_EmptyToolset_NoBuiltins(t *testing.T) {
	p := &injection.Planner{}
	d := p.Plan(nil, agentWithWindow(8000), nil)
	if d.Mode != injection.ModeDirect {
		t.Errorf("empty index → got %v, want direct", d.Mode)
	}
	if len(d.Tools) != 0 {
		t.Errorf("empty index (pure chat) : got %d tools, want 0 (no pollution)", len(d.Tools))
	}
}

func TestPlan_NoContextConfig_UsesDefault(t *testing.T) {
	idx := buildIndex(t, 3)
	p := &injection.Planner{}
	d := p.Plan(idx, &schema.Agent{ID: "main"}, nil)
	if d.ContextWindow != injection.DefaultContextWindow {
		t.Errorf("ContextWindow = %d, want default %d",
			d.ContextWindow, injection.DefaultContextWindow)
	}
}

func TestPlan_BudgetCalculation_MatchesDoc(t *testing.T) {
	idx := buildIndex(t, 5)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(100000), nil)
	if d.Budget != 20000 {
		t.Errorf("Budget = %d, want 20000 (20%% of 100K)", d.Budget)
	}
	if d.Mode != injection.ModeDirect {
		t.Errorf("Mode = %v, want direct", d.Mode)
	}
}

func TestPlan_CustomContextRatio_Honoured(t *testing.T) {
	idx := buildIndex(t, 100)
	p := &injection.Planner{ContextRatio: 0.10}
	d := p.Plan(idx, agentWithWindow(20000), nil)
	if d.Budget != 2000 {
		t.Errorf("custom ratio not applied : Budget = %d, want 2000", d.Budget)
	}
}

func TestPlan_FocusedMode_ContextBuilderBuiltinsAreFocusableWithoutPollutingMinimalCore(t *testing.T) {
	idx := buildIndex(t, 3)
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(16000), &schema.RuntimeBlock{ToolInjection: schema.ToolInjection(injection.ModeFocused)})
	if d.Mode != injection.ModeFocused {
		t.Fatalf("want focused mode, got %v", d.Mode)
	}

	// Minimal core without context_builder stays strictly unpolluted.
	minPicked, unknown := injection.Focus(d.Candidates, []string{"filesystem.a"}, injection.FocusRequest{}, 10000)
	if len(minPicked) != 1 || minPicked[0].Name != "filesystem__a" || len(unknown) != 0 {
		t.Fatalf("minimal focused core polluted: picked=%+v unknown=%v", minPicked, unknown)
	}

	// Focused coding agent naming background_run, run_parallel, wait in core gets all 3 directly with 0 unknown warnings.
	core := []string{"filesystem.a", "context_builder.background_run", "context_builder.run_parallel", "context_builder.wait"}
	picked, unknown := injection.Focus(d.Candidates, core, injection.FocusRequest{}, 24000)
	if len(unknown) != 0 || len(picked) != 4 {
		t.Fatalf("expected 4 focused tools and 0 unknown, got picked=%d unknown=%v", len(picked), unknown)
	}
}

func TestPlan_OverrideReason_Surfaced(t *testing.T) {
	idx := buildIndex(t, 3)
	rt := &schema.RuntimeBlock{ToolInjection: schema.ToolInjectionDiscovery}
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(100000), rt)
	if d.OverrideReason == "" {
		t.Error("OverrideReason should be set when override active")
	}
}

func TestBuiltins_AreWellFormed(t *testing.T) {
	idx := buildIndex(t, 1)
	rt := &schema.RuntimeBlock{ToolInjection: schema.ToolInjectionDiscovery}
	p := &injection.Planner{}
	d := p.Plan(idx, agentWithWindow(100000), rt)

	for _, ts := range d.Tools {
		if ts.Name == "" {
			t.Errorf("tool with empty Name : %+v", ts)
		}
		if ts.Description == "" {
			t.Errorf("tool %s : empty Description", ts.Name)
		}
		if ts.Parameters == nil {
			t.Errorf("tool %s : nil Parameters (LLM provider rejects)", ts.Name)
		}
	}
}
