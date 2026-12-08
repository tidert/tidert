package catalog

import (
	"context"
	"encoding/json"
	"testing"
)

func TestSearchConnectors_UsesResolverAndTagsMcpFallback(t *testing.T) {
	// Inject a fake hub so the test never hits the network.
	Setup(Resolvers{
		SearchConnectors: func(_ context.Context, q string) ([]Connector, error) {
			if q == "gmail" {
				return []Connector{{ID: "gmail", DisplayName: "Gmail", Description: "email", Category: "communication", AuthType: "oauth2"}}, nil
			}
			return nil, nil
		},
	})
	defer Setup(Resolvers{}) // reset

	m := New()

	// A match returns the connector with its real id + auth, and a note steering
	// toward pieces (not MCP).
	r, err := m.Invoke(context.Background(), "search_connectors", json.RawMessage(`{"query":"gmail"}`))
	if err != nil || !r.Success {
		t.Fatalf("search: err=%v success=%v", err, r.Success)
	}
	d, _ := r.Data.(map[string]any)
	cs, _ := d["connectors"].([]map[string]any)
	if len(cs) != 1 || cs[0]["id"] != "gmail" || cs[0]["auth_type"] != "oauth2" {
		t.Fatalf("expected the gmail connector with oauth2, got %v", cs)
	}
	if note, _ := d["note"].(string); !containsSub(note, "`connector` module") || containsSub(note, "pieces") {
		t.Fatalf("a match should steer toward the connector module, never the retired pieces one, got %q", note)
	}

	// No match points at the mcp module as the fallback.
	r2, _ := m.Invoke(context.Background(), "search_connectors", json.RawMessage(`{"query":"nothing"}`))
	d2, _ := r2.Data.(map[string]any)
	if note, _ := d2["note"].(string); !containsSub(note, "mcp") {
		t.Fatalf("no match should mention mcp as the fallback, got %q", note)
	}
}

func TestSearchConnectors_UnwiredIsHonest(t *testing.T) {
	Setup(Resolvers{}) // no resolver
	m := New()
	r, _ := m.Invoke(context.Background(), "search_connectors", json.RawMessage(`{"query":"x"}`))
	if r.Success {
		t.Fatal("with no hub wired, search must fail cleanly, not fabricate connectors")
	}
}

func TestListModels_UsesResolverAndIsHonest(t *testing.T) {
	Setup(Resolvers{
		ListModels: func(_ context.Context) ([]GatewayModel, error) {
			return []GatewayModel{{ID: "mimo-v2.5-free", Kind: "chat", ContextToken: 128000}}, nil
		},
	})
	defer Setup(Resolvers{})
	m := New()
	r, err := m.Invoke(context.Background(), "list_models", nil)
	if err != nil || !r.Success {
		t.Fatalf("list_models: err=%v success=%v", err, r.Success)
	}
	d, _ := r.Data.(map[string]any)
	ms, _ := d["models"].([]map[string]any)
	if len(ms) != 1 || ms[0]["id"] != "mimo-v2.5-free" || ms[0]["kind"] != "chat" {
		t.Fatalf("expected the real gateway model, got %v", ms)
	}
	// unwired -> honest failure, never a fabricated model
	Setup(Resolvers{})
	if r2, _ := m.Invoke(context.Background(), "list_models", nil); r2.Success {
		t.Fatal("with no gateway wired, list_models must fail cleanly")
	}
}
