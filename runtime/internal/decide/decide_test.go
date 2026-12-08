package decide

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

var urgent = map[string]Question{"urgent": {Type: "noul", Instructions: "Is it urgent?"}}

func TestDecide_CallsTheGatewayAsTheUserAndReadsTheAnswers(t *testing.T) {
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		_, _ = w.Write([]byte(`{"model":"jev","answers":{"urgent":{"type":"noul","noul":0.9}},"usage":{"input_tokens":10,"output_tokens":2}}`))
	}))
	defer srv.Close()
	Configure(srv.URL+"/v1", "jev", 0)
	res, err := Default().Decide(llm.WithUserJWT(context.Background(), "tok"), "", "Help, it's broken", urgent)
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok" || path != "/v1/decisions" || res.Answers["urgent"]["noul"] != 0.9 {
		t.Fatalf("user-billed call to /v1/decisions with its answers: %s %s %+v", auth, path, res)
	}
}

func TestDecide_ASlowModelNeverHoldsTheChain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	Configure(srv.URL, "jev", 200*time.Millisecond)
	start := time.Now()
	if _, err := Default().Decide(context.Background(), "", "x", urgent); err == nil {
		t.Fatal("a timeout is an error the caller can skip")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("a slow model is abandoned at the timeout, took %s", time.Since(start))
	}
}

func TestDecide_AfterRepeatedFailuresItAnswersUnavailableAtOnce(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	Configure(srv.URL, "jev", time.Second)
	for i := 0; i < breakerThreshold; i++ {
		_, _ = Default().Decide(context.Background(), "", "x", urgent)
	}
	start := time.Now()
	_, err := Default().Decide(context.Background(), "", "x", urgent)
	if !errors.Is(err, ErrUnavailable) || time.Since(start) > 10*time.Millisecond {
		t.Fatalf("the breaker answers unavailable instantly: %v in %s", err, time.Since(start))
	}
	if hits.Load() != breakerThreshold {
		t.Fatalf("no call reaches a failing model while the breaker is open: %d", hits.Load())
	}
}

func TestDecide_BadQuestionsAreRefusedBeforeAnyCall(t *testing.T) {
	Configure("http://127.0.0.1:1", "jev", time.Second)
	if _, err := Default().Decide(context.Background(), "", "x", map[string]Question{"q": {Type: "essay", Instructions: "?"}}); err == nil {
		t.Fatal("unknown question type is refused")
	}
}

func TestDecide_OneUsersQuotaErrorNeverCutsDecisionsForEveryone(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "quota", http.StatusPaymentRequired)
	}))
	defer srv.Close()
	Configure(srv.URL, "jev", time.Second)
	for i := 0; i < breakerThreshold+2; i++ {
		_, err := Default().Decide(context.Background(), "", "x", urgent)
		if errors.Is(err, ErrUnavailable) {
			t.Fatal("a caller-side refusal does not open the shared breaker")
		}
	}
	if hits.Load() != breakerThreshold+2 {
		t.Fatalf("every call still reaches the gateway: %d", hits.Load())
	}
}
