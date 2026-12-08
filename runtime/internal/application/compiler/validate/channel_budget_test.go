package validate

import (
	"slices"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func channelWithBudget(b *schema.MemberBudget) *schema.AppDefinition {
	return &schema.AppDefinition{Channel: &schema.ChannelBlock{
		Entry:   "jade",
		Members: []schema.ChannelMember{{Handle: "jade", AppID: "chat", Budget: b}},
	}}
}

func TestChannelBudget_AValidPolicyCompiles(t *testing.T) {
	for _, b := range []*schema.MemberBudget{
		nil,
		{USD: 25},
		{USD: 25, Days: 90, AlertPercent: 100, OnLimit: schema.BudgetNotifyOnly, AppliesTo: []string{"tasks", "reviews", "messages"}},
		{USD: 0},
	} {
		if paths := errPaths(runMode(channelWithBudget(b))); len(paths) > 0 {
			t.Fatalf("%+v rejected: %v", b, paths)
		}
	}
}

func TestChannelBudget_EveryBadValueIsNamed(t *testing.T) {
	cases := map[string]*schema.MemberBudget{
		"channel.members.0.budget.usd":           {USD: -1},
		"channel.members.0.budget.days":          {USD: 5, Days: 91},
		"channel.members.0.budget.alert_percent": {USD: 5, AlertPercent: 120},
		"channel.members.0.budget.on_limit":      {USD: 5, OnLimit: "explode"},
		"channel.members.0.budget.applies_to.1":  {USD: 5, AppliesTo: []string{"tasks", "coffee"}},
	}
	for want, b := range cases {
		if paths := errPaths(runMode(channelWithBudget(b))); !slices.Contains(paths, want) {
			t.Fatalf("%s not reported: %v", want, paths)
		}
	}
}

func TestChannelBudget_DefaultsAreFilledIn(t *testing.T) {
	n := (&schema.MemberBudget{USD: 3}).Normalized()
	if n.Days != 30 || n.AlertPercent != 80 || n.OnLimit != schema.BudgetPauseNew || !n.Covers("tasks") || !n.Covers("reviews") || n.Covers("messages") {
		t.Fatalf("defaults: %+v", n)
	}
	n = (&schema.MemberBudget{USD: 3, AppliesTo: []string{}}).Normalized()
	if n.Covers("tasks") {
		t.Fatal("an explicit empty list covers nothing")
	}
}
