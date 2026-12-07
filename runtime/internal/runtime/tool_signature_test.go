package runtime

import "testing"

func TestToolSignature_HTTPRequestDistinguishesMethod(t *testing.T) {
	get := toolSignature("http", "request", map[string]any{"method": "GET", "url": "https://api.example.com/data"})
	del := toolSignature("http", "request", map[string]any{"method": "DELETE", "url": "https://api.example.com/data"})
	if get == del {
		t.Fatalf("GET and DELETE against the same URL must not share a signature, both got %q", get)
	}
}

func TestToolSignature_MethodIsCaseNormalized(t *testing.T) {
	a := toolSignature("http", "request", map[string]any{"method": "get", "url": "https://api.example.com/data"})
	b := toolSignature("http", "request", map[string]any{"method": "GET", "url": "https://api.example.com/data"})
	if a != b {
		t.Fatalf("method casing must not create distinct signatures for the same request: %q vs %q", a, b)
	}
}

func TestToolSignature_NoMethodArgUnaffected(t *testing.T) {
	sig := toolSignature("http", "get", map[string]any{"url": "https://api.example.com/data"})
	if sig != "http.get:https://api.example.com/data" {
		t.Fatalf("a tool with no method arg must keep its existing signature shape, got %q", sig)
	}
}

func TestIsToolAllowed_ApproveAlwaysOnOneMethodDoesNotCoverAnother(t *testing.T) {
	e := &Engine{}
	e.addAllowedSig("s1", toolSignature("http", "request", map[string]any{"method": "GET", "url": "https://api.example.com/data"}))

	if !e.isToolAllowed("s1", "http", "request", map[string]any{"method": "GET", "url": "https://api.example.com/data"}) {
		t.Fatal("the exact approved GET call must be allowed")
	}
	if e.isToolAllowed("s1", "http", "request", map[string]any{"method": "DELETE", "url": "https://api.example.com/data"}) {
		t.Fatal("approving GET must not silently approve DELETE against the same URL")
	}
}
