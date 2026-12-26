package providercatalog

import "testing"

func TestCatalog_EveryEntryIsUsable(t *testing.T) {
	if len(All()) < 40 {
		t.Fatalf("only %d providers", len(All()))
	}
	if p, ok := Find("groq"); !ok || p.BaseURL != "https://api.groq.com/openai/v1" {
		t.Fatalf("groq: %+v", p)
	}
}

func TestCatalog_RefusesAnEntryTheGatewayCouldNotUse(t *testing.T) {
	for name, entry := range map[string]string{
		"duplicate":     `[{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"https://a.test/v1","env_var":"A","auth":"api_key"},{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"https://a.test/v1","env_var":"A","auth":"api_key"}]`,
		"http":          `[{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"http://a.test/v1","env_var":"A","auth":"api_key"}]`,
		"trailing":      `[{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"https://a.test/v1/","env_var":"A","auth":"api_key"}]`,
		"compat":        `[{"slug":"a","name":"A","group":"lab","compat":"soap","base_url":"https://a.test/v1","env_var":"A","auth":"api_key"}]`,
		"keyless cloud": `[{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"https://a.test/v1","auth":"none"}]`,
		"no env":        `[{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"https://a.test/v1","auth":"api_key"}]`,
		"link":          `[{"slug":"a","name":"A","group":"lab","compat":"openai_compat","base_url":"https://a.test/v1","env_var":"A","auth":"api_key","keys_url":"http://a.test"}]`,
	} {
		if _, err := parse([]byte(entry)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
