package commands

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
)

func TestPickChatApp(t *testing.T) {
	one := []client.App{{AppID: "my-app", Name: "My App"}}
	two := []client.App{{AppID: "shop"}, {AppID: "my-app"}}

	if app, err := pickChatApp(one, ""); err != nil || app.AppID != "my-app" {
		t.Fatalf("the only installed app is used without an id: got %q, %v", app.AppID, err)
	}
	if app, err := pickChatApp(two, "shop"); err != nil || app.AppID != "shop" {
		t.Fatalf("the named app is used: got %q, %v", app.AppID, err)
	}
	if _, err := pickChatApp(two, ""); err == nil || !strings.Contains(err.Error(), "my-app, shop") {
		t.Fatalf("several apps without an id lists them: %v", err)
	}
	if _, err := pickChatApp(one, "missing"); err == nil || !strings.Contains(err.Error(), "fluxrt install") {
		t.Fatalf("an app that is not installed says how to install it: %v", err)
	}
	if _, err := pickChatApp(nil, ""); err == nil || !strings.Contains(err.Error(), "no app is installed") {
		t.Fatalf("no app installed says so: %v", err)
	}
}
