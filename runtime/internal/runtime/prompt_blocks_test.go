package runtime

import "testing"

func TestPromptBlocks_JoinLikeTheConcatenationsTheyReplace(t *testing.T) {
	concat := func(parts ...string) string {
		out := ""
		for _, p := range parts {
			if p == "" {
				continue
			}
			if out != "" {
				out += "\n\n" + p
			} else {
				out = p
			}
		}
		return out
	}
	for _, parts := range [][]string{
		{}, {""}, {"base"}, {"", "mode"}, {"base", "", "mode", "workdir\n", "", "extra"}, {"a\n\n", "b"},
	} {
		b := promptBlocks{}
		for _, p := range parts {
			b.add(p)
		}
		if got, want := b.text(), concat(parts...); got != want {
			t.Fatalf("%q: got %q, want %q", parts, got, want)
		}
	}
}
