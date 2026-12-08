package server

import (
	"strings"
	"testing"
)

func TestChannelChoices_SwitchedOffTheTextIsUntouched(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_CHOICES", "")
	text := "Vous la voulez ?\n[[Oui | Non]]"
	if rest, opts := splitChoices(text); rest != text || opts != nil {
		t.Fatalf("off, nothing is parsed: %q %v", rest, opts)
	}
	c := newRefsChat(t)
	c.customerWrites("wamid.c0", "Bonjour", "")
	c.messages(1)
	c.agentSays("Bonjour, vous cherchez quoi ?")
	if got := c.lastSent(); got["type"] != "text" {
		t.Fatalf("off, a plain message stays plain: %v", got)
	}
}

func TestChannelChoices_WhatsAppGetsButtonsOrANumberedList(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_CHOICES", "on")
	c := newRefsChat(t)
	c.customerWrites("wamid.c1", "Je veux la montre", "")
	c.messages(1)
	if brief, ok := c.d.channelBriefingForSession(c.session()); !ok || !strings.Contains(brief, "CHOICES") || !strings.Contains(brief, "ONE CUSTOMER") {
		t.Fatalf("the agent learns to offer choices and keeps its context: %q", brief)
	}

	c.agentSays("Vous la prenez en noir ou en vert ?\n[[Noir | Vert | Les deux]]")
	got := c.lastSent()
	inter, _ := got["interactive"].(map[string]any)
	if got["type"] != "interactive" || inter["type"] != "button" || fmtAny(inter["body"]) != fmtAny(map[string]any{"text": "Vous la prenez en noir ou en vert ?"}) {
		t.Fatalf("three short choices become WhatsApp buttons under the text: %v", got)
	}
	if buttons := inter["action"].(map[string]any)["buttons"].([]any); len(buttons) != 3 || !strings.Contains(fmtAny(buttons[2]), "Les deux") {
		t.Fatalf("each choice is a button: %v", buttons)
	}

	c.agentSays("Quelle taille ?\n[[S | M | L | XL]]")
	if got := c.lastSent(); got["type"] != "text" || !strings.Contains(waBody(got), "Quelle taille ?\n\n1. S\n2. M\n3. L\n4. XL") {
		t.Fatalf("more than three choices go as a numbered list: %v", got)
	}

	c.agentSays("Livraison ?\n\n[[Oui, livrez-moi à Cocody | Je passe vous voir]]")
	if got := c.lastSent(); got["type"] != "text" || !strings.Contains(waBody(got), "Livraison ?\n\n1. Oui, livrez-moi à Cocody\n2. Je passe vous voir") {
		t.Fatalf("long choices, even in their own paragraph, stay with their question as a list: %v", got)
	}

	c.mu.Lock()
	c.refuse = true
	before := len(c.sent)
	c.mu.Unlock()
	c.agentSays("On confirme ?\n[[Oui | Non]]")
	c.mu.Lock()
	after := c.sent[before:]
	c.mu.Unlock()
	if len(after) != 1 || after[0]["type"] != "text" || !strings.Contains(waBody(after[0]), "On confirme ?\n\n1. Oui\n2. Non") {
		t.Fatalf("buttons WhatsApp refuses still reach the customer as a list: %v", after)
	}
	for _, m := range c.sent {
		if strings.Contains(fmtAny(m), "[[") {
			t.Fatalf("the brackets never reach the customer: %v", m)
		}
	}
}

func waBody(m map[string]any) string {
	t, _ := m["text"].(map[string]any)
	b, _ := t["body"].(string)
	return b
}
