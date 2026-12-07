package app

import "testing"

func TestCache_ASampledAnswerIsNeverServedFromCache(t *testing.T) {
	up := newUpstream(t)
	g := newGateway(t, nil)
	g.route(up, "m1", "up-model")
	up.reply = jsonReply("fresh")
	for i := 0; i < 2; i++ {
		if code, out := g.do("POST", "/v1/chat/completions", chatOf("same question")); code != 200 {
			t.Fatalf("%d %s", code, out)
		}
	}
	if up.count() != 2 {
		t.Fatalf("without temperature the provider samples, so each request reaches it; it got %d", up.count())
	}
}

func TestCache_ADeterministicRepeatIsServedFromCache(t *testing.T) {
	up := newUpstream(t)
	g := newGateway(t, nil)
	g.route(up, "m1", "up-model")
	up.reply = jsonReply("same")
	body := func() map[string]any { b := chatOf("same question"); b["temperature"] = 0; return b }
	for i := 0; i < 2; i++ {
		g.do("POST", "/v1/chat/completions", body())
	}
	if up.count() != 1 {
		t.Fatalf("an identical temperature 0 request is answered from cache; provider got %d", up.count())
	}
}

func TestCache_AnyParameterThatChangesTheAnswerChangesTheKey(t *testing.T) {
	for _, param := range []string{"reasoning_effort", "presence_penalty", "frequency_penalty", "top_k", "thinking", "logit_bias", "user"} {
		up := newUpstream(t)
		g := newGateway(t, nil)
		g.route(up, "m1", "up-model")
		up.reply = jsonReply("x")
		first := chatOf("q")
		first["temperature"] = 0
		g.do("POST", "/v1/chat/completions", first)
		second := chatOf("q")
		second["temperature"] = 0
		second[param] = map[string]any{"reasoning_effort": "high", "presence_penalty": 1.5, "frequency_penalty": 1.5, "top_k": 3,
			"thinking": map[string]any{"type": "enabled", "budget_tokens": 1024}, "logit_bias": map[string]any{"42": -100}, "user": "other"}[param]
		g.do("POST", "/v1/chat/completions", second)
		if up.count() != 2 {
			t.Errorf("%s changes the answer, so it must reach the provider; provider got %d", param, up.count())
		}
	}
}
