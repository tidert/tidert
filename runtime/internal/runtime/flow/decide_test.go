package flow

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/decide"
)

func decideNode() schema.FlowNode {
	return schema.FlowNode{ID: "tri", Type: "decide", Params: map[string]any{
		"state": "{{event.message}}",
		"questions": map[string]any{
			"kind":   map[string]any{"type": "choice", "instructions": "What is it?", "criteria": map[string]any{"client": "a customer", "spam": "junk"}},
			"urgent": map[string]any{"type": "noul", "instructions": "Urgent?"},
		},
	}}
}

func TestDecideNode_AnswersBecomeRouteFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"kind":{"type":"choice","choice":"client","confidence":0.9},"urgent":{"type":"noul","noul":0.8}}}`))
	}))
	defer srv.Close()
	decide.Configure(srv.URL, "jev", time.Second)
	fc := newContext(map[string]any{"message": "Je veux un devis pour 150 mignardises"}, nil)
	res := (&Runner{}).execDecide(context.Background(), decideNode(), fc, runInput{})
	if res.status != "completed" {
		t.Fatalf("the node completes: %+v", res)
	}
	if v, _ := fc.Lookup([]string{"kind"}); v != "client" {
		t.Fatalf("a route can test kind == 'client': %v", v)
	}
	if v, _ := fc.Lookup([]string{"urgent"}); v != 0.8 {
		t.Fatalf("a route can test urgent > 0.7: %v", v)
	}
	if v, _ := fc.Lookup([]string{"tri", "decided"}); v != true {
		t.Fatalf("tri.decided is true: %v", v)
	}
}

func TestDecideNode_AnOutageFallsThroughToTheDefaultRouteAtOnce(t *testing.T) {
	decide.Configure("http://127.0.0.1:1", "jev", 300*time.Millisecond)
	fc := newContext(map[string]any{"message": "x"}, nil)
	start := time.Now()
	res := (&Runner{}).execDecide(context.Background(), decideNode(), fc, runInput{})
	if res.status != "completed" {
		t.Fatalf("an outage never fails the flow: %+v", res)
	}
	if v, _ := fc.Lookup([]string{"decided"}); v != false {
		t.Fatalf("decided is false so only the default route matches: %v", v)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("no waiting on a dead model: %s", time.Since(start))
	}
}
