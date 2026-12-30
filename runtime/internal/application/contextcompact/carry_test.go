package contextcompact

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/application/tokencount"
)

const priorRecap = `MISSION: plan the autumn tour.
KEY FACTS:
- Invoice INV-2291 is paid
- The agency takes a commission of 12% on every show
- The artist never travels without her violin
- Contact in Lyon: Clara Dupuis
OPEN ITEMS: the hotel in Lyon.`

// One detail missing from a new recap used to put the old one back: everything said since was lost.
func TestCarryForward_TheNewRecapIsKeptWithWhatItLeftOut(t *testing.T) {
	next := "MISSION: plan the autumn tour, now with Porto.\nKEY FACTS:\n- Porto is confirmed on 14 November, fee 3200 EUR\n- The agency's commission on every show is 12%\nOPEN ITEMS: the flight to Porto."
	got := carryForward(priorRecap, next, 2048, "gpt-4o")
	if !strings.HasPrefix(got, next) {
		t.Fatalf("the new recap is kept as it is:\n%s", got)
	}
	for _, want := range []string{"INV-2291", "never travels without her violin", "Clara Dupuis"} {
		if strings.Count(got, want) != 1 {
			t.Errorf("%q must be carried once:\n%s", want, got)
		}
	}
	if strings.Count(got, "commission") != 1 {
		t.Errorf("a reworded fact is not repeated:\n%s", got)
	}
	again := carryForward(got, "MISSION: plan the autumn tour.\nKEY FACTS:\n- Porto fee 3200 EUR, confirmed on 14 November\nOPEN ITEMS: none left for the moment, waiting for the promoter's answer about the rider and the hotel.", 2048, "gpt-4o")
	for _, want := range []string{"INV-2291", "violin", "commission", "12%", "Clara Dupuis", "3200"} {
		if !strings.Contains(again, want) {
			t.Errorf("a fact carried once is carried again: %q is gone:\n%s", want, again)
		}
	}
}

func TestCarryForward_StaysUnderTheRecapsBound(t *testing.T) {
	var b strings.Builder
	b.WriteString("KEY FACTS:\n")
	for i := range 400 {
		fmt.Fprintf(&b, "- Contract CT-%04d is signed with promoter number %d\n", i, i)
	}
	got := carryForward(b.String(), "MISSION: go on.\nKEY FACTS:\n- none new", 600, "gpt-4o")
	if n := tokencount.NearestCount(got, "gpt-4o"); n > 600 || n < 500 {
		t.Fatalf("the recap holds %d tokens for a bound of 600", n)
	}
}

func TestKeyFactsSection_AFactDoesNotEndIt(t *testing.T) {
	got := keyFactsSection(priorRecap)
	if !strings.Contains(got, "Clara Dupuis") || strings.Contains(got, "hotel in Lyon") {
		t.Fatalf("the section goes to the next heading, past the word commission:\n%s", got)
	}
}

