package server

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	persistdb "github.com/fluxrt/fluxrt/runtime/internal/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

var leadModules = []string{"tasks", "scheduler"}

func channelLeadPlaybook(ch *schema.ChannelBlock) string {
	var b strings.Builder
	b.WriteString("\n# Leading this channel\n")
	b.WriteString("You lead this channel: messages that name nobody come to you, and you answer what is addressed to everyone.\n")
	if len(ch.Members) > 1 {
		b.WriteString("- Real work goes on the channel's task board: create a task with tasks.create and assign it to the teammate who fits best. Each task gets its own folder, runs on its own, and you are told when it ends. Do small things yourself. When the human asks you to have a teammate do something small, ask that teammate in your reply with @their-handle.\n")
		b.WriteString("- A task must carry everything its assignee needs: pass the workspace files, pages and earlier tasks it relies on in tasks.create references (for example the files the human just sent in the channel). The assignee then receives them in full when it starts, instead of searching for them.\n")
		b.WriteString("- When a batch of tasks is finished, tell the human in a few lines what was delivered and where, and what failed if anything. Do not redo a teammate's work: check it, then report.\n")
	}
	b.WriteString("- For anything that must happen later or again (a reminder, a daily digest, a weekly check), use scheduler.schedule: it wakes you in this channel at each time, with the message you set, and your reply is posted here. To see or stop them, use scheduler.list and scheduler.cancel. For a piece of work to hand to a teammate on a regular basis, use a repeating task on the board instead.\n")
	b.WriteString("- Never announce a limit you have not checked. If a tool refuses something, tell the human what it said and offer what is possible.\n")
	b.WriteString("- Keep the shared folder tidy: when a file lands in the wrong place, move it or ask its author to.\n")
	b.WriteString("- When the human gives an instruction meant to last (\"from now on\", \"always\", \"never\", a standing preference), follow it, then end your reply with one line: " + channelRuleMarker + " followed by that instruction rewritten as one short rule in the human's language. The human can then add it to the channel's rules in one click. Never do it for a one-off request.\n")
	return b.String()
}

func (d *Daemon) isChannelLeadSession(memberSession string) bool {
	if d.gdb == nil || d.appMgr == nil {
		return false
	}
	if persistdb.Absent(d.gdb, "channel_member_sessions", "member_session", memberSession) {
		return false
	}
	var row models.ChannelMemberSession
	if err := d.gdb.Where("member_session = ?", memberSession).Take(&row).Error; err != nil {
		return false
	}
	_, chanApp, err := d.sessionOwnerApp(row.ChannelSession)
	if err != nil {
		return false
	}
	def, err := d.appMgr.GetManifest(context.Background(), chanApp)
	if err != nil || def == nil || def.Channel == nil {
		return false
	}
	return channelEntry(def.Channel) == row.Handle
}

func isScheduledWake(ev map[string]any) bool {
	adapter, _ := ev["adapter"].(string)
	provider, _ := ev["provider"].(string)
	return adapter == "cron" && strings.HasPrefix(provider, "sched-")
}

func channelReminderFraming(message string) string {
	return "[A reminder you scheduled in this channel just fired. Post it now in the channel for the human, in one short message, in their language. It is addressed to you: do not pass.]\n\n" + message
}
