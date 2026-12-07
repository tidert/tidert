package models

import (
	"math"
	"testing"
)

func testModel() Model {
	return Model{
		CostPer1KInput:      1.00,
		CostPer1KOutput:     2.00,
		CostPer1KCacheRead:  0.10,
		CostPer1KCacheWrite: 1.25,
		CostPerMinuteAudio:  0,
		TokenMultiplier:     1,
	}
}

func naiveComputeCost(m Model, promptTokens, completionTokens, cacheReadTokens, cacheWriteTokens int, audioSeconds float64) float64 {
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	if cacheReadTokens < 0 {
		cacheReadTokens = 0
	}
	if cacheWriteTokens < 0 {
		cacheWriteTokens = 0
	}
	if audioSeconds < 0 {
		audioSeconds = 0
	}
	mult := m.TokenMultiplier
	if mult <= 0 {
		mult = 1
	}
	fresh := promptTokens - cacheReadTokens - cacheWriteTokens
	if fresh < 0 {
		fresh = 0
	}
	perTokenInput := m.CostPer1KInput / 1000.0
	perTokenOutput := m.CostPer1KOutput / 1000.0
	perTokenCacheR := m.CostPer1KCacheRead / 1000.0
	perTokenCacheW := m.CostPer1KCacheWrite / 1000.0
	perSecondAudio := m.CostPerMinuteAudio / 60.0

	lineFresh := float64(fresh) * mult * perTokenInput
	lineCompletion := float64(completionTokens) * mult * perTokenOutput
	lineCacheR := float64(cacheReadTokens) * mult * perTokenCacheR
	lineCacheW := float64(cacheWriteTokens) * mult * perTokenCacheW
	lineAudio := audioSeconds * perSecondAudio

	return lineFresh + lineCompletion + lineCacheR + lineCacheW + lineAudio
}

func approxEqual(a, b float64) bool {
	if a == b {
		return true
	}
	diff := math.Abs(a - b)
	scale := math.Max(math.Abs(a), math.Abs(b))
	return diff <= scale*1e-9+1e-12
}

func TestComputeCost_TableDriven(t *testing.T) {
	m := testModel()
	cases := []struct {
		name                               string
		prompt, completion, cacheR, cacheW int
		audio                              float64
		want                               float64
	}{
		{"all zero", 0, 0, 0, 0, 0, 0},
		{"no cache, ordinary", 1000, 500, 0, 0, 0, 1.00 + 1.00},
		{"cache read is subset, not additive", 10000, 0, 8000, 0, 0,
			(2000.0/1000.0)*1.00 + (8000.0/1000.0)*0.10},
		{"cache write is subset, not additive", 5000, 0, 0, 3000, 0,
			(2000.0/1000.0)*1.00 + (3000.0/1000.0)*1.25},
		{"cache read + write together", 10000, 0, 4000, 4000, 0,
			(2000.0/1000.0)*1.00 + (4000.0/1000.0)*0.10 + (4000.0/1000.0)*1.25},
		{"cache tokens equal total prompt: zero fresh tokens", 5000, 0, 5000, 0, 0,
			(5000.0 / 1000.0) * 0.10},
		{"cache tokens exceed reported prompt (bad upstream data)", 100, 0, 150, 0, 0,
			(150.0 / 1000.0) * 0.10},
		{"cache read + write together exceed prompt", 100, 0, 80, 80, 0,
			(80.0/1000.0)*0.10 + (80.0/1000.0)*1.25},
		{"negative prompt tokens clamp to zero", -500, 100, 0, 0, 0,
			(100.0 / 1000.0) * 2.00},
		{"negative completion tokens never produce a credit", 1000, -999999, 0, 0, 0,
			(1000.0 / 1000.0) * 1.00},
		{"negative cache read tokens clamp to zero", 1000, 0, -400, 0, 0,
			(1000.0 / 1000.0) * 1.00},
		{"negative cache write tokens clamp to zero", 1000, 0, 0, -400, 0,
			(1000.0 / 1000.0) * 1.00},
		{"all negative: cost must be exactly zero, never negative", -1, -1, -1, -1, -1, 0},
		{"negative audio seconds clamp to zero", 0, 0, 0, 0, -60, 0},
		{"huge but realistic: 2M token context, 64k completion", 2_000_000, 64_000, 1_800_000, 0, 0,
			(200_000.0/1000.0)*1.00 + (64_000.0/1000.0)*2.00 + (1_800_000.0/1000.0)*0.10},
		{"audio only", 0, 0, 0, 0, 90, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := m.ComputeCost(c.prompt, c.completion, c.cacheR, c.cacheW, c.audio)
			if !approxEqual(got, c.want) {
				t.Fatalf("ComputeCost(%d,%d,%d,%d,%v) = %v, want %v",
					c.prompt, c.completion, c.cacheR, c.cacheW, c.audio, got, c.want)
			}
		})
	}
}

