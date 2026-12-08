package pageview

import (
	"context"
	"strings"
	"testing"
)

// Un panneau qui se remplace entièrement garde l'url : rien ne le signale, et
// le diff — tout parti, tout revenu — est plus long que la page elle-même.
func TestFullRerenderSendsThePageNotTheDiff(t *testing.T) {
	nodes := func(prefix string, n int) []Node {
		var out []Node
		for i := 0; i < n; i++ {
			out = append(out, Node{Ref: prefix + string(rune('a'+i)), Role: RoleLink,
				Name: prefix + " résultat " + string(rune('a'+i)), URL: "/" + prefix})
		}
		return out
	}
	const u = "https://exemple.test/recherche"
	before := Page{URL: u, Title: "Recherche", Nodes: nodes("avant", 20)}
	after := Page{URL: u, Title: "Recherche", Nodes: nodes("apres", 20)}

	e := &fakeEngine{pages: []Page{before, after}}
	res, err := Run(context.Background(), e, AllowAll{}, []Action{{Do: Click, Ref: "avanta"}}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if res.Page == nil {
		t.Fatal("la page entière doit être servie quand le diff coûte plus cher")
	}
	got := res.Compact()
	if n := len(got); n > len(Diff(before, after).Compact()) {
		t.Errorf("servi %d o alors que le diff en coûtait %d", n, len(Diff(before, after).Compact()))
	}
	if !strings.Contains(got, "apres résultat a") {
		t.Error("la page servie doit être celle d'après")
	}
}

// Le cas ordinaire ne change pas : un bouton qui apparaît reste un diff.
func TestSmallChangeStaysADiff(t *testing.T) {
	const u = "https://exemple.test/panier"
	before := Page{URL: u, Title: "Panier", Nodes: []Node{
		{Ref: "e1", Role: RoleButton, Name: "Valider"},
		{Ref: "e2", Role: RoleTextbox, Name: "Code promo"},
	}}
	after := before
	after.Nodes = append(append([]Node{}, before.Nodes...), Node{Ref: "e3", Role: RoleButton, Name: "Payer"})

	e := &fakeEngine{pages: []Page{before, after}}
	res, err := Run(context.Background(), e, AllowAll{}, []Action{{Do: Click, Ref: "e1"}}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if res.Page != nil {
		t.Fatal("un simple ajout ne justifie pas de renvoyer la page")
	}
	if !strings.Contains(res.Compact(), "Payer") {
		t.Error("le diff doit contenir ce qui est apparu")
	}
}
