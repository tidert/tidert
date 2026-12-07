package quota

import (
	"fmt"
	"testing"
	"time"
)

func TestBucketKey_SameAsFormattingItEveryTime(t *testing.T) {
	base := time.Date(2026, 12, 31, 23, 58, 30, 0, time.UTC)
	for _, step := range []time.Duration{0, 29 * time.Second, 30 * time.Second, 90 * time.Second, 3 * time.Hour, 49 * time.Hour, 9 * 24 * time.Hour, 40 * 24 * time.Hour, -24 * time.Hour} {
		now := base.Add(step)
		for _, w := range Windows {
			want := fmt.Sprintf("%s|%s|%s", "tokens_total", w.Key, WindowStartAt(now, w.Key).Format("2006-01-02T15:04:05+00:00"))
			if got := BucketKey("tokens_total", w.Key, now); got != want {
				t.Fatalf("%s at %v: got %s want %s", w.Key, now, got, want)
			}
		}
	}
}
