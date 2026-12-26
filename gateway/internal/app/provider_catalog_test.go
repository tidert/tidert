package app

import (
	"encoding/json"
	"testing"
)

func TestProviderCatalog_ListsReadyProvidersAndWhichAreAdded(t *testing.T) {
	g := newGateway(t, nil)
	read := func() map[string]map[string]any {
		code, out := g.do("GET", "/admin/providers/catalog", nil, g.adminAuth...)
		var body struct {
			Providers []map[string]any `json:"providers"`
		}
		if code != 200 || json.Unmarshal(out, &body) != nil {
			t.Fatalf("%d %s", code, out)
		}
		m := map[string]map[string]any{}
		for _, p := range body.Providers {
			m[p["slug"].(string)] = p
		}
		return m
	}
	before := read()
	groq := before["groq"]
	if len(before) < 40 || groq["added"] != false || groq["base_url"] != "https://api.groq.com/openai/v1" || groq["env_var"] != "GROQ_API_KEY" {
		t.Fatalf("catalogue: %d entries, groq %v", len(before), groq)
	}
	g.admin("POST", "/admin/providers", map[string]any{"slug": "groq", "name": groq["name"], "base_url": groq["base_url"], "compat": groq["compat"], "auth_type": "api_key"})
	if read()["groq"]["added"] != true {
		t.Fatal("an added provider must say so")
	}
}
