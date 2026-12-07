package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmbedUserMayCall_OnlyTheModelCalls(t *testing.T) {
	for _, ok := range [][2]string{{"POST", "/v1/chat/completions"}, {"POST", "/v1/embeddings"}, {"POST", "/v1/responses"}, {"GET", "/v1/models"}} {
		if !embedUserMayCall(ok[0], ok[1]) {
			t.Errorf("%v is a model call a visitor's agent needs", ok)
		}
	}
	for _, no := range [][2]string{{"GET", "/v1/billing/subscription"}, {"POST", "/v1/billing/portal"}, {"GET", "/v1/credits"}, {"GET", "/v1/auth/key"}, {"GET", "/v1/usage/me/sessions"}, {"GET", "/v1/chat/completions"}, {"POST", "/v1/billing/phone-credit/topup"}} {
		if embedUserMayCall(no[0], no[1]) {
			t.Errorf("%v must stay closed to a visitor", no)
		}
	}
}

func TestServiceProof_AVisitorTokenOnlyCountsWhenTheDaemonBringsIt(t *testing.T) {
	req := func(header string) *http.Request {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		if header != "" {
			r.Header.Set(serviceProofHeader, header)
		}
		return r
	}
	if !serviceProofValid(req("daemon-proof"), "daemon-proof") {
		t.Fatal("the daemon's own call goes through")
	}
	for _, c := range []struct{ got, want string }{{"", "daemon-proof"}, {"guess", "daemon-proof"}, {"daemon-proo", "daemon-proof"}, {"", ""}, {"anything", ""}} {
		if serviceProofValid(req(c.got), c.want) {
			t.Errorf("proof %q against %q must be refused", c.got, c.want)
		}
	}
}
