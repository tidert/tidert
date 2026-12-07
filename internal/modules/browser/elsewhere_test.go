package browser

import "testing"

func TestElsewhere(t *testing.T) {
	const here = "http://localhost:3210/docs/tutorial/tutorial-03-tool"

	same := []struct{ name, asked string }{
		{"rien demandé", ""},
		{"la même", here},
		{"une ancre de la même page", here + "#deploy-and-chat"},
		{"la même avec un slash", here + "/"},
		{"la même en relatif", "/docs/tutorial/tutorial-03-tool"},
	}
	for _, c := range same {
		if note := elsewhere(c.asked, here); note != "" {
			t.Errorf("%s : ne doit rien expliquer, obtenu %q", c.name, note)
		}
	}

	for _, asked := range []string{
		"/docs/language/getting-started",
		"http://localhost:3210/docs/language/getting-started",
		"https://example.com/",
	} {
		if elsewhere(asked, here) == "" {
			t.Errorf("%s est une autre page : l'agent doit savoir pourquoi il ne l'a pas eue", asked)
		}
	}
}
