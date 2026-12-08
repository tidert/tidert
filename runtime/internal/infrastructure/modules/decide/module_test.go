package decide

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	decidesvc "github.com/fluxrt/fluxrt/runtime/internal/application/decide"
)

func TestEvaluate_AFailureNeverBreaksTheAgentsTurn(t *testing.T) {
	decidesvc.Configure("http://127.0.0.1:1", "jev", 300*time.Millisecond)
	m := New()
	raw, _ := json.Marshal(map[string]any{"state": "Help", "questions": map[string]any{"urgent": map[string]any{"type": "noul", "instructions": "Urgent?"}}})
	start := time.Now()
	res, err := m.Invoke(context.Background(), "evaluate", raw)
	if err != nil {
		t.Fatalf("a failed decision is a tool result, never a Go error: %v", err)
	}
	if res.Success || res.Error == "" {
		t.Fatalf("the agent is told the decision is unavailable: %+v", res)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("an unreachable model is given up fast: %s", time.Since(start))
	}
}
