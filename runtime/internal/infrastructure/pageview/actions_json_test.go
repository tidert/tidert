package pageview

import (
	"encoding/json"
	"strings"
	"testing"
)

// Ce que les modèles envoient réellement à la place de la liste.
func TestActionsAcceptsWhatModelsSend(t *testing.T) {
	cases := []struct {
		nom  string
		json string
	}{
		{"la liste", `{"actions":[{"do":"click","ref":"p12"}]}`},
		{"la liste en texte", `{"actions":"[{\"do\":\"click\",\"ref\":\"p12\"}]"}`},
		{"la liste en texte, deux fois", `{"actions":"\"[{\\\"do\\\":\\\"click\\\",\\\"ref\\\":\\\"p12\\\"}]\""}`},
		{"une seule étape sans crochets", `{"actions":{"do":"click","ref":"p12"}}`},
		{"une seule étape, en texte", `{"actions":"{\"do\":\"click\",\"ref\":\"p12\"}"}`},
	}
	for _, c := range cases {
		var p struct {
			Actions Actions `json:"actions"`
		}
		if err := json.Unmarshal([]byte(c.json), &p); err != nil {
			t.Errorf("%s : refusé — %v", c.nom, err)
			continue
		}
		if len(p.Actions) != 1 || p.Actions[0].Do != Click || p.Actions[0].Ref != "p12" {
			t.Errorf("%s : lu %+v", c.nom, p.Actions)
		}
	}
}

// Ce qui ne veut rien dire est refusé, mais avec la forme attendue.
func TestActionsRefusesNonsenseWithTheShape(t *testing.T) {
	for _, bad := range []string{
		`{"actions":"clique sur Reference"}`,
		`{"actions":42}`,
		`{"actions":true}`,
	} {
		var p struct {
			Actions Actions `json:"actions"`
		}
		err := json.Unmarshal([]byte(bad), &p)
		if err == nil {
			t.Errorf("%s a été accepté", bad)
			continue
		}
		if !strings.Contains(err.Error(), `{"do":"click","ref":"e12"}`) {
			t.Errorf("le message doit montrer la forme, obtenu : %v", err)
		}
	}
}

func TestActionsEmptyIsNotAnError(t *testing.T) {
	var p struct {
		Actions Actions `json:"actions"`
	}
	if err := json.Unmarshal([]byte(`{"actions":null}`), &p); err != nil || p.Actions != nil {
		t.Errorf("null doit donner une liste vide, obtenu %v / %v", p.Actions, err)
	}
}
