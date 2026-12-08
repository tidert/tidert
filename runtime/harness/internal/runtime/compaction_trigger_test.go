package runtime

import "testing"

func TestCompactionTriggerPoint(t *testing.T) {
	cases := []struct {
		name      string
		limit     int
		threshold float64
		want      int
	}{
		{"small_8k_buffer_dominates", 8000, 0.95, 6000},
		{"mid_200k_buffer_slightly_earlier", 200000, 0.95, 187000},
		{"huge_1m_ratio_dominates", 1000000, 0.95, 950000},
		{"explicit_low_threshold_wins", 8000, 0.5, 4000},
		{"zero_limit", 0, 0.95, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := compactionTriggerPoint(c.limit, c.threshold); got != c.want {
				t.Errorf("compactionTriggerPoint(%d, %g) = %d, want %d", c.limit, c.threshold, got, c.want)
			}
		})
	}
}

func TestCompactionTriggerNeverLaterThanRatio(t *testing.T) {
	for _, limit := range []int{4000, 8000, 32000, 128000, 200000, 1000000} {
		for _, thr := range []float64{0.5, 0.75, 0.9, 0.95, 0.97} {
			ratioPoint := int(float64(limit) * thr)
			if got := compactionTriggerPoint(limit, thr); got > ratioPoint {
				t.Errorf("limit=%d thr=%g: trigger %d > ratioPoint %d (fired LATER than the ratio)", limit, thr, got, ratioPoint)
			}
		}
	}
}

func TestCompactionTriggerSmallWindowHeadroom(t *testing.T) {
	limit := 8000
	headroom := limit - compactionTriggerPoint(limit, 0.95)
	if headroom < 1000 {
		t.Errorf("8k window headroom = %d tokens, want >= 1000 (a pure 95%% ratio gives only ~400)", headroom)
	}
}
