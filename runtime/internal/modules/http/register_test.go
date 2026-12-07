package http

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func TestModuleRegistered(t *testing.T) {
	if !module.Default.Has("http") {
		t.Fatal("http module is not registered in module.Default; register.go init() missing or broken")
	}

	man, ok := module.Default.Manifest("http")
	if !ok {
		t.Fatal("no manifest for http module")
	}
	if man.ID != "http" {
		t.Fatalf("manifest ID = %q, want %q", man.ID, "http")
	}

	want := map[string]bool{
		"get": false, "post": false, "put": false, "patch": false,
		"delete": false, "head": false, "request": false,
		"download": false, "upload": false,
	}
	for _, ts := range man.Tools {
		if _, expected := want[ts.Name]; expected {
			want[ts.Name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("expected tool %q not present in http manifest", name)
		}
	}
}
