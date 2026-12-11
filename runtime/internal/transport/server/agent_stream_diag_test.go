package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/application/subagent"
)

func TestAgentLifecycle_ReachesParentStream(t *testing.T) {
	_, bus, rt, _, cleanup := setupBridge(t)
	defer cleanup()

	const root = "sess-root-diag"
	wantRoom := "session:" + root

	am := subagent.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	am.AttachSink(bus)
	am.AttachRunner(resyncStubRunner{toolCalls: 2, tokensIn: 40, tokensOut: 9})

	runID, err := am.Spawn(context.Background(), subagent.SpawnRequest{
		AppID: "app-1", RootSession: root, UserID: "user-A", AgentID: "researcher", Task: "dig",
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := am.Wait(context.Background(), root, runID, 2*time.Second); err != nil {
		t.Fatalf("wait: %v", err)
	}

	var sawSpawn, sawResult bool
	var resultPayload *sessionstore.AgentPayload
	waitUntil(t, func() bool {
		for _, e := range rt.recordedEmits() {
			if e.Room != wantRoom || e.Event != "event" {
				continue
			}
			env, ok := e.Data.(sessionstore.SocketEnvelope)
			if !ok {
				continue
			}
			switch env.Type {
			case string(sessionstore.EventAgentSpawn):
				sawSpawn = true
			case string(sessionstore.EventAgentResult):
				sawResult = true
				if ap, ok := env.Payload.(*sessionstore.AgentPayload); ok {
					resultPayload = ap
				}
			}
		}
		return sawSpawn && sawResult
	}, "bridge emits agent_spawn + agent_result to session:<root>")

	if !sawSpawn {
		t.Error("agent_spawn never emitted to the parent (root) session stream")
	}
	if !sawResult {
		t.Error("agent_result never emitted to the parent (root) session stream")
	}
	if resultPayload == nil {
		t.Fatal("agent_result envelope carried no AgentPayload")
	}
	if resultPayload.RunID != runID {
		t.Errorf("agent_result payload run_id = %q, want %q", resultPayload.RunID, runID)
	}
	if resultPayload.Status != "completed" {
		t.Errorf("agent_result payload status = %q, want completed", resultPayload.Status)
	}
}
