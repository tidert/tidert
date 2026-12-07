package web

import "testing"

func TestDefaults_EveryAgentSearchesWithBraveAndFallsBackToDuckDuckGo(t *testing.T) {
	m := &Module{}
	m.apply(Config{})
	cfg, _, _, _ := m.snapshot()
	if cfg.SearchBackend != "brave" || cfg.SearchFallback != "duckduckgo" {
		t.Fatalf("backend=%q fallback=%q, want brave then duckduckgo", cfg.SearchBackend, cfg.SearchFallback)
	}
	if cfg.APIKeys["brave_env"] != "BRAVE_SEARCH_API_TOKEN" {
		t.Fatalf("the Brave key must be read from BRAVE_SEARCH_API_TOKEN, got %v", cfg.APIKeys)
	}
	m.apply(Config{SearchBackend: "tavily"})
	if cfg, _, _, _ := m.snapshot(); cfg.SearchBackend != "tavily" {
		t.Fatalf("an agent that picks its engine keeps it, got %q", cfg.SearchBackend)
	}
}

func TestDefaults_StockPhotosAreSearchedWithThePexelsKeyOfTheEnvironment(t *testing.T) {
	m := &Module{}
	m.apply(Config{})
	if cfg, _, _, _ := m.snapshot(); cfg.APIKeys["pexels_key_env"] != "PEXELS_API_KEY" {
		t.Fatalf("the Pexels key must be read from PEXELS_API_KEY, got %v", cfg.APIKeys)
	}
	m.apply(Config{APIKeys: map[string]string{"pexels_key_env": "MY_PEXELS"}})
	if cfg, _, _, _ := m.snapshot(); cfg.APIKeys["pexels_key_env"] != "MY_PEXELS" {
		t.Fatalf("a configured variable is kept, got %v", cfg.APIKeys)
	}
	m.apply(Config{APIKeys: map[string]string{"pexels_key": "literal"}})
	if cfg, _, _, _ := m.snapshot(); cfg.APIKeys["pexels_key_env"] != "" {
		t.Fatalf("a literal key is never overridden by the default, got %v", cfg.APIKeys)
	}
}
