package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// What the runtime does with the shop's tools: list, ask for the card of a
// refund (nothing runs), then refund once the customer approved.
func TestTheShopsToolsActForTheSignedInCustomerOnly(t *testing.T) {
	var err error
	if signingKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mcpHandler())
	defer srv.Close()

	if res, _ := http.Post(srv.URL, "application/json", nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a call without the customer's token must be refused, got %d", res.StatusCode)
	}

	token, err := signUser("alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "runtime", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcpsdk.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: bearer{token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	text := func(res *mcpsdk.CallToolResult) string { return res.Content[0].(*mcpsdk.TextContent).Text }

	card, err := session.CallTool(ctx, &mcpsdk.CallToolParams{Name: "refund_order", Arguments: map[string]any{"order_id": "1043"}, Meta: mcpsdk.Meta{"phase": "approval_card"}})
	if err != nil || card.IsError {
		t.Fatalf("card: %v %+v", err, card)
	}
	if want := "Refund order 1043\nCanvas tote · €18.90 → back to your card"; text(card) != want {
		t.Fatalf("card = %q, want %q", text(card), want)
	}
	if ordersOf("alice")[1].Refunded {
		t.Fatal("asking for the card refunded the order")
	}

	done, err := session.CallTool(ctx, &mcpsdk.CallToolParams{Name: "refund_order", Arguments: map[string]any{"order_id": "1043"}})
	if err != nil || done.IsError || !ordersOf("alice")[1].Refunded {
		t.Fatalf("the approved refund did not run: %v %+v", err, done)
	}

	other, err := session.CallTool(ctx, &mcpsdk.CallToolParams{Name: "refund_order", Arguments: map[string]any{"order_id": "1042"}})
	if err != nil || !other.IsError || ordersOf("bob")[0].Refunded {
		t.Fatalf("Alice must not refund Bob's order: %v %+v", err, other)
	}
}
