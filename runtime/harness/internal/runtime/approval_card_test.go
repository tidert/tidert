package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/turn"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type cardDispatcher struct {
	answer map[string]any
	asked  []ToolInvocation
	ran    int
}

func (d *cardDispatcher) Dispatch(ctx context.Context, call ToolInvocation) ToolOutcome {
	if !pkgmodule.ApprovalCardAsked(ctx) {
		d.ran++
		return ToolOutcome{Status: "completed"}
	}
	d.asked = append(d.asked, call)
	return ToolOutcome{Status: "completed", Metadata: d.answer}
}

func TestServerApprovalCard_TheCardRidesOnTheApprovalRequest(t *testing.T) {
	sink := &capturingSink{}
	hookEngine := hooks.New([]schema.Hook{{
		ID: "auto", On: schema.HookEventApprovalRequest,
		Condition: schema.HookCondition{Type: schema.CondToolName, Params: map[string]any{"match": []any{"mcp_events.move_doors"}}},
		Action:    schema.HookAction{Type: schema.ActionGate, Params: map[string]any{"reason": "test", "allow": true}},
	}}, hooks.ActionDeps{Sink: sink})
	disp := &cardDispatcher{answer: map[string]any{"approval_card": "card", "text": "Move doors\nDoors · 20:00 → 20:30"}}
	e := &Engine{Sessions: sink, Hooks: staticHookSource{eng: hookEngine}, ApprovalRegistry: approval.NewRegistry(), Dispatcher: disp}
	tr, err := turn.New(turn.Options{SessionID: "s1", AppID: "a1", Pool: turn.NewPool(turn.PoolConfig{}), Sink: sink, IDGen: func() string { return "turn-1" }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cardCtx, refused := e.serverApprovalCard(ctx, "s1", "a1", "u1", "main", "mcp_events.move_doors", "call-1", "mcp_events", map[string]any{"event": "e1"})
	if refused != nil {
		t.Fatalf("refused: %+v", refused)
	}
	if len(disp.asked) != 1 || disp.asked[0].CallID != "call-1" || disp.ran != 0 {
		t.Fatalf("asked=%+v ran=%d: the card must be asked once, for this call, without running the tool", disp.asked, disp.ran)
	}
	e.awaitApproval(cardCtx, "s1", "a1", "u1", "corr-1", nil, &schema.Agent{ID: "main"}, "mcp_events.move_doors", "call-1", "mcp_events", "move_doors", map[string]any{"event": "e1"}, "needs approval", tr, &TurnInput{AppID: "a1", SessionID: "s1", UserID: "u1"})

	var card any
	for _, ev := range sink.events {
		if ev.Type == sessionstore.EventApprovalRequest && ev.Approval != nil {
			card = ev.Approval.Payload["card"]
		}
	}
	if card != "Move doors\nDoors · 20:00 → 20:30" {
		t.Fatalf("approval request card = %#v", card)
	}
}

func TestServerApprovalCard_ARefusalAnswersTheModelAndAsksNoOne(t *testing.T) {
	disp := &cardDispatcher{answer: map[string]any{"approval_card": "refused", "text": "No event is called unknown."}}
	e := &Engine{Dispatcher: disp}
	_, refused := e.serverApprovalCard(context.Background(), "s1", "a1", "u1", "main", "mcp_events.move_doors", "call-1", "mcp_events", nil)
	if refused == nil || refused.Error != "No event is called unknown." {
		t.Fatalf("refused = %+v", refused)
	}
}

func TestServerApprovalCard_OnlyForMCPTools(t *testing.T) {
	disp := &cardDispatcher{answer: map[string]any{"approval_card": "card", "text": "x"}}
	e := &Engine{Dispatcher: disp}
	ctx, refused := e.serverApprovalCard(context.Background(), "s1", "a1", "u1", "main", "filesystem.write", "call-1", "filesystem", nil)
	if refused != nil || approvalCardFrom(ctx) != "" || len(disp.asked) != 0 {
		t.Fatal("a built-in tool must never be dispatched for a card")
	}
}
