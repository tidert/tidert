package dispatch

import "testing"

func TestAliasLegacyToolModule(t *testing.T) {
	cases := []struct{ mod, act, want string }{
		{"workspace", "read", "filesystem"},
		{"workspace", "write", "filesystem"},
		{"workspace", "edit", "filesystem"},
		{"workspace", "multi_edit", "filesystem"},
		{"workspace", "glob", "filesystem"},
		{"workspace", "grep", "filesystem"},
		{"workspace", "delete", "filesystem"},
		{"workspace", "baseline", "workspace"},
		{"workspace", "changes", "workspace"},
		{"workspace", "diff", "workspace"},
		{"workspace", "commit", "workspace"},
		{"filesystem", "write", "filesystem"},
		{"shell", "exec", "shell"},
		{"memory", "remember", "memory"},
	}
	for _, c := range cases {
		if got := aliasLegacyToolModule(c.mod, c.act); got != c.want {
			t.Errorf("aliasLegacyToolModule(%q,%q)=%q want %q", c.mod, c.act, got, c.want)
		}
	}
}
