package config

import (
	"reflect"
	"testing"
)

// TestParseJSONStringList_AcceptsAllRealisticFormats covers the actual
// inputs we've seen on prod / dev — including the bash-strips-quotes
// case that caused a silent 401 on every dashboard call.
func TestParseJSONStringList_AcceptsAllRealisticFormats(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"whitespace only", "   ", nil},
		{"single value", "https://auth.example.com", []string{"https://auth.example.com"}},
		{"csv", "https://a,https://b", []string{"https://a", "https://b"}},
		{"json array", `["https://auth.example.com"]`, []string{"https://auth.example.com"}},
		{"json array multi", `["a","b","c"]`, []string{"a", "b", "c"}},
		{
			"bash-stripped JSON (no inner quotes)",
			"[https://auth.example.com]",
			[]string{"https://auth.example.com"},
		},
		{
			"bash-stripped JSON multi",
			"[https://a,https://b,https://c]",
			[]string{"https://a", "https://b", "https://c"},
		},
		{
			"csv with stray double quotes",
			`"a","b"`,
			[]string{"a", "b"},
		},
		{
			"csv with whitespace",
			" a , b , c ",
			[]string{"a", "b", "c"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseJSONStringList(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseJSONStringList(%q) = %v want %v", tc.in, got, tc.want)
			}
		})
	}
}
