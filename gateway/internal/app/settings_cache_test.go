package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func (g *gateway) setSetting(key string, value any) (int, []byte) {
	return g.do("PUT", "/admin/settings/runtime", map[string]any{"key": key, "value": value}, g.adminAuth...)
}

func (g *gateway) chatHeaders(body map[string]any) (int, http.Header) {
	g.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(g.url+"/v1/chat/completions", "application/json", bytes.NewReader(b))
	if err != nil {
		g.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header
}

func TestSettings_TheResponseCacheSwitchTurnsTheCacheOffAndOn(t *testing.T) {
	up := newUpstream(t)
	g := newGateway(t, nil)
	g.route(up, "m1", "up-model")
	up.reply = jsonReply("hello")
	t.Cleanup(func() { g.setSetting("cache_enabled", true) })
	body := chatOf("same question")
	body["temperature"] = 0

	g.chatHeaders(body)
	if _, h := g.chatHeaders(body); h.Get("X-Runtime-Cache") != "hit" || up.count() != 1 {
		t.Fatalf("cache on: header %q, upstream got %d calls", h.Get("X-Runtime-Cache"), up.count())
	}

	if code, out := g.setSetting("cache_enabled", false); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if _, h := g.chatHeaders(body); h.Get("X-Runtime-Cache") != "" || up.count() != 2 {
		t.Fatalf("cache off: header %q, upstream got %d calls", h.Get("X-Runtime-Cache"), up.count())
	}
	g.chatHeaders(body)
	if up.count() != 3 {
		t.Fatalf("cache off still stored an answer: upstream got %d calls", up.count())
	}

	g.setSetting("cache_enabled", true)
	g.chatHeaders(body)
	if _, h := g.chatHeaders(body); h.Get("X-Runtime-Cache") != "hit" || up.count() != 4 {
		t.Fatalf("cache back on: header %q, upstream got %d calls", h.Get("X-Runtime-Cache"), up.count())
	}
}

func TestSettings_OnlySettingsThatDoSomethingAreShownAndAccepted(t *testing.T) {
	g := newGateway(t, nil)
	out := g.admin("GET", "/admin/settings/runtime", nil)
	shown := map[string]map[string]any{}
	for _, f := range out["flags"].([]any) {
		m := f.(map[string]any)
		shown[m["key"].(string)] = m
	}
	for _, key := range []string{"cache_enabled", "cache_default_ttl_seconds"} {
		if shown[key] == nil || shown[key]["implemented"] != true {
			t.Fatalf("%s not shown as working: %v", key, shown[key])
		}
	}
	if shown["cache_enabled"]["value"] != true || shown["cache_default_ttl_seconds"]["value"] != float64(300) {
		t.Fatalf("defaults: %v %v", shown["cache_enabled"]["value"], shown["cache_default_ttl_seconds"]["value"])
	}
	for key, f := range shown {
		if f["implemented"] != true {
			t.Fatalf("%s is shown but does nothing", key)
		}
	}
	for _, s := range out["sensitive"].([]any) {
		if d, _ := s.(map[string]any)["description"].(string); bytes.Contains([]byte(d), []byte("SQLAlchemy")) {
			t.Fatalf("description from another program: %s", d)
		}
	}

	for _, bad := range []struct {
		key   string
		value any
	}{
		{"failover_enabled", false},
		{"cache_default_ttl_seconds", 5},
		{"cache_default_ttl_seconds", 90000},
		{"cache_default_ttl_seconds", 30.5},
		{"cache_enabled", "yes"},
	} {
		if code, body := g.setSetting(bad.key, bad.value); code != http.StatusBadRequest {
			t.Fatalf("%s=%v: %d %s", bad.key, bad.value, code, body)
		}
	}
}
