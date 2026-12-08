package meta

import (
	"reflect"
	"testing"
)

func TestAskUserForm_OptionsAreAlwaysTexts(t *testing.T) {
	form := normalizeAskUserForm([]map[string]any{{
		"name": "photo_pain", "label": 12, "type": "photo",
		"options": []any{map[string]any{"url": "https://img/a.jpg", "label": "Vue 1"}, map[string]any{"label": "Aucune", "value": "none"}, 300, "https://img/b.jpg", nil, map[string]any{}},
	}})
	want := []string{"https://img/a.jpg", "none", "300", "https://img/b.jpg"}
	if got := form[0]["options"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("whatever shape the model gives, every screen gets texts: %#v", got)
	}
	if form[0]["label"] != "12" {
		t.Fatalf("a label is a text: %#v", form[0]["label"])
	}
}
