package feature

import (
	"strings"
	"testing"
)

func spec(stage Stage) Spec {
	return Spec{Stage: stage, Since: "0.1.0", Owner: "ai-frontier", Description: "test gate"}
}

func TestDefaultsFollowTheStage(t *testing.T) {
	s := NewSet()
	cases := map[Stage]bool{Experimental: false, Beta: true, Stable: true, Deprecated: false}
	for stage, want := range cases {
		if got := s.Register("gate_"+string(stage), spec(stage)).Enabled(); got != want {
			t.Errorf("%s: enabled = %v, want %v", stage, got, want)
		}
	}
}

func TestConfigureTurnsAnExperimentalFeatureOn(t *testing.T) {
	s := NewSet()
	g := s.Register("parallel_planning", spec(Experimental))
	if _, err := s.Configure(map[string]bool{"parallel_planning": true}); err != nil {
		t.Fatal(err)
	}
	if !g.Enabled() {
		t.Fatal("the experimental feature stayed off")
	}
	if _, err := s.Configure(nil); err != nil {
		t.Fatal(err)
	}
	if g.Enabled() {
		t.Fatal("an unset feature did not go back to its default")
	}
}

func TestConfigureTurnsABetaFeatureOff(t *testing.T) {
	s := NewSet()
	g := s.Register("streamed_tools", spec(Beta))
	if _, err := s.Configure(map[string]bool{"streamed_tools": false}); err != nil {
		t.Fatal(err)
	}
	if g.Enabled() {
		t.Fatal("the beta feature stayed on")
	}
}

func TestAnUnknownNameIsRejected(t *testing.T) {
	s := NewSet()
	g := s.Register("parallel_planning", spec(Experimental))
	_, err := s.Configure(map[string]bool{"parallel_planing": true, "parallel_planning": true})
	if err == nil || !strings.Contains(err.Error(), "parallel_planing is not a feature of this version (known: parallel_planning)") {
		t.Fatalf("err = %v", err)
	}
	if g.Enabled() {
		t.Fatal("a rejected configuration was partly applied")
	}
}

func TestAnUnknownNameWithNoFeaturesSaysSo(t *testing.T) {
	_, err := NewSet().Configure(map[string]bool{"anything": true})
	if err == nil || !strings.Contains(err.Error(), "it has none") {
		t.Fatalf("err = %v", err)
	}
}

func TestAStableFeatureCannotBeTurnedOff(t *testing.T) {
	s := NewSet()
	s.Register("compaction_v2", spec(Stable))
	_, err := s.Configure(map[string]bool{"compaction_v2": false})
	if err == nil || !strings.Contains(err.Error(), "can no longer be turned off") {
		t.Fatalf("err = %v", err)
	}
	warnings, err := s.Configure(map[string]bool{"compaction_v2": true})
	if err != nil || len(warnings) != 1 {
		t.Fatalf("warnings = %v, err = %v", warnings, err)
	}
}

func TestTurningOnADeprecatedFeatureWarns(t *testing.T) {
	s := NewSet()
	g := s.Register("old_router", spec(Deprecated))
	warnings, err := s.Configure(map[string]bool{"old_router": true})
	if err != nil || len(warnings) != 1 || !g.Enabled() {
		t.Fatalf("warnings = %v, err = %v, enabled = %v", warnings, err, g.Enabled())
	}
}

func TestRegisterRefusesBadGates(t *testing.T) {
	cases := map[string]func(s *Set){
		"camel case":       func(s *Set) { s.Register("parallelPlanning", spec(Experimental)) },
		"dash":             func(s *Set) { s.Register("parallel-planning", spec(Experimental)) },
		"unknown stage":    func(s *Set) { s.Register("x", Spec{Stage: "alpha", Since: "0.1.0", Owner: "o", Description: "d"}) },
		"no owner":         func(s *Set) { s.Register("x", Spec{Stage: Beta, Since: "0.1.0", Description: "d"}) },
		"registered twice": func(s *Set) { s.Register("x", spec(Beta)); s.Register("x", spec(Beta)) },
	}
	for name, register := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("no panic")
				}
			}()
			register(NewSet())
		})
	}
}

func TestListIsSortedAndShowsDefaults(t *testing.T) {
	s := NewSet()
	s.Register("zeta", spec(Beta))
	s.Register("alpha", spec(Experimental))
	if _, err := s.Configure(map[string]bool{"alpha": true}); err != nil {
		t.Fatal(err)
	}
	list := s.List()
	if len(list) != 2 || list[0].Name != "alpha" || !list[0].Enabled || list[0].Default || list[1].Name != "zeta" {
		t.Fatalf("list = %+v", list)
	}
}

func BenchmarkEnabled(b *testing.B) {
	g := NewSet().Register("hot_path", spec(Beta))
	for b.Loop() {
		_ = g.Enabled()
	}
}
