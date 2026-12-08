package expr

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestStructuralYAML_MappingFragment(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"plain", "hello world", false},
		{"prose colon", "Note: this is prose", false},
		{"list", "- a\n- b", true},
		{"flow list", "[a, b]", true},
		{"flow map", "{provider: ollama}", true},
		{
			"block map brain",
			"provider: deepseek\nmodel: deepseek-chat\ntemperature: 0.2\n",
			true,
		},
		{
			"block map with comment",
			"# shared brain\nprovider: ollama\nmodel: llama3\n",
			true,
		},
		{
			"nested single key",
			"config:\n  api_key: secret\n",
			true,
		},
		{"nested placeholder", "provider: \"{{secret.X}}\"\nmodel: x\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := structuralYAML(tc.in); got != tc.want {
				t.Fatalf("structuralYAML(%q)=%v want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestSpliceResolved_MappingIntoScalar(t *testing.T) {
	n := yamlScalarNode("{{include:fragments/brain.yaml}}")
	frag := "provider: ollama\nmodel: llama3\ntemperature: 0.2\n"
	spliceResolved(n, frag)
	if n.Kind != yaml.MappingNode {
		t.Fatalf("expected mapping node after splice, got kind=%v value=%q", n.Kind, n.Value)
	}
	if got := mappingGet(n, "provider"); got != "ollama" {
		t.Fatalf("provider=%q", got)
	}
	if got := mappingGet(n, "model"); got != "llama3" {
		t.Fatalf("model=%q", got)
	}
}

func yamlScalarNode(v string) *yaml.Node {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("value: "+v+"\n"), &doc); err != nil {
		panic(err)
	}
	// document → mapping → value scalar
	root := doc.Content[0]
	return root.Content[1]
}

func mappingGet(n *yaml.Node, key string) string {
	if n == nil || n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1].Value
		}
	}
	return ""
}
