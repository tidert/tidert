package validate

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

var identityHandleRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (v *validator) checkChannel() {
	ch := v.def.Channel
	if ch == nil {
		return
	}
	if len(ch.Members) == 0 {
		v.errf(diagnostic.CodeMissingRequired, "channel.members", "a channel needs at least one member")
		return
	}
	for i := range ch.Members {
		m := ch.Members[i]
		base := fmt.Sprintf("channel.members.%d", i)
		if strings.TrimSpace(m.Handle) == "" {
			v.errf(diagnostic.CodeMissingRequired, base+".handle", "channel member requires a handle")
		}
		if strings.TrimSpace(m.AppID) == "" {
			v.errf(diagnostic.CodeMissingRequired, base+".app_id", "channel member %q requires an app_id", m.Handle)
		}
		if m.Identity != "" && !identityHandleRe.MatchString(m.Identity) {
			v.errf(diagnostic.CodeBadRegex, base+".identity", "channel member %q: identity %q must be a lowercase handle like \"lea\" or \"marc-diallo\"", m.Handle, m.Identity)
		}
		if m.Budget != nil {
			v.checkMemberBudget(base+".budget", m.Handle, m.Budget)
		}
	}
	v.checkUniqueIDs("channel.members", "handle", len(ch.Members), func(i int) string { return ch.Members[i].Handle })
	if e := strings.TrimSpace(ch.Entry); e != "" && !channelHasHandle(ch, e) {
		v.errf(diagnostic.CodeUnknownAgent, "channel.entry", "channel entry %q is not a member handle", e)
	}
}

func channelHasHandle(ch *schema.ChannelBlock, handle string) bool {
	for i := range ch.Members {
		if ch.Members[i].Handle == handle {
			return true
		}
	}
	return false
}

func (v *validator) checkMemberBudget(path, handle string, b *schema.MemberBudget) {
	if b.USD < 0 {
		v.errf(diagnostic.CodeOutOfRange, path+".usd", "channel member %q: budget usd must be 0 (no limit) or more", handle)
	}
	if b.Days < 0 || b.Days > schema.BudgetMaxDays {
		v.errf(diagnostic.CodeOutOfRange, path+".days", "channel member %q: budget days must be between 1 and %d", handle, schema.BudgetMaxDays)
	}
	if b.AlertPercent < 0 || b.AlertPercent > 100 {
		v.errf(diagnostic.CodeOutOfRange, path+".alert_percent", "channel member %q: budget alert_percent must be between 1 and 100", handle)
	}
	if b.OnLimit != "" && !slices.Contains(schema.BudgetActions, b.OnLimit) {
		v.errf(diagnostic.CodeBadEnum, path+".on_limit", "channel member %q: budget on_limit must be one of %s", handle, strings.Join(schema.BudgetActions, ", "))
	}
	for i, a := range b.AppliesTo {
		if !slices.Contains(schema.BudgetActivities, a) {
			v.errf(diagnostic.CodeBadEnum, fmt.Sprintf("%s.applies_to.%d", path, i), "channel member %q: budget applies_to accepts %s", handle, strings.Join(schema.BudgetActivities, ", "))
		}
	}
}
