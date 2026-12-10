package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeApp(t *testing.T, yaml string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLint_KnowsEveryModuleTheDaemonRuns(t *testing.T) {
	dir := writeApp(t, `app:
  app_id: shop
  name: Shop
runtime:
  mode: conversation
tools:
  modules:
    decide: {}
    whatsapp: {}
agents:
  - id: main
    system_prompt: Answer the customer.
    brain:
      provider: openai
      model: gpt-5
      config:
        api_key: "{{env.OPENAI_API_KEY}}"
`)
	var out, errOut bytes.Buffer
	if code := runLint(filepath.Join(dir, "missing-config.yaml"), []string{dir}, &out, &errOut); code != 0 {
		t.Fatalf("a valid app is refused (%d):\n%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `OK: app "shop"`) {
		t.Fatalf("the result names the app: %q", out.String())
	}
	if strings.Contains(errOut.String(), "warning") {
		t.Fatalf("the documented way to pass a key raises no warning:\n%s", errOut.String())
	}
}

func TestLint_RefusesABrokenAppAndExplainsUsage(t *testing.T) {
	dir := writeApp(t, "app:\n  app_id: shop\ntools:\n  modules:\n    teleport: {}\n")
	var out, errOut bytes.Buffer
	if code := runLint("", []string{dir}, &out, &errOut); code != 1 {
		t.Fatalf("an unknown module fails the lint, got exit %d:\n%s", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "teleport") {
		t.Fatalf("the error names the module:\n%s", errOut.String())
	}
	if code := runLint("", nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "usage: fluxrtd lint") {
		t.Fatalf("no argument prints the usage: %d", code)
	}
}