func TestKeyFactsSection_MarkdownHeadingsWithoutColonsAndBulletsWithKeywords(t *testing.T) {
	md := `## KEY FACTS
- **Agent** = "Nzela Code" (nzela.dev), port 18920
- **Mission** critical disk constraint: 10G free on /dev/nvme0n1p2
* Progress checkpoint file: ./data/orchid.db

## LAST USER REQUEST
"verifie que la memoire survit a 10 compactions"

## MISSION
Prove TideRT turns any SaaS into an agentic app.

## PROGRESS
- t23 in_progress: restarted dev server on /tmp/chat_web.log
- Verified /chat -> 200 (19246B)

## OPEN ITEMS
- clean up /tmp/chat_cookie.txt`

	sec := keyFactsSection(md)
	for _, want := range []string{"18920", "10G", "orchid.db"} {
		if !strings.Contains(sec, want) {
			t.Errorf("expected %q inside keyFactsSection, got:\n%s", want, sec)
		}
	}
	for _, forbidden := range []string{"t23 in_progress", "/tmp/chat_web.log", "/tmp/chat_cookie.txt", "verifie que la memoire"} {
		if strings.Contains(sec, forbidden) {
			t.Errorf("keyFactsSection leaked non-fact section text %q:\n%s", forbidden, sec)
		}
	}

	extracted := ExtractNewKeyFacts(md, nil)
	joined := strings.Join(extracted, "\n")
	if strings.Contains(joined, "t23") || strings.Contains(joined, "chat_cookie.txt") {
		t.Fatalf("ExtractNewKeyFacts leaked temporary progress/open items into working memory:\n%s", joined)
	}
	if !strings.Contains(joined, "18920") || !strings.Contains(joined, "orchid.db") {
		t.Fatalf("ExtractNewKeyFacts missed real key facts:\n%s", joined)
	}

	treeNext := "[messages seq 1 to 40] Discussed SaaS integration."
	carried := CarryForwardFacts(md, treeNext, 2048, "gpt-4o")
	if !strings.Contains(carried, "18920") || !strings.Contains(carried, "orchid.db") {
		t.Fatalf("CarryForwardFacts missed key facts into tree summary:\n%s", carried)
	}
	if strings.Contains(carried, "t23") || strings.Contains(carried, "chat_cookie.txt") {
		t.Fatalf("CarryForwardFacts carried temporary progress into tree summary:\n%s", carried)
	}
}

func TestRecapWithNotes_HoldsTheEarlierRecapAndWhatTheUserSaid(t *testing.T) {
	var owed []sessionstore.Message
	for i := range 300 {
		owed = append(owed, sessionstore.Message{Role: "user", Content: fmt.Sprintf("request %d: %s", i, strings.Repeat("details ", 100))},
			sessionstore.Message{Role: "assistant", Content: "noted"})
	}
	got := RecapWithNotes(frameHandoff(priorRecap), owed[:20], 2048, "gpt-4o")
	for _, want := range []string{"INV-2291", "request 0:", "request 9:"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing:\n%s", want, got)
		}
	}
	long := RecapWithNotes(got, owed, 1000, "gpt-4o")
	if strings.Count(long, owedNotesHeader) != 1 || !strings.Contains(long, "request 299:") || !strings.Contains(long, "INV-2291") {
		t.Errorf("the notes are written again, not added up, and keep the latest messages")
	}
	if n := tokencount.NearestCount(long, "gpt-4o"); n > 1500 {
		t.Errorf("the notes are bounded: %d tokens", n)
	}
	if WithoutNotes(long) != priorRecap {
		t.Errorf("the next summary starts from what the model wrote:\n%s", WithoutNotes(long))
	}
}

// A fact whose words are spread over other facts is not in the recap: each of these was taken for kept, and lost.
func TestCarryForward_AFactIsKeptOnlyWhereItsWordsAreTogether(t *testing.T) {
	facts := []string{
		"the code word of night 9 is harbor-copper",
		"the code word of night 13 is heron-willow",
		"the code word of night 21 is harbor-lantern",
	}
	prior := "MISSION: go on.\nKEY FACTS:\n- " + strings.Join(facts, "\n- ")
	next := "MISSION: go on with the tour, the hotel is booked and the van is ready for the whole week, the crew has the keys.\nKEY FACTS:\n" +
		"- the code word of night 1 is heron-marigold\n- the code word of night 5 is lantern-heron\n- the code word of night 17 is willow-ember\n- the code word of night 25 is copper-harbor"
	for name, carry := range map[string]func(string, string, int, string) string{"recap": carryForward, "tree cut": CarryForwardFacts} {
		got := carry(prior, next, 2048, "gpt-4o")
		for _, fact := range facts {
			if strings.Count(got, fact) != 1 {
				t.Errorf("%s: %q must be carried once:\n%s", name, fact, got)
			}
		}
	}
}
