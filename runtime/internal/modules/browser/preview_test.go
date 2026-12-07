package browser

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// The preview tab may reach the daemon that serves the app, and nothing else
// private: the exception is one host, not "private addresses allowed".
func TestPreviewTabLetsOnlyTheServingHostThrough(t *testing.T) {
	d := &driver{sessionKey: "s1", profile: true}
	previewTab(d, "s1", "127.0.0.1")
	if d.sessionKey != "s1#preview" || d.profile || !d.allowPriv {
		t.Fatalf("driver = %+v", d)
	}
	if err := d.domainOK("127.0.0.1"); err != nil {
		t.Fatalf("serving host refused: %v", err)
	}
	for _, h := range []string{"10.0.0.5", "192.168.1.1", "169.254.169.254", "localhost"} {
		if d.domainOK(h) == nil {
			t.Errorf("%s must stay blocked in the preview tab", h)
		}
	}
	if err := d.domainOK("8.8.8.8"); err != nil {
		t.Errorf("a public address must stay reachable: %v", err)
	}
}

func TestPreviewModeFollowsTheLastOpen(t *testing.T) {
	m := New()
	ctx := tool.WithIdentity(context.Background(), tool.Identity{SessionID: "s1"})
	m.setPreview("s1", "127.0.0.1")
	if d := m.driver(ctx, false); d.sessionKey != "s1#preview" {
		t.Fatalf("preview session must drive the preview tab, got %q", d.sessionKey)
	}
	m.setPreview("s1", "")
	if d := m.driver(ctx, false); d.sessionKey != "s1" || d.allowPriv {
		t.Fatalf("after a normal open the agent's own tab and rules apply, got %+v", d)
	}
}

func TestPreviewViewportIsRememberedPerSession(t *testing.T) {
	ctx := tool.WithIdentity(context.Background(), tool.Identity{UserID: "u1", SessionID: "s9"})
	if err := SetPreviewViewport(ctx, "s9", 100, 900); err == nil {
		t.Fatal("a pane smaller than 200px must be refused")
	}
	if err := SetPreviewViewport(ctx, "s9", 980, 1120); err != nil {
		t.Fatalf("no open tab is not an error: %v", err)
	}
	if w, h, ok := previewViewport("s9"); !ok || w != 980 || h != 1120 {
		t.Fatalf("got %dx%d %v", w, h, ok)
	}
	if _, _, ok := previewViewport("other"); ok {
		t.Fatal("sizes are per session")
	}
}

func TestOpenPreviewWithoutBuildSaysWhatToDo(t *testing.T) {
	Setup(Resolvers{Preview: func(context.Context) (string, string, bool) { return "", "", false }})
	t.Cleanup(func() { Setup(Resolvers{}) })
	ctx := tool.WithIdentity(context.Background(), tool.Identity{SessionID: "s1"})
	res, err := New().open(ctx, json.RawMessage(`{"preview":true}`))
	if err == nil || res.Success {
		t.Fatal("opening a preview that is not built must fail")
	}
}
