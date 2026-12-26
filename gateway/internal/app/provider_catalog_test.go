package app

import (
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/gateway/internal/providercatalog"
)

func TestProviderCatalog_ListsOnlyProvenProvidersAndWhichAreAdded(t *testing.T) {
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
	offered := providercatalog.Offered()
	if len(before) != len(offered) {
		t.Fatalf("the catalogue must list exactly the proven providers: %d listed, %d proven", len(before), len(offered))
	}
	for _, p := range providercatalog.All() {
		if _, listed := before[p.Slug]; listed != p.Offered() {
			t.Fatalf("%s: listed %v, proven %v", p.Slug, listed, p.Offered())
		}
	}
	if len(offered) == 0 {
		return
	}
	first := before[offered[0].Slug]
	if first["added"] != false || first["proven"] == nil {
		t.Fatalf("an offered provider carries its proof and is not added yet: %v", first)
	}
	g.admin("POST", "/admin/providers", map[string]any{"slug": first["slug"], "name": first["name"], "base_url": first["base_url"], "compat": first["compat"], "auth_type": "api_key"})
	if read()[offered[0].Slug]["added"] != true {
		t.Fatal("an added provider must say so")
	}
}
