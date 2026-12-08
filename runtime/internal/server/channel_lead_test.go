package server

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestLeadPlaybook_GivesTheLeadWhatItNeedsToRunTheChannel(t *testing.T) {
	team := &schema.ChannelBlock{Entry: "jade", Members: []schema.ChannelMember{{Handle: "jade"}, {Handle: "lina"}}}
	got := channelLeadPlaybook(team)
	for _, want := range []string{"# Leading this channel", "tasks.create", "scheduler.schedule", channelRuleMarker, "Never announce a limit"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the lead playbook covers %q:\n%s", want, got)
		}
	}
	solo := channelLeadPlaybook(&schema.ChannelBlock{Entry: "jade", Members: []schema.ChannelMember{{Handle: "jade"}}})
	if strings.Contains(solo, "tasks.create") {
		t.Fatal("a lead alone in its channel is not told to delegate")
	}
	if !strings.Contains(strings.Join(leadModules, ","), "scheduler") {
		t.Fatal("the lead gets the scheduler")
	}
}

func TestScheduledWake_IsFramedAsTheLeadsOwnReminder(t *testing.T) {
	if !isScheduledWake(map[string]any{"adapter": "cron", "provider": "sched-3354eac4"}) {
		t.Fatal("a scheduler reminder is recognised")
	}
	if isScheduledWake(map[string]any{"adapter": "cron", "provider": "heartbeat.1f19"}) || isScheduledWake(nil) {
		t.Fatal("an app's own cron or a plain message is not a channel reminder")
	}
	if got := channelReminderFraming("Vérifie le four"); !strings.Contains(got, "do not pass") || !strings.HasSuffix(got, "Vérifie le four") {
		t.Fatalf("the reminder keeps its words and tells the member to post it: %q", got)
	}
}
