package runtime

import "testing"

func TestSplitToolName_SeparatorForms(t *testing.T) {
	for _, c := range []struct{ in, module, action string }{
		{"filesystem.glob", "filesystem", "glob"},
		{"filesystem__glob", "filesystem", "glob"},
		{"filesystem::glob", "filesystem", "glob"},
		{"filesystem::grep", "filesystem", "grep"},
		{"context_builder::search_tools", "context_builder", "search_tools"},

		{"search_tools", "", "search_tools"},
		{"", "", ""},
	} {
		module, action := splitToolName(c.in)
		if module != c.module || action != c.action {
			t.Errorf("splitToolName(%q) = (%q, %q), want (%q, %q)",
				c.in, module, action, c.module, c.action)
		}
	}
}
