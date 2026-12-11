package server

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestCustomerText_TheWordsBeforeALookupNeverReachTheCustomer(t *testing.T) {
	msgs := []sessionstore.Message{
		{Role: "user", Content: "le pagne c'est combien ?"},
		{Role: "assistant", Content: "Je regarde le prix du pagne wax pour vous.", ToolCallIDs: []string{"c1"}},
		{Role: "tool", Content: "{}"},
		{Role: "assistant", Content: "Le pagne est à 25 000 F."},
	}
	var got []string
	for i := range msgs {
		if s, ok := customerText(msgs, i); ok {
			got = append(got, s)
		}
	}
	if len(got) != 1 || got[0] != "Le pagne est à 25 000 F." {
		t.Fatalf("only the answer goes out: %q", got)
	}
	msgs[1].Content = "Voici le lien : https://pay.example/x"
	if _, ok := customerText(msgs, 1); !ok {
		t.Fatal("a link written before a tool call still goes out")
	}
	msgs[1].Content = "Je vérifie."
	msgs = msgs[:3]
	if _, ok := customerText(msgs, 1); !ok {
		t.Fatal("the only words of a turn still go out")
	}
	silent := []sessionstore.Message{
		{Role: "user", Content: "[follow-up: this customer showed interest a few hours ago…]"},
		{Role: "assistant", Content: "Je regarde ton profil client pour te relancer au bon sujet.", ToolCallIDs: []string{"c1"}},
		{Role: "tool", Content: "{}"},
		{Role: "assistant", Content: "NO_REPLY"},
	}
	for i := range silent {
		if s, ok := customerText(silent, i); ok {
			t.Fatalf("when the agent decides to stay silent, what it said before checking never goes out: %q", s)
		}
	}
}

func TestCustomerText_TheSameWordsTwiceInARowGoOutOnce(t *testing.T) {
	msgs := []sessionstore.Message{
		{Role: "user", Content: "Ahhhh pitié"},
		{Role: "assistant", Content: "Je suis là. Dites-moi ce qui se passe."},
		{Role: "user", Content: "Je veux gérer mon courant"},
		{Role: "assistant", Content: "Je suis là. Dites-moi ce qui se passe. "},
		{Role: "user", Content: "un téléphone"},
		{Role: "assistant", Content: "Lequel ?"},
		{Role: "user", Content: "et l'autre"},
		{Role: "assistant", Content: "NO_REPLY"},
		{Role: "user", Content: "alors"},
		{Role: "assistant", Content: "Lequel ?"},
		{Role: "assistant", Content: "Je suis là. Dites-moi ce qui se passe."},
	}
	var got []string
	for i := range msgs {
		if s, ok := customerText(msgs, i); ok {
			got = append(got, s)
		}
	}
	if len(got) != 3 || got[0] != "Je suis là. Dites-moi ce qui se passe." || got[1] != "Lequel ?" || got[2] != got[0] {
		t.Fatalf("a repeat of the last words is dropped, past a silence too; the same words later on still go out: %q", got)
	}
}

func TestCustomerText_ReasoningNeverReachesTheCustomer(t *testing.T) {
	cases := map[string]string{
		"<think>le client veut le prix</think>Le pagne est à 25 000 F.":                "Le pagne est à 25 000 F.",
		"le client veut le prix, je réponds court</think>\n\nLe pagne est à 25 000 F.": "Le pagne est à 25 000 F.",
		"Le pagne est à 25 000 F.<think>vérifier le stock":                             "Le pagne est à 25 000 F.",
		"<THINKING>a</THINKING>Bonjour <reasoning>b</reasoning>Aminata":                "Bonjour Aminata",
		"Le pagne est à 25 000 F.":                                                     "Le pagne est à 25 000 F.",
	}
	for in, want := range cases {
		msgs := []sessionstore.Message{{Role: "user", Content: "prix ?"}, {Role: "assistant", Content: in}}
		got, ok := customerText(msgs, 1)
		if !ok || got != want {
			t.Fatalf("%q: got %q (%v), want %q", in, got, ok, want)
		}
	}
	msgs := []sessionstore.Message{{Role: "user", Content: "prix ?"}, {Role: "assistant", Content: "<think>rien à dire</think>"}}
	if got, ok := customerText(msgs, 1); ok {
		t.Fatalf("a reply that was only reasoning must not be sent, got %q", got)
	}
}
