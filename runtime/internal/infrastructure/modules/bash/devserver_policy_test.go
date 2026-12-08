package bash

import (
	"context"
	"testing"
)

func TestDevServerPolicy_OffOnASharedServerOnlyStopsLongRunningServers(t *testing.T) {
	for _, cmd := range []string{"npm run dev", "pnpm dev", "npx vite", "next dev -p 3000", "python -m http.server 8000", "cd site && yarn start"} {
		if devServerRefusal(cmd) == "" {
			t.Fatalf("%q is refused when dev servers are off", cmd)
		}
	}
	for _, cmd := range []string{"npm run build", "npm install", "vite build", "ls -la", "echo 'npm run dev'"} {
		if msg := devServerRefusal(cmd); msg != "" {
			t.Fatalf("%q is allowed: %s", cmd, msg)
		}
	}
}

func TestDevServerPolicy_ReadFromConfigOrEnvAndOpenByDefault(t *testing.T) {
	m := New()
	if err := m.Init(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if m.cfg.AllowDevServers != nil || m.cfg.BackgroundMaxSeconds != 0 {
		t.Fatal("desktop default: dev servers allowed and no background cap")
	}
	t.Setenv("FLUXRT_BASH_ALLOW_DEV_SERVERS", "false")
	t.Setenv("FLUXRT_BASH_BACKGROUND_MAX_SECONDS", "600")
	m = New()
	if err := m.Init(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if m.cfg.AllowDevServers == nil || *m.cfg.AllowDevServers || m.cfg.BackgroundMaxSeconds != 600 {
		t.Fatalf("env turns them on for a shared server: %+v", m.cfg)
	}
	m = New()
	if err := m.Init(context.Background(), map[string]any{"allow_dev_servers": true}); err != nil {
		t.Fatal(err)
	}
	if m.cfg.AllowDevServers == nil || !*m.cfg.AllowDevServers {
		t.Fatal("explicit config wins over env")
	}
}
