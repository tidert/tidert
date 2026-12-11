package ctxinject

import "testing"

func TestExpandNamespaces_MissingValuesNeverLeaveAHole(t *testing.T) {
	full := Data{
		Company: map[string]any{"company_name": "Boulangerie Martin", "city": "Lyon", "website": ""},
		Agent:   map[string]any{"name": "Sarah", "mission": "Accueillir chaque appel"},
	}
	none := Data{}
	prompt := "Tu es {{agent.name | default \"l'assistante\"}}.\n" +
		"Tu travailles pour {{company.company_name}} à {{company.city}}.\n" +
		"Ta mission : {{agent.mission}}\n" +
		"{{#if company.website}}Site : {{company.website}}\n{{else}}Pas de site pour l'instant.\n{{/if}}" +
		"Réponds en {{session.language}}.\n" +
		"Fin."

	cases := []struct {
		name string
		d    Data
		want string
	}{
		{"everything known", full, "Tu es Sarah.\nTu travailles pour Boulangerie Martin à Lyon.\nTa mission : Accueillir chaque appel\nPas de site pour l'instant.\nRéponds en {{session.language}}.\nFin."},
		{"no company, no agent", none, "Tu es l'assistante.\nPas de site pour l'instant.\nRéponds en {{session.language}}.\nFin."},
	}
	for _, c := range cases {
		if got := ExpandNamespaces(prompt, c.d, "company", "agent"); got != c.want {
			t.Fatalf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}

	partial := Data{Company: map[string]any{"company_name": "Boulangerie Martin"}}
	got := ExpandNamespaces("Entreprise : {{company.company_name}}\nZone : {{company.city}}\nZone : {{company.city | default \"non précisée\"}}", partial, "company")
	if got != "Entreprise : Boulangerie Martin\nZone : non précisée" {
		t.Fatalf("a line whose value is missing is dropped, a default fills in: %q", got)
	}

	if got := ExpandNamespaces("{{#if company.website}}Site : {{company.website}}{{/if}}Suite", Data{Company: map[string]any{"website": "https://tidert.dev"}}, "company"); got != "Site : https://tidert.devSuite" {
		t.Fatalf("a block shows when its value is set: %q", got)
	}
	lines := "Début\n{{#if company.city}}- Ville : {{company.city}}{{/if}}\n{{#if company.zip}}- Code : {{company.zip}}{{/if}}\n- Fin"
	if got := ExpandNamespaces(lines, Data{Company: map[string]any{"city": "Lyon"}}, "company"); got != "Début\n- Ville : Lyon\n- Fin" {
		t.Fatalf("a filled one-line block keeps its line break, an empty one takes its line away: %q", got)
	}
	if got := ExpandNamespaces("Rien à remplacer", none, "company"); got != "Rien à remplacer" {
		t.Fatalf("text without placeholders is untouched: %q", got)
	}
}
