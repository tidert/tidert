package integration_test

import (
	"fmt"
	"net/http"
	"testing"
)

// A runtime with no identity provider (local, the quickstart, a benchmark) still
// serves the public API: a customer named by Runtime-User opens a conversation
// with the agent its owner installed, and goes on with it.
func TestPublicAPI_ACustomerConversesWithTheOwnersAgentWithoutAnIdentityProvider(t *testing.T) {
	g := newHotPathRig(t, true)
	key := g.publishedKey(t)
	customer := map[string]string{"Authorization": "Bearer " + key, "Runtime-User": "customer-1"}
	var opened struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	g.call(t, http.MethodPost, "/v1/conversations", customer, map[string]any{"agent": "hot-path", "message": "hi", "wait": 30}, &opened)
	if opened.Status != "completed" || opened.ID == "" {
		t.Fatalf("the first turn: %+v", opened)
	}
	var next struct {
		Status string `json:"status"`
	}
	g.call(t, http.MethodPost, "/v1/conversations/"+opened.ID+"/messages", customer, map[string]any{"content": "and then?", "wait": 30}, &next)
	if next.Status != "completed" {
		t.Fatalf("the second turn: %+v", next)
	}
	other := map[string]string{"Authorization": "Bearer " + key, "Runtime-User": "customer-2"}
	req, _ := http.NewRequest(http.MethodGet, g.base+"/v1/conversations/"+opened.ID, nil)
	for k, v := range other {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("another customer read the conversation: %d", res.StatusCode)
	}
}

// A product calls the public API from its server: every one of its customers
// comes from that one address. The per-address limit is for browsers; a secret
// key, which never leaves a server, is limited per key and per customer instead.
func TestPublicAPI_CustomersOfOneServerAreNotCappedByItsAddress(t *testing.T) {
	t.Setenv("FLUXRT_VISITOR_MESSAGES_PER_IP_HOUR", "2")
	g := newHotPathRig(t, true)
	key := g.publishedKey(t)
	for i := range 4 {
		customer := map[string]string{"Authorization": "Bearer " + key, "Runtime-User": fmt.Sprintf("server-customer-%d", i)}
		var out struct {
			Status string `json:"status"`
		}
		g.call(t, http.MethodPost, "/v1/conversations", customer, map[string]any{"agent": "hot-path", "message": "hi", "wait": 30}, &out)
		if out.Status != "completed" {
			t.Fatalf("customer %d: %+v", i, out)
		}
	}
}
