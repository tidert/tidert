package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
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

func TestChannelChoices_EachChannelGetsItsOwnButtons(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_CHOICES", "on")
	var mu sync.Mutex
	got := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got[r.URL.Path] = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"messages":[{"id":"wamid.out"}],"message_id":"mid.out"}`)
	}))
	defer srv.Close()
	t.Setenv("WHATSAPP_API_BASE", srv.URL)
	d := voiceHarness(t).daemon
	ctx := context.Background()

	id, err := d.waChoicesRef(ctx, models.WhatsAppLine{ID: "l1", PhoneNumberID: "555"}, "33612345678", "On confirme ?", []string{"Oui", "Non"}, "wamid.q", "")
	wa := got["/555/messages"]
	inter, _ := wa["interactive"].(map[string]any)
	action, _ := inter["action"].(map[string]any)
	if err != nil || id != "wamid.out" || inter["type"] != "button" || len(action["buttons"].([]any)) != 2 || fmtAny(wa["context"]) != fmtAny(map[string]any{"message_id": "wamid.q"}) {
		t.Fatalf("WhatsApp gets reply buttons, quoting the customer's message: %v %q %v", err, id, wa)
	}
	if _, err := d.metaChoicesRef(ctx, models.MetaPage{PageID: "111"}, models.MetaThread{Customer: "psid-1"}, "Quelle taille ?", []string{"S", "M"}); err != nil {
		t.Fatal(err)
	}
	msg, _ := got["/111/messages"]["message"].(map[string]any)
	if fmtAny(msg["quick_replies"]) != fmtAny([]any{map[string]any{"content_type": "text", "title": "S", "payload": "S"}, map[string]any{"content_type": "text", "title": "M", "payload": "M"}}) {
		t.Fatalf("Messenger and Instagram get quick replies: %v", got["/111/messages"])
	}
	kb := tgKeyboard([]string{"Oui", "Non"})
	if kb["one_time_keyboard"] != true || fmtAny(kb["keyboard"]) != fmtAny([][]map[string]any{{{"text": "Oui"}}, {{"text": "Non"}}}) {
		t.Fatalf("Telegram gets a keyboard that sends the choice as a message: %v", kb)
	}
	if got := choicesVisible("Quelle taille ?\n[[S | M]]"); got != "Quelle taille ?\n(S · M)" {
		t.Fatalf("the owner reads the choices plainly: %q", got)
	}
}
