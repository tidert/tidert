package sessionstore

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClientView_AnAppThatHidesItsWorkNeverSendsToolArgumentsOrResults(t *testing.T) {
	prev := WorkHidden
	WorkHidden = func(appID string) bool { return appID == "ava" }
	t.Cleanup(func() { WorkHidden = prev })

	note := `{"counter": 13500, "next_step": "Too low. Say this counter-offer to the customer"}`
	photo := `{"sent": true, "shown": true, "product": "Robe", "image_url": "https://api.fluxrt.dev/api/public/media/a.jpg", "note": "the customer sees the photo now, never paste it"}`
	events := []Event{
		{Type: EventToolCall, AppID: "ava", Tool: &ToolPayload{CallID: "c1", Name: "payments.report_customer", Arguments: map[string]any{"reason": "suspected fraud"}, Status: "running"}},
		{Type: EventToolResult, AppID: "ava", Tool: &ToolPayload{CallID: "c2", Name: "payments.counter_offer", Status: "completed", Parts: []MessagePart{{Type: PartTypeText, Text: note}}, Error: "floor reached"}},
		{Type: EventToolResult, AppID: "ava", Tool: &ToolPayload{CallID: "c3", Name: "payments.send_product_photo", Status: "completed", Parts: []MessagePart{{Type: PartTypeText, Text: photo}}}},
		{Type: EventAssistantMessage, AppID: "ava", Message: &MessagePayload{Role: "assistant", Content: "Voici", Parts: []MessagePart{
			{Type: PartTypeToolCall, ToolCall: &ToolCallSpec{ID: "c1", Name: "payments.tell_owner", Args: map[string]any{"message": "client difficile"}}},
			{Type: PartTypeToolResult, ToolResult: &ToolResultSpec{ToolCallID: "c1", Parts: []MessagePart{{Type: PartTypeText, Text: note}}}},
		}}},
		{Type: EventApprovalRequest, AppID: "ava", Approval: &ApprovalPayload{ID: "a", ToolParams: map[string]any{"amount": 1}, Payload: map[string]any{"x": "secret"}}},
	}
	var sent []string
	for _, ev := range events {
		view, ok := ev.ClientView()
		if !ok {
			t.Fatal("still sent")
		}
		raw, _ := json.Marshal(view)
		sent = append(sent, string(raw))
	}
	all := strings.Join(sent, "\n")
	for _, hidden := range []string{"suspected fraud", "next_step", "13500", "floor reached", "client difficile", "never paste it", "secret", "\"amount\""} {
		if strings.Contains(all, hidden) {
			t.Fatalf("a customer's screen receives %q:\n%s", hidden, all)
		}
	}
	if !strings.Contains(sent[2], "https://api.fluxrt.dev/api/public/media/a.jpg") || !strings.Contains(sent[2], `\"shown\":true`) {
		t.Fatalf("a photo shown to the customer still reaches their screen: %s", sent[2])
	}
	if !strings.Contains(sent[1], "payments.counter_offer") {
		t.Fatal("the screen still knows a step ran")
	}
	if events[1].Tool.Parts[0].Text != note || events[3].Message.Parts[0].ToolCall.Args["message"] != "client difficile" {
		t.Fatal("the stored event is never changed, only what is sent")
	}
	if _, ok := (Event{Type: EventAssistantReasoningDelta, AppID: "ava", Message: &MessagePayload{Reasoning: "the prompt says never under 15 000"}}).ClientView(); ok {
		t.Fatal("the model's reasoning never reaches the screen")
	}
	if view, _ := (Event{Type: EventAssistantMessage, AppID: "ava", Message: &MessagePayload{Role: "assistant", Content: "Voici", Reasoning: "the prompt says never under 15 000"}}).ClientView(); view.Message.Reasoning != "" || view.Message.Content != "Voici" {
		t.Fatal("a reply reaches the screen without its reasoning")
	}
	prevFilter := ReplyFilter
	ReplyFilter = func(_ string, text string) string { return strings.ReplaceAll(text, "Je signale ce client.\n", "") }
	t.Cleanup(func() { ReplyFilter = prevFilter })
	if _, ok := (Event{Type: EventAssistantDelta, AppID: "ava", Message: &MessagePayload{Role: "assistant", Content: "Je sig"}}).ClientView(); ok {
		t.Fatal("a reply is not streamed word by word: it reaches the screen whole, once checked")
	}
	reply := Event{Type: EventAssistantMessage, AppID: "ava", Message: &MessagePayload{Role: "assistant", Content: "Je signale ce client.\nLa robe est à 18 000 F.",
		Parts: []MessagePart{{Type: PartTypeText, Text: "Je signale ce client.\nLa robe est à 18 000 F."}}}}
	if view, _ := reply.ClientView(); view.Message.Content != "La robe est à 18 000 F." || view.Message.Parts[0].Text != "La robe est à 18 000 F." {
		t.Fatalf("a reply reaches the screen through the same check as WhatsApp: %+v", view.Message)
	}
	if reply.Message.Parts[0].Text == "La robe est à 18 000 F." {
		t.Fatal("what is stored is never changed")
	}
	ask := Event{Type: EventApprovalRequest, AppID: "ava", Approval: &ApprovalPayload{ID: "q", Kind: "question", Reason: "Quelle taille ?",
		ToolParams: map[string]any{"amount": 1}, Payload: map[string]any{"choices": []any{"S", "M", "L"}}}}
	if view, _ := ask.ClientView(); view.Approval.Payload["choices"] == nil || view.Approval.ToolParams != nil {
		t.Fatalf("a question keeps what the person must see to answer it, and only that: %+v", view.Approval)
	}
	gate := Event{Type: EventApprovalRequest, AppID: "ava", Approval: &ApprovalPayload{ID: "g", Kind: "tool_call", Payload: map[string]any{"x": "secret"}}}
	if view, _ := gate.ClientView(); view.Approval.Payload != nil {
		t.Fatal("a tool gate never sends its arguments")
	}
	other := Event{Type: EventToolResult, AppID: "coder", Tool: &ToolPayload{CallID: "c", Name: "fs.write", Arguments: map[string]any{"path": "a.go"}, Parts: []MessagePart{{Type: PartTypeText, Text: "ok"}}}}
	if view, _ := other.ClientView(); view.Tool.Arguments["path"] != "a.go" || len(view.Tool.Parts) != 1 {
		t.Fatal("an app that shows its work keeps showing it")
	}
}
