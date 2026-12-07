package previewshot

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestManualLayoutCheck(t *testing.T) {
	url := os.Getenv("LAYOUT_URL")
	if url == "" {
		t.Skip("LAYOUT_URL not set")
	}
	m := New()
	defer m.Stop(context.Background())
	raw, _ := json.Marshal(map[string]any{"url": url, "widths": []int{390, 1024}, "shots": []int{390}})
	res, err := m.layoutCheck(context.Background(), raw)
	if err != nil || !res.Success {
		t.Fatalf("%v %v", err, res.Error)
	}
	d := res.Data.(map[string]any)
	t.Logf("problems: %v", d["problems"])
	t.Logf("shots: %d", len(d["shots"].(map[string]string)))
}
