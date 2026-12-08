package injection

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/index"
)

const DefaultFocusBudget = 10000

type FocusRequest struct {
	Required  []string `json:"required,omitempty"`
	Preferred []string `json:"preferred,omitempty"`
	Skills    []string `json:"skills,omitempty"`
}

type Candidate struct {
	Spec llm.ToolSpec
	FQN  string
	Tags []string
	Size int
}

func NewCandidate(spec llm.ToolSpec, fqn string, tags []string) Candidate {
	b, _ := json.Marshal(spec)
	return Candidate{Spec: spec, FQN: fqn, Tags: tags, Size: len(b)/4 + 1}
}

func (c *Candidate) named(name string) bool {
	return name == c.Spec.Name || name == c.Spec.Canonical || name == c.FQN
}

func Focus(all []Candidate, core []string, req FocusRequest, budget int) (specs []llm.ToolSpec, unknown []string) {
	taken := make([]bool, len(all))
	var missing []string
	find := func(name string) []int {
		var tools, group []int
		for i := range all {
			if all[i].named(name) {
				tools = append(tools, i)
			} else if slices.Contains(all[i].Tags, name) {
				group = append(group, i)
			}
		}
		if len(tools) > 0 {
			return tools
		}
		if len(group) == 0 {
			missing = append(missing, name)
		}
		return group
	}
	used := 0
	take := func(i int) bool {
		if taken[i] {
			return false
		}
		taken[i] = true
		used += all[i].Size
		return true
	}
	byName := func(picked []int) []int {
		slices.SortFunc(picked, func(a, b int) int { return strings.Compare(all[a].Spec.Name, all[b].Spec.Name) })
		return picked
	}

	var order, required, preferred []int
	for _, name := range core {
		for _, i := range find(name) {
			if take(i) {
				order = append(order, i)
			}
		}
	}
	for _, name := range req.Required {
		for _, i := range find(name) {
			if take(i) {
				required = append(required, i)
			}
		}
	}
	for _, name := range req.Preferred {
		for _, i := range find(name) {
			if used+all[i].Size <= budget && take(i) {
				preferred = append(preferred, i)
			}
		}
	}
	order = append(order, byName(required)...)
	order = append(order, byName(preferred)...)
	for _, i := range order {
		specs = append(specs, all[i].Spec)
	}
	missing = slices.DeleteFunc(missing, func(name string) bool { return name == "" })
	slices.Sort(missing)
	return specs, slices.Compact(missing)
}

func ParametersOf(t *index.IndexedTool) map[string]any {
	return paramsToJSONSchema(t.Params)
}

func SpecsOf(all []Candidate) []llm.ToolSpec {
	specs := make([]llm.ToolSpec, 0, len(all))
	for i := range all {
		specs = append(specs, all[i].Spec)
	}
	return specs
}

func AddIntentTo(all []Candidate) {
	AddIntentParam(SpecsOf(all))
	for i := range all {
		all[i].Size = NewCandidate(all[i].Spec, "", nil).Size
	}
}
