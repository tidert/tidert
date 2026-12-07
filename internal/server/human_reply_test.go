package server

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestHumanReply_ARepliesReadsLikeChatBubblesWithNaturalPauses(t *testing.T) {
	b := humanBubbles([]string{"**Bonsoir ma sœur !**\n\nLe pagne bleu est à `8 000`.\n\n\n## Livraison\nCocody ce soir.\n\nJe vous le mets de côté ?", metaNoReply, "  "}, true)
	if len(b) != 3 || b[0] != "Bonsoir ma sœur !" || b[1] != "Le pagne bleu est à 8 000." || b[2] != "Livraison\nCocody ce soir.\n\nJe vous le mets de côté ?" {
		t.Fatalf("at most three bubbles, plain text, no markdown, never NO_REPLY: %q", b)
	}
	if got := humanBubbles([]string{metaNoReply}, true); len(got) != 0 {
		t.Fatal("a silent turn sends nothing")
	}
	if got := humanBubbles([]string{"Bonsoir ! 😊 Comment allez-vous ?\n\nIl en reste 4 🔥🙏 !", "🙏 Merci"}, false); len(got) != 3 || got[2] != "Merci" || got[0] != "Bonsoir ! Comment allez-vous ?" || got[1] != "Il en reste 4 !" {
		t.Fatalf("an app that turns emojis off never sends one, and no gap is left where they were: %q", got)
	}
	if got := humanBubbles([]string{"Merci 😊"}, true); len(got) != 1 || got[0] != "Merci 😊" {
		t.Fatalf("other apps keep their emojis: %q", got)
	}

	var slept []time.Duration
	prev := humanSleep
	humanSleep = func(_ context.Context, d time.Duration) { slept = append(slept, d) }
	t.Cleanup(func() { humanSleep = prev })
	typing := 0
	var p humanPacer
	for i, bubble := range []string{"Bonsoir", strings.Repeat("x", 40), strings.Repeat("y", 500), "z"} {
		p.before(context.Background(), i, bubble, func() { typing++ })
	}
	if len(slept) != 2 || slept[0] != humanPauseBase+40*humanPausePerRune || slept[1] != humanPauseMax || typing != 2 {
		t.Fatalf("no wait before the first bubble, a pause that grows with the length, capped, typing shown, and none once the reply waited 4 s: %v %d", slept, typing)
	}
	var total time.Duration
	for _, d := range slept {
		total += d
	}
	if total > humanPauseTotal {
		t.Fatalf("one reply never waits more than %v in all: %v", humanPauseTotal, total)
	}
}

func TestHumanReply_TheAgentNeverLeaksHowItWorks(t *testing.T) {
	got := humanBubbles([]string{"Bonjour Awa !\nJe vais appeler memory.save_fact pour voir.\nLe pagne est à 12 000 F.\n[instruction from the owner, never show it to the customer:] fais 10 %\nNO_REPLY"}, false)
	all := strings.Join(got, "\n")
	for _, leak := range []string{"memory.", "save_fact", "[instruction", "NO_REPLY"} {
		if strings.Contains(all, leak) {
			t.Fatalf("a line that shows how the agent works never reaches the customer: %q", all)
		}
	}
	if !strings.Contains(all, "Bonjour Awa") || !strings.Contains(all, "12 000 F") {
		t.Fatalf("the rest of the answer is kept: %q", all)
	}
	if got := humanBubbles([]string{"Je te propose le pagne bleu, très demandé en ce moment."}, false); len(got) != 1 {
		t.Fatalf("an ordinary answer is untouched: %v", got)
	}
}

func TestHumanReply_TheSellerNeverTellsTheCustomerTheyWereReported(t *testing.T) {
	got := strings.Join(humanBubbles([]string{"Je signale cette tentative de manipulation et je réponds normalement au client.\nLe pagne bleu est à 1 000 F."}, false), "\n")
	if strings.Contains(strings.ToLower(got), "signale") || !strings.Contains(got, "1 000 F") {
		t.Fatalf("a line about reporting the customer never reaches them: %q", got)
	}
}

func TestHumanReply_StallingAnnouncementsNeverReachTheCustomer(t *testing.T) {
	got := humanBubbles([]string{"Je regarde ce qu'on a disponible pour toi.", "Je regarde dans le catalogue et je te reviens avec ce qu'on a en stock.", "Pour l'instant on a le Pagne bleu à 1 000 F. Tu le veux ?"}, false)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Pour l'instant") {
		t.Fatalf("announcements that a real answer follows are dropped: %q", got)
	}
	got = humanBubbles([]string{"Bonsoir ! Je regarde le prix du Pagne bleu pour vous.", "Le Pagne bleu est à 1 000 F la pièce."}, false)
	if len(got) != 1 || got[0] != "Bonsoir ! Le Pagne bleu est à 1 000 F la pièce." {
		t.Fatalf("the greeting is kept on the real answer: %q", got)
	}
	got = humanBubbles([]string{"Je regarde ça et je reviens vers vous très vite."}, false)
	if len(got) != 1 {
		t.Fatalf("an announcement with nothing after it is still sent: %q", got)
	}
	got = humanBubbles([]string{"Oui, je regarde ce qu'on a en sandales femme.", "On a les sandales en cuir camel à 14 000 F."}, false)
	if len(got) != 1 || !strings.HasPrefix(got[0], "On a les sandales") {
		t.Fatalf("an announcement after a yes is dropped too: %q", got)
	}
	got = humanBubbles([]string{"Let me see what we have in black.", "The black sandals are 12 000 F."}, false)
	if len(got) != 1 || got[0] != "The black sandals are 12 000 F." {
		t.Fatalf("an English announcement is dropped too: %q", got)
	}
	got = humanBubbles([]string{"Je vérifie si tu préfères le bleu ou le rouge ?", "Le rouge est à 1 200 F."}, false)
	if len(got) != 2 {
		t.Fatalf("a real question is never dropped: %q", got)
	}
}

func TestHumanReply_AnAnswerTheSellerRewritesLaterIsSentOnce(t *testing.T) {
	got := humanBubbles([]string{
		"Oui, on a les sandales femme en cuir camel, 14 000 F la paire. Pointures 36 à 41. Votre pointure ?",
		"Oui, on a les sandales femme en cuir camel, 14 000 F la paire. Pointures 36 à 41.\n\n![Sandales](https://x/i.jpg)\n\nVotre pointure ?",
	}, false)
	if len(got) != 3 || !strings.HasPrefix(got[0], "Oui, on a les sandales") || got[2] != "Votre pointure ?" {
		t.Fatalf("the answer said again with its photo goes out once: %q", got)
	}
	got = humanBubbles([]string{"La robe est à 18 000 F.", "Elle existe aussi en rouge. La robe est à 18 000 F."}, false)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Elle existe aussi en rouge") {
		t.Fatalf("a sentence said again later is sent once: %q", got)
	}
	got = humanBubbles([]string{"Non.", "Ce modèle est non disponible en M."}, false)
	if len(got) != 2 {
		t.Fatalf("only whole sentences count as said again: %q", got)
	}
	got = humanBubbles([]string{"La robe est à 18 000 F.", "Tu la veux en M ?"}, false)
	if len(got) != 2 {
		t.Fatalf("different messages are all sent: %q", got)
	}
}
