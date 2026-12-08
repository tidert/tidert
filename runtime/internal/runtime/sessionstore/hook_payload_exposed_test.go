package sessionstore

import "testing"

// eventPayload's switch had a case for every payload type except ev.Hook,
// so hook_fired events always serialized with payload: null - the hook_id,
// action, and error fields were durably written but never visible through
// the events/history API (or anything downstream of it). Caught while
// live-verifying the .frc hook-params fix on hook-stress-h20: the probe
// script needed to read a hook_fired event's error field and found it
// always empty, even before the action itself was confirmed working.
func TestBuildEvents_HookFiredPayloadIsExposed(t *testing.T) {
	events := []Event{{
		Seq:  1,
		Type: EventHookFired,
		Hook: &HookPayload{
			HookID: "h20-bare-action-name",
			Event:  "turn_end",
			Action: "module_action",
			Error:  "context canceled",
		},
	}}
	resp := BuildEvents(events, ViewOptions{IncludePayload: true})
	if len(resp.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(resp.Events))
	}
	pl, ok := resp.Events[0].Payload.(*HookPayload)
	if !ok || pl == nil {
		t.Fatalf("hook_fired payload = %#v, want *HookPayload", resp.Events[0].Payload)
	}
	if pl.HookID != "h20-bare-action-name" || pl.Error != "context canceled" {
		t.Errorf("hook payload = %+v, want hook_id/error preserved", pl)
	}
}
