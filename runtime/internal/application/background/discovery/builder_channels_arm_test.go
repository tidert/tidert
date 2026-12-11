package discovery_test

import (
	"os"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/discovery"
)

// TestBuilderChannelsArm is driven by the builder channels.selftest via BUILDER_CHANNELS_DIR
// (parent of app dirs that each contain app.yaml). Asserts discovery plans cron+webhook without
// "not wired" warnings.
func TestBuilderChannelsArm(t *testing.T) {
	dir := os.Getenv("BUILDER_CHANNELS_DIR")
	if dir == "" {
		t.Skip("BUILDER_CHANNELS_DIR not set")
	}
	apps, err := discovery.ScanApps(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) == 0 {
		t.Fatalf("no apps with channels under %s", dir)
	}
	plan := discovery.BuildPlan(apps, nil, nil)
	if len(plan.Crons) < 1 {
		t.Fatalf("expected ≥1 cron, got %d (warnings=%v)", len(plan.Crons), plan.Warnings)
	}
	if len(plan.Webhooks) < 1 {
		t.Fatalf("expected ≥1 webhook, got %d (warnings=%v)", len(plan.Webhooks), plan.Warnings)
	}
	for _, w := range plan.Warnings {
		if strings.Contains(w, "not wired") {
			t.Fatalf("unexpected not-wired warning: %s", w)
		}
	}
	t.Logf("armed crons=%d webhooks=%d triggers=%d", len(plan.Crons), len(plan.Webhooks), len(plan.Triggers))
}
