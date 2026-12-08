package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestModuleEditable(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name  string
		block schema.ModuleBlock
		want  bool
	}{
		{"unset defaults to locked/invisible", schema.ModuleBlock{}, false},
		{"explicit false stays locked", schema.ModuleBlock{Editable: &no}, false},
		{"explicit true is editable", schema.ModuleBlock{Editable: &yes}, true},
	}
	for _, c := range cases {
		if got := moduleEditable(c.block); got != c.want {
			t.Errorf("%s: moduleEditable() = %v, want %v", c.name, got, c.want)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
