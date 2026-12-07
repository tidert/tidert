package llm

import "testing"

func TestStripFieldLabel(t *testing.T) {
	r := &ChatResponse{Content: "content: Je lance mes trois spécialistes.", ToolCalls: []ChatToolCall{{Name: "agent_spawn.agent"}}}
	NormalizeTextToolCalls(r)
	if r.Content != "Je lance mes trois spécialistes." {
		t.Fatalf("got %q", r.Content)
	}
	for _, keep := range []string{"Le content: est vide", "contents of the file", "Content-Type: json"} {
		if got := stripFieldLabel(keep); got != keep {
			t.Fatalf("%q must stay untouched, got %q", keep, got)
		}
	}
}
