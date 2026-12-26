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

func TestCatalog_OnlyAProvenProviderIsOffered(t *testing.T) {
	ps, err := parse([]byte(`[
 {"slug":"a","name":"A","group":"lab","compat":"openai","base_url":"https://a.test/v1","env_var":"A_KEY","auth":"api_key"},
 {"slug":"b","name":"B","group":"lab","compat":"openai","base_url":"https://b.test/v1","env_var":"B_KEY","auth":"api_key","proven":{"date":"2026-12-26","model":"b-1","features":["chat"]}},
 {"slug":"c","name":"C","group":"lab","compat":"openai","base_url":"https://c.test/v1","env_var":"C_KEY","auth":"api_key","proven":{"date":"2026-12-26","model":"c-1","features":["chat","stream","cache_read"]}}
]`))
	if err != nil {
		t.Fatal(err)
	}
	var offered []string
	for _, p := range ps {
		if p.Offered() {
			offered = append(offered, p.Slug)
		}
	}
	if len(offered) != 1 || offered[0] != "c" {
		t.Fatalf("only a provider proven to chat and stream is offered: %v", offered)
	}
	for _, bad := range []string{
		`[{"slug":"a","name":"A","group":"lab","compat":"openai","base_url":"https://a.test/v1","env_var":"A_KEY","auth":"api_key","proven":{"date":"","model":"x","features":["chat"]}}]`,
		`[{"slug":"a","name":"A","group":"lab","compat":"openai","base_url":"https://a.test/v1","env_var":"A_KEY","auth":"api_key","proven":{"date":"2026-12-26","model":"","features":["chat"]}}]`,
		`[{"slug":"a","name":"A","group":"lab","compat":"openai","base_url":"https://a.test/v1","env_var":"A_KEY","auth":"api_key","proven":{"date":"2026-12-26","model":"x","features":["telepathy"]}}]`,
	} {
		if _, err := parse([]byte(bad)); err == nil {
			t.Fatalf("a proof without its date, its model or with an unknown feature must be refused: %s", bad)
		}
	}
}

func TestCatalog_AnAddressWithAnAccountAsksForIt(t *testing.T) {
	cf, ok := Find("cloudflare")
	if !ok || len(cf.Params()) != 1 || cf.Params()[0] != "account_id" {
		t.Fatalf("cloudflare: %+v", cf)
	}
	if got := cf.Fill(map[string]string{"account_id": "abc123"}); got != "https://api.cloudflare.com/client/v4/accounts/abc123/ai/v1" {
		t.Fatal(got)
	}
	if BaseURL("cloudflare") != "" {
		t.Fatal("an address still waiting for its account is never used as a default")
	}
	for _, bad := range []string{
		`[{"slug":"a","name":"A","group":"cloud","compat":"openai","base_url":"https://{region}.a.test/v1","env_var":"A_KEY","auth":"api_key"}]`,
		`[{"slug":"a","name":"A","group":"cloud","compat":"openai","base_url":"https://a.test/{Account}/v1","env_var":"A_KEY","auth":"api_key"}]`,
	} {
		if _, err := parse([]byte(bad)); err == nil {
			t.Fatalf("refused: %s", bad)
		}
	}
}
