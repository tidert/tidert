package quota

import (
	"strings"
	"testing"
)

func TestValidateDefinition_RefusesANegativeLimitAndNamesIt(t *testing.T) {
	for raw, field := range map[string]string{
		`{"requests":{"per_day":{"limit":-5,"reset":"fixed_daily"}}}`:       "requests.per_day.limit",
		`{"cost_usd":{"custom":{"week2":{"limit":-1}}}}`:                    "cost_usd.custom.week2.limit",
		`{"models":{"gpt-5":{"tokens_total":{"per_hour":{"limit":-0.5}}}}}`: "models.gpt-5.tokens_total.per_hour.limit",
		`{"messages_per_session":-1}`:                                       "messages_per_session",
		`{"session_duration_seconds":-3}`:                                   "session_duration_seconds",
	} {
		err := ValidateDefinition([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: got %v, want an error naming %s", raw, err, field)
		}
	}
	for _, raw := range []string{
		`{"requests":{"per_day":{"limit":0,"reset":"fixed_daily"}}}`,
		`{"requests":{"per_day":{"limit":20000,"reset":"fixed_daily"}},"messages_per_session":0}`,
	} {
		if err := ValidateDefinition([]byte(raw)); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
}

func TestValidateDefinition_RefusesAMisspeltNameInsteadOfDroppingTheLimit(t *testing.T) {
	for raw, field := range map[string]string{
		`{"request":{"per_day":{"limit":5}}}`:                            "request is not a quota field",
		`{"requests":{"per_dya":{"limit":5}}}`:                           "requests.per_dya is not a quota field",
		`{"requests":{"per_day":{"limt":5}}}`:                            "requests.per_day.limt is not a quota field",
		`{"requests":{"custom":{"w2":{"limits":5}}}}`:                    "requests.custom.w2.limits is not a quota field",
		`{"models":{"gpt-5":{"token_total":{"per_day":{"limit":5}}}}}`:   "models.gpt-5.token_total is not a quota field",
		`{"models":{"gpt-5":{"tokens_total":{"per_dayy":{"limit":5}}}}}`: "models.gpt-5.tokens_total.per_dayy is not a quota field",
	} {
		err := ValidateDefinition([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: got %v, want %q", raw, err, field)
		}
	}
	ok := `{"requests":{"per_day":{"limit":5,"reset":"fixed_daily"},"custom":{"w2":{"limit":1}}},"concurrent_sessions":2,"prepaid_only":true,"models":{"gpt-5":{"cost_usd":{"per_month":{"limit":10}}}}}`
	if err := ValidateDefinition([]byte(ok)); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseDefinition([]byte(`{"request":{"per_day":{"limit":5}}}`)); err != nil {
		t.Fatalf("a plan stored with an odd name must still load: %v", err)
	}
}
