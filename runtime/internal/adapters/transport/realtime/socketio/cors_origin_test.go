package socketio

import "testing"

// A published project's site must reach the socket like it reaches the HTTP
// API; anything else stays refused.
func TestCorsAdmitsStaticAndProjectOrigins(t *testing.T) {
	project := func(o string) bool { return o == "https://app.example" }
	c := corsFromOrigins([]string{"http://localhost:3000"}, project)
	for origin, want := range map[string]bool{
		"http://localhost:3000": true,
		"https://app.example":   true,
		"https://evil.example":  false,
	} {
		if got := c.IsOriginAllowed(origin, c.Origin); got != want {
			t.Errorf("%s: got %v, want %v", origin, got, want)
		}
	}
	if static := corsFromOrigins([]string{"http://localhost:3000"}, nil); static.IsOriginAllowed("https://app.example", static.Origin) {
		t.Error("without a project checker only the static list is allowed")
	}
}
