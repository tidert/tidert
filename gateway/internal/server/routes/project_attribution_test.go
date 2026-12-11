package routes

import (
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/gateway/internal/db"
)

func TestAttribution_EndUserOnlyForProjectIdentities(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	r.Header.Set("X-Runtime-End-User", "eu_42")
	r.Header.Set("X-Runtime-App-Id", "support")

	proj := db.UsageEvent{UserID: "proj_abc"}
	attachAttribution(&proj, chatAttribution(r))
	if proj.EndUser == nil || *proj.EndUser != "eu_42" {
		t.Fatalf("project event must carry its end user, got %v", proj.EndUser)
	}

	user := db.UsageEvent{UserID: "user-1"}
	attachAttribution(&user, chatAttribution(r))
	if user.EndUser != nil {
		t.Fatalf("a regular user's event must ignore the end-user header, got %q", *user.EndUser)
	}
	if user.AppID == nil || *user.AppID != "support" {
		t.Fatal("existing attribution must be unchanged")
	}
}
