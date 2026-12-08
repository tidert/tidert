package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextsvc"
	"github.com/fluxrt/fluxrt/runtime/internal/application/tokencount"
)

func TestTokenCount_AModelTheGatewayCannotCountIsNotAskedAgain(t *testing.T) {
	var calls atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error":"unsupported_compat"}`))
	}))
	defer gw.Close()
	h := &hybridCounter{gateway: tokencount.NewGatewayCounter(gw.Client()), gatewayURL: gw.URL}
	auth := contextsvc.Auth{UserJWT: "jwt"}
	for i := 0; i < 5; i++ {
		_, _ = h.CountEach(context.Background(), []string{"hello"}, "generic", "mimo-v2.5-free", auth)
	}
	if calls.Load() != 1 {
		t.Fatalf("the gateway is asked once, then remembered as unable to count this model, got %d calls", calls.Load())
	}
	_, _ = h.CountEach(context.Background(), []string{"hello"}, "generic", "another-model", auth)
	if calls.Load() != 2 {
		t.Fatalf("another model is still asked, got %d calls", calls.Load())
	}
}
