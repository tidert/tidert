package module

import (
	"context"
	"slices"
	"testing"

	domainmodule "github.com/tidert/tidert/runtime/internal/domain/module"
)

type idModule struct {
	Base
	id string
}

func (m *idModule) Manifest() domainmodule.Manifest { return domainmodule.Manifest{ID: m.id} }

func registryOf(t *testing.T, ids ...string) *Registry {
	r := NewRegistry()
	for _, id := range ids {
		id := id
		if err := r.Register(func() domainmodule.Module { return &idModule{id: id} }); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestRestrict_ADisabledModuleIsGoneAndNeverStarts(t *testing.T) {
	r := registryOf(t, "bash", "mcp", "http")
	if got := r.Restrict(nil, []string{"bash"}); !slices.Equal(got, []string{"bash"}) {
		t.Fatalf("removed %v", got)
	}
	if _, ok := r.Manifest("bash"); ok {
		t.Fatal("a disabled module is still offered")
	}
	if errs := r.StartAll(context.Background()); len(errs) != 0 {
		t.Fatalf("start: %v", errs)
	}
	if ids := r.IDs(); !slices.Contains(ids, "mcp") || slices.Contains(ids, "bash") {
		t.Fatalf("ids %v", ids)
	}
}

func TestRestrict_AnEnabledListKeepsOnlyItsModules(t *testing.T) {
	r := registryOf(t, "bash", "mcp", "http")
	if got := r.Restrict([]string{"mcp", "http"}, nil); !slices.Equal(got, []string{"bash"}) {
		t.Fatalf("removed %v", got)
	}
	if got := r.Restrict(nil, nil); len(got) != 0 {
		t.Fatalf("no setting removes nothing, removed %v", got)
	}
}
