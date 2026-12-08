package meta

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

type fakeFunctions struct{ got FunctionRequest }

func (f *fakeFunctions) RunFunction(_ context.Context, req FunctionRequest) (FunctionResult, error) {
	f.got = req
	if req.Name == "fails" {
		return FunctionResult{Failed: true, Reason: "out of stock"}, nil
	}
	return FunctionResult{Output: map[string]any{"price": 3000}}, nil
}

func TestFunctionCallsReachTheBridge(t *testing.T) {
	f := &fakeFunctions{}
	m := &MetaDispatcher{Functions: f}
	out := m.Dispatch(context.Background(), runtime.ToolInvocation{Name: "context_builder__fn_delivery_quote", AppID: "acme", Args: map[string]any{"city": "Douala"}})
	if out.Status == "errored" || f.got.Name != "delivery_quote" || f.got.AppID != "acme" {
		t.Fatalf("outcome %+v, request %+v", out, f.got)
	}
	if len(out.Parts) == 0 || !strings.Contains(out.Parts[0].Text, `"price":3000`) {
		t.Fatalf("the agent reads the JSON output: %+v", out.Parts)
	}
	if out := m.Dispatch(context.Background(), runtime.ToolInvocation{Name: "context_builder.fn_fails"}); out.Status != "errored" || !strings.Contains(out.Error, "out of stock") {
		t.Fatalf("a thrown error reaches the agent: %+v", out)
	}
}
