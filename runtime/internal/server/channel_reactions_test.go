package server

import (
	"strings"
	"testing"
)

func (c *refsChat) customerReacts(id, emoji, target string) {
	c.post(`{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"PN1"},"contacts":[{"wa_id":"33612345678","profile":{"name":"Léa"}}],"messages":[{"id":"` + id + `","from":"33612345678","type":"reaction","reaction":{"message_id":"` + target + `","emoji":"` + emoji + `"}}]}}]}]}`)
}

func TestChannelReactions_TheAgentKnowsWhatTheCustomerReactedTo(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REFS", "on")
	t.Setenv("FLUXRT_CHANNEL_REACTIONS", "on")
	c := newRefsChat(t)
	c.customerWrites("wamid.r1", "Vous avez la montre verte ?", "")
	c.messages(2)
	c.agentSays("Oui, à 14 000 F. On confirme la commande ?")
	sid := c.session()

	note, answers := c.d.reactionNote(sid, "👍", "wa:wamid.out1")
	if !answers || note != `[the customer reacted 👍 to your message: "Oui, à 14 000 F. On confirme la commande ?"]` {
		t.Fatalf("a reaction to the agent's last message answers it: %q %v", note, answers)
	}
	c.customerReacts("wamid.r2", "👍", "wamid.out1")
	if notes := c.notesWith("reacted 👍"); !strings.Contains(notes, `[the customer reacted 👍 to your message: "Oui, à 14 000 F. On confirme la commande ?"]`) {
		t.Fatalf("the reaction reaches the agent: %q", notes)
	}

	c.customerWrites("wamid.r3", "Et en noir ?", "")
	c.notesWith("Et en noir")
	if _, answers := c.d.reactionNote(sid, "❤️", "wa:wamid.out1"); answers {
		t.Fatal("a reaction to an older message is only a note, the agent does not write again for it")
	}
	if note, _ := c.d.reactionNote(sid, "❤️", "wa:wamid.r1"); note != "[the customer reacted ❤️ to their own message #"+seqOf(c, "Vous avez la montre verte ?")+"]" {
		t.Fatalf("a reaction to their own message names it: %q", note)
	}
	if note, answers := c.d.reactionNote(sid, "😂", "wa:wamid.unknown"); answers || note != "[the customer reacted 😂 to one of the messages]" {
		t.Fatalf("an unknown message is still a note: %q", note)
	}
}

func TestChannelReactions_SwitchedOffAReactionIsIgnoredAsBefore(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REACTIONS", "")
	c := newRefsChat(t)
	c.customerWrites("wamid.o1", "Bonjour", "")
	n := len(c.messages(1))
	c.customerReacts("wamid.o2", "👍", "wamid.o1")
	c.customerWrites("wamid.o3", "Vous êtes là ?", "")
	msgs := c.messages(n + 1)
	for _, m := range msgs {
		if strings.Contains(m.Content, "reacted") {
			t.Fatalf("off, a reaction never reaches the agent: %q", m.Content)
		}
	}
}

func seqOf(c *refsChat, text string) string {
	for _, m := range c.messages(1) {
		if m.Role == "user" && m.Content == text {
			return seqStr(m.Seq)
		}
	}
	return ""
}
