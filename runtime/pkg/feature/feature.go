package feature

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

type Stage string

const (
	Experimental Stage = "experimental"
	Beta         Stage = "beta"
	Stable       Stage = "stable"
	Deprecated   Stage = "deprecated"
)

type Spec struct {
	Stage       Stage
	Since       string
	Owner       string
	Description string
}

type Gate struct {
	name    string
	spec    Spec
	enabled atomic.Bool
}

func (g *Gate) Name() string { return g.name }

func (g *Gate) Spec() Spec { return g.spec }

func (g *Gate) Enabled() bool { return g.enabled.Load() }

type Status struct {
	Name        string `json:"name"`
	Stage       Stage  `json:"stage"`
	Since       string `json:"since"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Default     bool   `json:"default"`
}

type Set struct {
	mu    sync.Mutex
	gates map[string]*Gate
}

func NewSet() *Set { return &Set{gates: map[string]*Gate{}} }

var Default = NewSet()

func Register(name string, spec Spec) *Gate { return Default.Register(name, spec) }

func Configure(settings map[string]bool) ([]string, error) { return Default.Configure(settings) }

func List() []Status { return Default.List() }

var validName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

func (s *Set) Register(name string, spec Spec) *Gate {
	if !validName.MatchString(name) {
		panic(fmt.Sprintf("feature: %q is not a valid name: use lower_snake_case", name))
	}
	if !slices.Contains([]Stage{Experimental, Beta, Stable, Deprecated}, spec.Stage) {
		panic(fmt.Sprintf("feature: %s: unknown stage %q", name, spec.Stage))
	}
	if spec.Since == "" || spec.Owner == "" || spec.Description == "" {
		panic(fmt.Sprintf("feature: %s: since, owner and description are required", name))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.gates[name]; dup {
		panic(fmt.Sprintf("feature: %s is registered twice", name))
	}
	g := &Gate{name: name, spec: spec}
	g.enabled.Store(defaultFor(spec.Stage))
	s.gates[name] = g
	return g
}

func (s *Set) Configure(settings map[string]bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var problems, warnings []string
	for _, name := range sortedKeys(settings) {
		on := settings[name]
		g, ok := s.gates[name]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s is not a feature of this version (%s)", name, s.knownLocked()))
		case g.spec.Stage == Stable && !on:
			problems = append(problems, fmt.Sprintf("%s is stable since %s and can no longer be turned off", name, g.spec.Since))
		case g.spec.Stage == Stable:
			warnings = append(warnings, fmt.Sprintf("%s is stable and always on; remove it from features", name))
		case g.spec.Stage == Deprecated && on:
			warnings = append(warnings, fmt.Sprintf("%s is deprecated and will be removed: %s", name, g.spec.Description))
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("features: %s", strings.Join(problems, "; "))
	}
	for name, g := range s.gates {
		on, set := settings[name]
		if !set {
			on = defaultFor(g.spec.Stage)
		}
		g.enabled.Store(on)
	}
	return warnings, nil
}

func (s *Set) List() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.gates))
	for _, name := range s.namesLocked() {
		g := s.gates[name]
		out = append(out, Status{
			Name:        name,
			Stage:       g.spec.Stage,
			Since:       g.spec.Since,
			Owner:       g.spec.Owner,
			Description: g.spec.Description,
			Enabled:     g.Enabled(),
			Default:     defaultFor(g.spec.Stage),
		})
	}
	return out
}

func (s *Set) knownLocked() string {
	if len(s.gates) == 0 {
		return "it has none"
	}
	return "known: " + strings.Join(s.namesLocked(), ", ")
}

func (s *Set) namesLocked() []string {
	return sortedKeys(s.gates)
}

func defaultFor(stage Stage) bool {
	return stage == Beta || stage == Stable
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
