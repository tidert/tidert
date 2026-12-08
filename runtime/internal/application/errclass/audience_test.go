package errclass

import (
	"errors"
	"strings"
	"testing"
)

func TestForAudience_EndUserNeverSeesCauseOrBilling(t *testing.T) {
	billing := Classify(errors.New("rpc error: code = ResourceExhausted desc = bifrost: Plan quota reached. Upgrade your plan to continue."))
	if billing.Category != "billing" {
		t.Fatalf("precondition: classified as %+v", billing)
	}
	billing.Detail = "rpc error: bifrost internals"

	eu := ForAudience(billing, "eu_abc")
	if eu.Detail != "" || strings.Contains(strings.ToLower(eu.Error), "plan") || strings.Contains(eu.Error, "upgrade") {
		t.Fatalf("end user got %+v", eu)
	}
	if eu.Code != billing.Code || eu.Category != billing.Category {
		t.Fatalf("code/category must survive for the interface: %+v", eu)
	}

	owner := ForAudience(billing, "3442647483eb4a458e4feffcbe4b9429")
	if owner != billing {
		t.Fatalf("the owner keeps the full info, got %+v", owner)
	}

	cfg := ForAudience(Info{Error: "This model is not provided by FluxRT. Configure your own credentials…", Code: "model_not_provided_by_fluxrt", Category: "configuration"}, "eu_abc")
	if strings.Contains(cfg.Error, "Configure") {
		t.Fatalf("the creator's setup problem must not reach the end user: %+v", cfg)
	}

	other := ForAudience(Info{Error: "The model took too long.", Code: "timeout", Detail: "ctx deadline"}, "eu_abc")
	if other.Error != "The model took too long." || other.Detail != "" {
		t.Fatalf("non-billing errors keep their sentence, lose their detail: %+v", other)
	}
}
