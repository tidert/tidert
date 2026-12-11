package appmgr_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/hostenv"
)

func repoChatSimpleDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "chat-simple"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.yaml")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInstall_LiveChatBundle_Compiles_AndEmbedsAnthropicKey(t *testing.T) {
	hostenv.Allow(true, nil)
	t.Cleanup(func() { hostenv.Allow(false, nil) })
	const fakeKey = "sk-openai-livetest-resolved-by-go-test"
	t.Setenv("OPENAI_API_KEY", fakeKey)

	m, _, _ := newTestManager(t)
	src := repoChatSimpleDir(t)

	ctx := context.Background()
	meta, err := m.Install(ctx, src, "")
	if err != nil {
		t.Fatalf("install chat-simple : %v", err)
	}
	if meta.AppID != "chat-simple" {
		t.Errorf("app_id = %q, want chat-simple", meta.AppID)
	}
	if meta.Version != "0.1.0" {
		t.Errorf("version = %q, want 0.1.0", meta.Version)
	}
	if meta.BYOK {
		t.Error("BYOK should default to false at install ; operator flips it explicitly")
	}

	ra, err := m.Get(ctx, "chat-simple")
	if err != nil {
		t.Fatalf("get chat-simple : %v", err)
	}
	if len(ra.Definition.Agents) != 1 {
		t.Fatalf("agents = %d, want 1", len(ra.Definition.Agents))
	}
	agent := ra.Definition.Agents[0]
	if agent.ID != "assistant" {
		t.Errorf("agent id = %q, want assistant", agent.ID)
	}
	if agent.Brain.Provider != "openai" {
		t.Errorf("provider = %q, want openai", agent.Brain.Provider)
	}
	if agent.Brain.Model != "gpt-5-mini" {
		t.Errorf("model = %q", agent.Brain.Model)
	}

	gotKey, ok := agent.Brain.Config["api_key"].(string)
	if !ok {
		t.Fatalf("brain.config.api_key is not a string : %T", agent.Brain.Config["api_key"])
	}
	if gotKey != fakeKey {
		t.Errorf("api_key not resolved by compiler : got %q, want %q", gotKey, fakeKey)
	}
}

func TestInstall_LiveChatBundle_MissingEnvKeyPassesThrough(t *testing.T) {
	os.Unsetenv("OPENAI_API_KEY")

	m, _, _ := newTestManager(t)
	src := repoChatSimpleDir(t)

	if _, err := m.Install(context.Background(), src, ""); err != nil {
		t.Fatalf("install with missing env should still succeed (lenient mode) : %v", err)
	}
	ra, err := m.Get(context.Background(), "chat-simple")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := ra.Definition.Agents[0].Brain.Config["api_key"].(string)
	if got != "{{env.OPENAI_API_KEY}}" {
		t.Errorf("placeholder not preserved : got %q", got)
	}
}
