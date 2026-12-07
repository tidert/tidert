package toolname

import "testing"

func TestResolveMangled(t *testing.T) {
	fqns := []string{
		"mcp_notion.notion-search",
		"mcp_notion.notion-create-pages",
		"filesystem.read",
		"a.b_c",
		"a_b.c",
	}
	cases := map[string]string{
		"mcp_notion_notion-search":       "mcp_notion.notion-search",
		"mcp_notion__notion-search":      "mcp_notion.notion-search",
		"mcp_notion_notion-create-pages": "mcp_notion.notion-create-pages",
		"filesystem_read":                "filesystem.read",
		"a_b_c":                          "a_b_c",
		"mcp_notion.notion-search":       "mcp_notion.notion-search",
		"totally_unknown_tool":           "totally_unknown_tool",
		"":                               "",
	}
	for in, want := range cases {
		if got := ResolveMangled(in, fqns); got != want {
			t.Errorf("ResolveMangled(%q) = %q, want %q", in, got, want)
		}
	}
}
