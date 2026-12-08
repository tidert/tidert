package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

type fakeOneShotApps struct {
	app *appmgr.RuntimeApp
	err error
}

func (f *fakeOneShotApps) Get(_ context.Context, _ string) (*appmgr.RuntimeApp, error) {
	return f.app, f.err
}

func oneShotApp() *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "target", Visibility: appmgr.VisibilityProduction},
		Definition: &schema.AppDefinition{
			Runtime: &schema.RuntimeBlock{
				Mode:  schema.ModeOneShot,
				Input: &schema.InputConfig{Required: boolPtr(true)},
			},
		},
	}
}

func TestInvokeOneShot_RejectsWrongMode(t *testing.T) {
	app := oneShotApp()
	app.Definition.Runtime.Mode = schema.ModeConversation
	e := &Engine{Apps: &fakeOneShotApps{app: app}}
	_, err := e.InvokeOneShot(context.Background(), OneShotInvokeRequest{TargetAppID: "target", Input: "hi"})
	if !errors.Is(err, ErrOneShotNotOneShotMode) {
		t.Fatalf("got %v, want ErrOneShotNotOneShotMode", err)
	}
}

func TestInvokeOneShot_RejectsAppNotFound(t *testing.T) {
	e := &Engine{Apps: &fakeOneShotApps{err: appmgr.ErrAppNotFound}}
	_, err := e.InvokeOneShot(context.Background(), OneShotInvokeRequest{TargetAppID: "missing", Input: "hi"})
	if !errors.Is(err, ErrOneShotAppNotFound) {
		t.Fatalf("got %v, want ErrOneShotAppNotFound", err)
	}
}

func TestInvokeOneShot_RejectsACL(t *testing.T) {
	app := oneShotApp()
	app.Meta.Visibility = appmgr.VisibilityDebug
	app.Meta.OwnerUserID = "someone-else"
	e := &Engine{Apps: &fakeOneShotApps{app: app}}
	_, err := e.InvokeOneShot(context.Background(), OneShotInvokeRequest{TargetAppID: "target", UserID: "caller", Input: "hi"})
	if !errors.Is(err, ErrOneShotAppNotFound) {
		t.Fatalf("got %v, want ErrOneShotAppNotFound (ACL)", err)
	}
}

func TestInvokeOneShot_RejectsMissingRequiredInput(t *testing.T) {
	e := &Engine{Apps: &fakeOneShotApps{app: oneShotApp()}}
	_, err := e.InvokeOneShot(context.Background(), OneShotInvokeRequest{TargetAppID: "target", Input: "   "})
	if !errors.Is(err, ErrOneShotInputRequired) {
		t.Fatalf("got %v, want ErrOneShotInputRequired", err)
	}
}

func TestInvokeOneShot_RejectsInvalidJSONInput(t *testing.T) {
	app := oneShotApp()
	app.Definition.Runtime.Input.Type = schema.InputJSON
	e := &Engine{Apps: &fakeOneShotApps{app: app}}
	_, err := e.InvokeOneShot(context.Background(), OneShotInvokeRequest{TargetAppID: "target", Input: "not json"})
	if !errors.Is(err, ErrOneShotInputInvalid) {
		t.Fatalf("got %v, want ErrOneShotInputInvalid", err)
	}
}

func TestInvokeOneShot_RejectsUnsupportedInputType(t *testing.T) {
	app := oneShotApp()
	app.Definition.Runtime.Input.Type = schema.InputImage
	e := &Engine{Apps: &fakeOneShotApps{app: app}}
	_, err := e.InvokeOneShot(context.Background(), OneShotInvokeRequest{TargetAppID: "target", Input: "some-blob-ref"})
	if !errors.Is(err, ErrOneShotInputUnsupported) {
		t.Fatalf("got %v, want ErrOneShotInputUnsupported", err)
	}
}

func TestInvokeOneShot_RejectsDepthExceeded(t *testing.T) {
	e := &Engine{Apps: &fakeOneShotApps{app: oneShotApp()}, MaxCallAppDepth: 2}
	ctx := withCallAppDepth(context.Background(), 2)
	_, err := e.InvokeOneShot(ctx, OneShotInvokeRequest{TargetAppID: "target", Input: "hi"})
	if !errors.Is(err, ErrOneShotDepthExceeded) {
		t.Fatalf("got %v, want ErrOneShotDepthExceeded", err)
	}
}
