package previewshot

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestMaxTabs_ReadsTheSettingAndFallsBackToTheDefault(t *testing.T) {
	t.Setenv("FLUXRT_PREVIEWSHOT_MAX_TABS", "5")
	if maxTabs() != 5 {
		t.Fatal("the setting sets the cap")
	}
	t.Setenv("FLUXRT_PREVIEWSHOT_MAX_TABS", "zero")
	if maxTabs() != defaultMaxTabs {
		t.Fatal("an invalid setting falls back to the default")
	}
}

func TestScreenshot_WaitsForAFreeTabAndGivesUpWithItsDeadline(t *testing.T) {
	t.Setenv("FLUXRT_PREVIEWSHOT_MAX_TABS", "1")
	m := New()
	m.tabs <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	raw, _ := json.Marshal(map[string]any{"url": "http://127.0.0.1:1/"})
	res, err := m.screenshot(ctx, raw)
	if err != nil || res.Success || res.Error != "preview capture busy, try again shortly" {
		t.Fatalf("a capture beyond the cap waits then gives up: %+v %v", res, err)
	}
	if m.browser != nil {
		t.Fatal("no browser is launched while every tab is taken")
	}
}
