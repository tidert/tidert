package safeurl

import "testing"

func TestOnThisMachine_OnlyALoopbackHostIsThisMachine(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://localhost:11434/v1":     true,
		"http://127.0.0.1:1234/v1":      true,
		"http://[::1]:8080/v1":          true,
		"http://ollama.localhost:11434": true,
		"https://api.openai.com/v1":     false,
		"http://10.0.0.5:8000/v1":       false,
		"http://localhost.evil.com/v1":  false,
		"":                              false,
		"not a url":                     false,
	} {
		if got := OnThisMachine(raw); got != want {
			t.Errorf("OnThisMachine(%q) = %v, want %v", raw, got, want)
		}
	}
}
