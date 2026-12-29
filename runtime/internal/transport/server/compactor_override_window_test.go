package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/contextcompact"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestCompactor_ModelOverrideRespectsRuntimeContextBudgetCap(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "override-cap"

	// App declares runtime.context.max_tokens = 200_000 (like Nzela Code),
	// while session has EntryModelWindow = 1_048_576 and a user model override.
	apps := &fakeApps{app: &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Runtime: &schema.RuntimeBlock{
			Context: &schema.ContextConfig{
				MaxTokens: 200_000,
				Strategy:  schema.ContextStrategySummarize,
			},
		},
		Agents: []schema.Agent{{
			ID: "main",
			Brain: schema.Brain{
				Provider: "openai",
				Model:    "z-ai/glm-5.3-flash",
			},
		}},
	}}}
	llm := &fakeLLM{reply: "# HANDOFF\n\n## KEY FACTS\n- Model override budget respected."}
	c := newContextCompactor(bus, apps, llm, discardLog())
	c.modelWindow = func(string) int { return 1_048_576 }

	addEv := func(ev sessionstore.Event) {
		ev.SessionID, ev.AppID, ev.UserID = sid, "tidecode", "u"
		if _, err := bus.AppendDurable(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	addEv(sessionstore.Event{
		Type: sessionstore.EventSessionStarted,
		Meta: &sessionstore.MetaPayload{
			EntryAgent:       "main",
			MaxContextTokens: 1_048_576,
		},
	})
	addEv(sessionstore.Event{
		Type: sessionstore.EventModelChanged,
		Meta: &sessionstore.MetaPayload{
			AgentID:          "main",
			Model:            "deepseek/deepseek-v4.1-flash",
			MaxContextTokens: 1_048_576,
		},
	})

	// Seed ~220k tokens across 40 exchanges (exceeding 200k limit, well below 30% of 1M).
	chunk := strings.Repeat("token_payload ", 5500)
	for i := 0; i < 40; i++ {
		addEv(sessionstore.Event{
			Type:    sessionstore.EventUserMessage,
			Message: &sessionstore.MessagePayload{Role: "user", Content: fmt.Sprintf("step %d", i)},
		})
		addEv(sessionstore.Event{
			Type:    sessionstore.EventAssistantMessage,
			Message: &sessionstore.MessagePayload{Role: "assistant", Content: chunk},
		})
	}

	ctx := contextcompact.WithCause(context.Background(), contextcompact.Cause{
		Reason:   contextcompact.CauseThreshold,
		Measured: 225_000,
		Trigger:  182_904,
		Limit:    195_904,
	})
	if err := c.CompactSession(ctx, sid, "summarize", 6); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}

	snap := mustSnap(t, bus, sid)
	if snap.ContextCompaction == nil || snap.ContextCompaction.CutoffSeq == 0 {
		t.Fatal("expected compaction to fire at 225k against 200k runtime cap, got nil compaction")
	}
	after := viewTokens(snap, "deepseek/deepseek-v4.1-flash")
	if after > 80_000 {
		t.Fatalf("expected post-compaction message tokens <= 80k (~30%% of 200k), got %d", after)
	}
}

func TestCompactor_GiantSingleTurnPinsInstructionAndCompactsMidTurn(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "giant-single-turn"

	apps := &fakeApps{app: &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Runtime: &schema.RuntimeBlock{
			Context: &schema.ContextConfig{
				MaxTokens: 20_000,
				Strategy:  schema.ContextStrategySummarize,
			},
		},
		Agents: []schema.Agent{{
			ID:    "main",
			Brain: schema.Brain{Provider: "fake", Model: "gpt-4o"},
		}},
	}}}
	llm := &fakeLLM{reply: "# HANDOFF\n\n## KEY FACTS\n- Built and tested service."}
	c := newContextCompactor(bus, apps, llm, discardLog())
	c.modelWindow = func(string) int { return 20_000 }
	// Note: c.pin is intentionally left false (default) to verify automatic single-turn pinning under pressure.

	e6Append(t, bus, sid, "user", "BUILD_COMPLETE_SAAS_WITH_TESTS")
	for i := 0; i < 20; i++ {
		e6Append(t, bus, sid, "assistant", fmt.Sprintf("tool step %d ", i)+strings.Repeat("output ", 800))
	}

	ctx := contextcompact.WithCause(context.Background(), contextcompact.Cause{
		Reason:   contextcompact.CauseThreshold,
		Measured: 22_000,
		Trigger:  14_314,
		Limit:    15_904,
	})
	if err := c.CompactSession(ctx, sid, "summarize", 4); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}

	snap := mustSnap(t, bus, sid)
	cc := snap.ContextCompaction
	if cc == nil || cc.CutoffSeq == 0 {
		t.Fatal("expected giant single-turn pressure to compact mid-turn with pinned instruction")
	}
	if len(cc.PinnedSeqs) == 0 {
		t.Fatal("expected user instruction to be pinned when cutoff entered active turn")
	}
	view := ctx9View(snap)
	foundInstruction := false
	for _, m := range view {
		if m.Role == "user" && strings.Contains(m.Content, "BUILD_COMPLETE_SAAS_WITH_TESTS") {
			foundInstruction = true
		}
	}
	if !foundInstruction {
		t.Fatal("pinned user instruction was lost from model view")
	}
}
