package bash

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func TestSandbox_AnAgentReadsItsOwnCompanyLogoButNeverAnotherCompanys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	m, _ := sandboxedModule(t)
	for user, body := range map[string]string{"alice": "alice-logo-bytes", "bob": "bob-logo-bytes"} {
		dir := workdir.CompanyAssetsDir(home, user)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "logo.png"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(user, cmd string) runResult {
		ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "fluxrt-finance", SessionID: "s-" + user, UserID: user})
		raw, _ := json.Marshal(runParams{Command: cmd})
		res, err := m.run(ctx, raw)
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		rr, _ := res.Data.(runResult)
		return rr
	}
	alice := workdir.CompanyAssetsDir(home, "alice")
	bob := workdir.CompanyAssetsDir(home, "bob")
	if out := run("alice", `cat "$FLUXRT_COMPANY_FILES/logo.png"`); !strings.Contains(out.Stdout, "alice-logo-bytes") {
		t.Fatalf("the engine finds the company files through FLUXRT_COMPANY_FILES: %+v", out)
	}
	if out := run("alice", "cat "+filepath.Join(alice, "logo.png")); !strings.Contains(out.Stdout, "alice-logo-bytes") {
		t.Fatalf("the agent can print its company's logo: %+v", out)
	}
	if out := run("alice", "cat "+filepath.Join(bob, "logo.png")+"; ls "+filepath.Dir(alice)); strings.Contains(out.Stdout, "bob-logo-bytes") || strings.Contains(out.Stdout, "bob") {
		t.Fatalf("another company's logo is invisible: %+v", out)
	}
	if out := run("alice", "echo x > "+filepath.Join(alice, "logo.png")+"; cat "+filepath.Join(alice, "logo.png")); !strings.Contains(out.Stdout, "alice-logo-bytes") {
		t.Fatalf("the agent cannot overwrite the logo: %+v", out)
	}
}
