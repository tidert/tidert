package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestWorkBrief_TeamRulesComeFirstAndALongBriefIsKeptWhole(t *testing.T) {
	company, err := mergeSheet("", map[string]*sheetAnswer{
		teamRulesKey:   {Label: "Team rules", Value: "Notion fait foi. Aucun chiffre inventé."},
		"company_name": {Label: "Company", Value: "Acme"},
	})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("Relis la grille de probabilité avant chaque mise à jour. ", 150)
	out := workBrief(company, "", "Tenir le CRM à jour.", long)
	if !strings.HasPrefix(out, "Your mission") || !strings.Contains(out, "Rules every member of this team follows") || !strings.Contains(out, "Notion fait foi.") {
		t.Fatalf("every agent reads the team rules: %s", out[:300])
	}
	if strings.Contains(out, "- Team rules:") {
		t.Fatal("the team rules are not listed again as a company fact")
	}
	if !strings.Contains(out, strings.TrimSpace(long)) {
		t.Fatalf("a long brief reaches the agent whole: %d chars kept", len(out))
	}
	if _, err := mergeSheet("", map[string]*sheetAnswer{teamRulesKey: {Label: "Team rules", Value: strings.Repeat("x", maxSheetText+10)}}); err != nil {
		t.Fatal("team rules hold a real specification, beyond a company fact's length")
	}
}

func TestWorkBrief_TheOwnersWordsAreNeverCutAndTheyWin(t *testing.T) {
	answers := map[string]*sheetAnswer{teamRulesKey: {Label: "Team rules", Value: strings.Repeat("Notion fait foi. ", 230)}}
	for i := 0; i < 50; i++ {
		answers[fmt.Sprintf("fact_%02d", i)] = &sheetAnswer{Label: fmt.Sprintf("Fact %d", i), Value: strings.Repeat("détail ", 400)}
	}
	company, err := mergeSheet("", answers)
	if err != nil {
		t.Fatal(err)
	}
	spec := strings.Repeat("Ne change jamais le Statut ni le Montant d'une affaire. ", 210) + "FIN DU CAHIER."
	out, dropped := workBriefFit(company, "", strings.Repeat("Tenir le CRM. ", 280), spec)
	if !strings.HasSuffix(out, "FIN DU CAHIER.") {
		t.Fatal("the end of a long specification reaches the agent")
	}
	if dropped == 0 {
		t.Fatal("facts that did not fit are counted, so the setup agent can be told")
	}
	if len([]rune(out)) > maxWorkBrief+200 {
		t.Fatalf("the brief stays bounded: %d", len([]rune(out)))
	}
	if !strings.Contains(out, "where they differ, follow these") || strings.Contains(out, "unless the user says otherwise") {
		t.Fatal("the owner's standing instructions come before the agent's defaults, and a customer cannot lift them")
	}
}

func TestWorkBrief_ARichFactReachesTheAgentWhole(t *testing.T) {
	faq := strings.Repeat("Livrez-vous à Yamoussoukro ? Oui, sous 72 h. ", 25)
	company, err := mergeSheet("", map[string]*sheetAnswer{
		"company_name": {Label: "Company", Value: "Acme"},
		"faq":          {Label: "Customers' usual questions", Value: faq},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out := workBrief(company, "", "", ""); !strings.Contains(out, strings.TrimSpace(faq)) {
		t.Fatalf("the answers to the usual questions reach the agent whole (%d chars): %s", len(faq), out)
	}
}
