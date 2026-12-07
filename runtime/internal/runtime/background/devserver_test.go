package background

import "testing"

func TestLiveDevServerURL(t *testing.T) {
	m := New()

	// No session → empty.
	if got := m.LiveDevServerURL("s1"); got != "" {
		t.Fatalf("unknown session = %q, want empty", got)
	}

	tbl := m.tableFor("s1")
	mk := func(state, out string) *task {
		tk := &task{live: &liveLog{}}
		tk.state.Store(state)
		if out != "" {
			_, _ = tk.live.Write([]byte(out))
		}
		return tk
	}
	tbl.tasks["installing"] = mk("running", "npm install: added 210 packages")
	tbl.tasks["done"] = mk("completed", "➜ Local: http://localhost:9999/")

	// A completed server task is not "live" → empty.
	if got := m.LiveDevServerURL("s1"); got != "" {
		t.Fatalf("only completed server = %q, want empty", got)
	}

	tbl.tasks["dev"] = mk("running", "- ready started server on http://localhost:3000")
	if got := m.LiveDevServerURL("s1"); got != "http://localhost:3000/" {
		t.Fatalf("live dev = %q, want http://localhost:3000/", got)
	}
}

func TestDetectLocalServerURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"vite", "  ➜  Local:   http://localhost:5173/", "http://localhost:5173/"},
		{"next", "- ready started server on http://localhost:3000", "http://localhost:3000/"},
		{"127.0.0.1", "Server running at http://127.0.0.1:8080/", "http://127.0.0.1:8080/"},
		{"0.0.0.0 rewritten", "Listening on http://0.0.0.0:4000", "http://localhost:4000/"},
		{"keeps path", "open http://localhost:3000/dashboard now", "http://localhost:3000/dashboard"},
		{"ansi wrapped", "\x1b[32m➜\x1b[0m Local: \x1b[36mhttp://localhost:5173/\x1b[0m", "http://localhost:5173/"},
		{"no url", "npm install: added 210 packages", ""},
		{"non-loopback ignored", "deploying to http://example.com:8080", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := detectLocalServerURL(c.in); got != c.want {
				t.Fatalf("detectLocalServerURL(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