func TestComputeCost_AudioPricedIndependently(t *testing.T) {
	m := testModel()
	m.CostPerMinuteAudio = 0.006
	got := m.ComputeCost(0, 0, 0, 0, 90)
	want := 1.5 * 0.006
	if !approxEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestComputeCost_TokenMultiplierAppliesToEveryBucket(t *testing.T) {
	m := testModel()
	m.TokenMultiplier = 5
	got := m.ComputeCost(1000, 200, 300, 100, 0)
	fresh := 1000 - 300 - 100
	want := (float64(fresh)*5/1000.0)*m.CostPer1KInput +
		(float64(200)*5/1000.0)*m.CostPer1KOutput +
		(float64(300)*5/1000.0)*m.CostPer1KCacheRead +
		(float64(100)*5/1000.0)*m.CostPer1KCacheWrite
	if !approxEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestComputeCost_ZeroOrNegativeMultiplierTreatedAsNeutral(t *testing.T) {
	m := testModel()
	base := m.ComputeCost(1000, 500, 0, 0, 0)
	m.TokenMultiplier = 0
	gotZero := m.ComputeCost(1000, 500, 0, 0, 0)
	m.TokenMultiplier = -3
	gotNegative := m.ComputeCost(1000, 500, 0, 0, 0)
	if !approxEqual(base, gotZero) || !approxEqual(base, gotNegative) {
		t.Fatalf("multiplier<=0 must behave as 1: base=%v zero=%v negative=%v", base, gotZero, gotNegative)
	}
}

func TestComputeCost_DifferentialAgainstNaiveReference(t *testing.T) {
	m := testModel()
	rates := []Model{
		testModel(),
		{CostPer1KInput: 0, CostPer1KOutput: 0, CostPer1KCacheRead: 0, CostPer1KCacheWrite: 0, TokenMultiplier: 1},
		{CostPer1KInput: 0.9999, CostPer1KOutput: 0.9999, CostPer1KCacheRead: 0.9999, CostPer1KCacheWrite: 0.9999, CostPerMinuteAudio: 0.006, TokenMultiplier: 50},
		{CostPer1KInput: 1, CostPer1KOutput: 2, CostPer1KCacheRead: 3, CostPer1KCacheWrite: 4, TokenMultiplier: 0.1},
	}
	inputs := []struct {
		p, c, cr, cw int
		a            float64
	}{
		{0, 0, 0, 0, 0},
		{1, 0, 0, 0, 0},
		{1_000_000, 500_000, 900_000, 50_000, 3600},
		{7, 3, 100, 100, 0.5},
		{-5, -5, -5, -5, -5},
	}
	for i, r := range rates {
		for j, in := range inputs {
			got := r.ComputeCost(in.p, in.c, in.cr, in.cw, in.a)
			want := naiveComputeCost(r, in.p, in.c, in.cr, in.cw, in.a)
			if !approxEqual(got, want) {
				t.Fatalf("rates[%d] inputs[%d]: ComputeCost=%v naive=%v (diverged)", i, j, got, want)
			}
		}
	}
	_ = m
}

func TestComputeCost_InvariantNeverNegativeNeverNaNNeverInf(t *testing.T) {
	m := testModel()
	extremes := []int{0, 1, -1, math.MaxInt32, math.MinInt32, 1 << 40, -(1 << 40)}
	for _, p := range extremes {
		for _, c := range extremes {
			for _, cr := range extremes {
				for _, cw := range extremes {
					got := m.ComputeCost(p, c, cr, cw, 0)
					if math.IsNaN(got) {
						t.Fatalf("NaN cost for (%d,%d,%d,%d)", p, c, cr, cw)
					}
					if math.IsInf(got, 0) {
						t.Fatalf("Inf cost for (%d,%d,%d,%d)", p, c, cr, cw)
					}
					if got < 0 {
						t.Fatalf("negative cost %v for (%d,%d,%d,%d)", got, p, c, cr, cw)
					}
				}
			}
		}
	}
}

func TestComputeCost_InvariantMonotonicInEachTokenBucket(t *testing.T) {
	m := testModel()
	base := m.ComputeCost(1000, 500, 200, 100, 10)
	more := []func(p, c, cr, cw int, a float64) (int, int, int, int, float64){
		func(p, c, cr, cw int, a float64) (int, int, int, int, float64) { return p + 1000, c, cr, cw, a },
		func(p, c, cr, cw int, a float64) (int, int, int, int, float64) { return p, c + 1000, cr, cw, a },
		func(p, c, cr, cw int, a float64) (int, int, int, int, float64) { return p + 1000, c, cr + 1000, cw, a },
		func(p, c, cr, cw int, a float64) (int, int, int, int, float64) { return p + 1000, c, cr, cw + 1000, a },
		func(p, c, cr, cw int, a float64) (int, int, int, int, float64) { return p, c, cr, cw, a + 60 },
	}
	for i, f := range more {
		p, c, cr, cw, a := f(1000, 500, 200, 100, 10)
		got := m.ComputeCost(p, c, cr, cw, a)
		if got < base {
			t.Fatalf("case %d: adding usage decreased cost: base=%v got=%v", i, base, got)
		}
	}
}

func TestComputeCost_InvariantConservationUnderUniformRate(t *testing.T) {
	uniform := Model{
		CostPer1KInput:      1,
		CostPer1KOutput:     1,
		CostPer1KCacheRead:  1,
		CostPer1KCacheWrite: 1,
		TokenMultiplier:     1,
	}
	splits := []struct{ prompt, cacheR, cacheW int }{
		{10000, 0, 0},
		{10000, 10000, 0},
		{10000, 0, 10000},
		{10000, 5000, 5000},
		{10000, 3333, 3333},
		{1, 1, 0},
		{1, 0, 1},
	}
	for _, s := range splits {
		got := uniform.ComputeCost(s.prompt, 0, s.cacheR, s.cacheW, 0)
		want := float64(s.prompt) / 1000.0
		if !approxEqual(got, want) {
			t.Fatalf("split prompt=%d cacheR=%d cacheW=%d: got %v want %v",
				s.prompt, s.cacheR, s.cacheW, got, want)
		}
	}
}

func FuzzComputeCost(f *testing.F) {
	f.Add(1000, 500, 200, 100, 30.0, 1.0, 1.0, 2.0, 0.1, 1.25)
	f.Add(0, 0, 0, 0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0)
	f.Add(-1, -1, -1, -1, -1.0, -1.0, 1.0, 1.0, 1.0, 1.0)
	f.Add(math.MaxInt32, math.MaxInt32, math.MaxInt32, math.MaxInt32, 1e9, 1.0, 1.0, 1.0, 1.0, 1.0)

	f.Fuzz(func(t *testing.T, prompt, completion, cacheR, cacheW int, audio,
		mult, costIn, costOut, costCacheR, costCacheW float64) {
		if math.IsNaN(mult) || math.IsNaN(costIn) || math.IsNaN(costOut) || math.IsNaN(costCacheR) || math.IsNaN(costCacheW) || math.IsNaN(audio) {
			t.Skip()
		}
		if math.IsInf(mult, 0) || math.IsInf(costIn, 0) || math.IsInf(costOut, 0) || math.IsInf(costCacheR, 0) || math.IsInf(costCacheW, 0) || math.IsInf(audio, 0) {
			t.Skip()
		}
		costIn = math.Abs(math.Mod(costIn, 1))
		costOut = math.Abs(math.Mod(costOut, 1))
		costCacheR = math.Abs(math.Mod(costCacheR, 1))
		costCacheW = math.Abs(math.Mod(costCacheW, 1))
		mult = math.Abs(math.Mod(mult, 1000))

		m := Model{
			CostPer1KInput:      costIn,
			CostPer1KOutput:     costOut,
			CostPer1KCacheRead:  costCacheR,
			CostPer1KCacheWrite: costCacheW,
			TokenMultiplier:     mult,
		}
		got := m.ComputeCost(prompt, completion, cacheR, cacheW, audio)
		if math.IsNaN(got) {
			t.Fatalf("NaN cost: model=%+v inputs=(%d,%d,%d,%d,%v)", m, prompt, completion, cacheR, cacheW, audio)
		}
		if math.IsInf(got, 0) {
			t.Fatalf("Inf cost: model=%+v inputs=(%d,%d,%d,%d,%v)", m, prompt, completion, cacheR, cacheW, audio)
		}
		if got < 0 {
			t.Fatalf("negative cost %v: model=%+v inputs=(%d,%d,%d,%d,%v)", got, m, prompt, completion, cacheR, cacheW, audio)
		}
		want := naiveComputeCost(m, prompt, completion, cacheR, cacheW, audio)
		if !approxEqual(got, want) {
			t.Fatalf("diverged from reference: got=%v want=%v model=%+v inputs=(%d,%d,%d,%d,%v)",
				got, want, m, prompt, completion, cacheR, cacheW, audio)
		}
	})
}

func BenchmarkComputeCost(b *testing.B) {
	m := testModel()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.ComputeCost(128_000, 4_000, 96_000, 8_000, 0)
	}
}

func BenchmarkComputeCost_NoCache(b *testing.B) {
	m := testModel()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.ComputeCost(2_000, 500, 0, 0, 0)
	}
}
