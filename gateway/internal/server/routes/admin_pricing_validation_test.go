package routes

import "testing"

func TestValidateModelPricing(t *testing.T) {
	cases := []struct {
		name   string
		fields map[string]float64
		ok     bool // true = should pass (empty msg)
	}{
		{"normal cheap model", map[string]float64{
			"cost_per_1k_input_tokens":  0.00014,
			"cost_per_1k_output_tokens": 0.00028,
		}, true},
		{"premium model (o1-pro output ~0.6/1k)", map[string]float64{
			"cost_per_1k_input_tokens":  0.15,
			"cost_per_1k_output_tokens": 0.60,
		}, true},
		{"free model (zero price)", map[string]float64{
			"cost_per_1k_input_tokens":  0,
			"cost_per_1k_output_tokens": 0,
		}, true},
		{"gross x1000 error caught (140/1k)", map[string]float64{
			"cost_per_1k_input_tokens": 140.0,
		}, false},
		{"just over the 1/1k ceiling", map[string]float64{
			"cost_per_1k_output_tokens": 1.5,
		}, false},
		{"negative price rejected", map[string]float64{
			"cost_per_1k_input_tokens": -0.01,
		}, false},
		{"token_multiplier zero rejected (would make usage free)", map[string]float64{
			"token_multiplier": 0,
		}, false},
		{"token_multiplier negative rejected", map[string]float64{
			"token_multiplier": -1,
		}, false},
		{"token_multiplier sane", map[string]float64{
			"token_multiplier": 2.3,
		}, true},
		{"audio price high is allowed (different unit)", map[string]float64{
			"cost_per_minute_audio": 5.0,
		}, true},
		{"audio price negative rejected", map[string]float64{
			"cost_per_minute_audio": -1,
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := validateModelPricing(tc.fields)
			if tc.ok && msg != "" {
				t.Fatalf("expected pass, got rejection: %s", msg)
			}
			if !tc.ok && msg == "" {
				t.Fatal("expected rejection, got pass")
			}
		})
	}
}

func TestToFloat(t *testing.T) {
	if f, ok := toFloat(float64(1.5)); !ok || f != 1.5 {
		t.Fatalf("float64: %v %v", f, ok)
	}
	if f, ok := toFloat(3); !ok || f != 3 {
		t.Fatalf("int: %v %v", f, ok)
	}
	if _, ok := toFloat("nope"); ok {
		t.Fatal("string must not coerce")
	}
	if _, ok := toFloat(nil); ok {
		t.Fatal("nil must not coerce")
	}
}
