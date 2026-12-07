package credentials

import "testing"

// "Use Ollama if it is available" has to mean picking it and pressing save: the
// catalogue carries the local address so an empty form still stores something
// usable.

func TestOllamaIsInTheCatalogueWithALocalDefault(t *testing.T) {
	var found bool
	for _, p := range Catalog() {
		if p.ID != "ollama" {
			continue
		}
		found = true
		if p.Category != "llm" {
			t.Errorf("category = %q, want llm", p.Category)
		}
		if len(p.Fields) == 0 || p.Fields[0].Name != "base_url" {
			t.Fatalf("expected a base_url field, got %+v", p.Fields)
		}
		if p.Fields[0].Default == "" {
			t.Error("base_url has no default, so the form is not one click")
		}
	}
	if !found {
		t.Fatal("no ollama entry in the catalogue")
	}
}

func TestEmptyFormGetsTheCatalogueDefault(t *testing.T) {
	got := applyFieldDefaults("ollama", nil)
	if got["base_url"] != ollamaDefaultBaseURL {
		t.Fatalf("base_url = %q, want %q", got["base_url"], ollamaDefaultBaseURL)
	}
	if !HasFieldDefaults("ollama") {
		t.Error("ollama should report having defaults")
	}
	if HasFieldDefaults("openai") {
		t.Error("openai has no defaults to fill")
	}
}

func TestAnExplicitURLIsNotOverwritten(t *testing.T) {
	got := applyFieldDefaults("ollama", map[string]string{"base_url": "http://box:11434"})
	if got["base_url"] != "http://box:11434" {
		t.Fatalf("base_url = %q, want the value the user typed", got["base_url"])
	}
}
