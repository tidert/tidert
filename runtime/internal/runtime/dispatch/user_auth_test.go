package dispatch

import (
	"context"
	"errors"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/service"
	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type authFor map[string]string

func (a authFor) ResolveAuth(_ context.Context, userID, _, _, _ string) (*service.AuthContext, *service.AuthChallenge, error) {
	switch tok := a[userID]; tok {
	case "":
		return nil, nil, errors.New("no token")
	case "sign-in":
		return nil, &service.AuthChallenge{Provider: "p"}, nil
	default:
		return &service.AuthContext{Token: tok}, nil, nil
	}
}

type authBus struct {
	ports.ServiceBus
	call func(ctx context.Context, moduleID string)
}

func (b *authBus) Call(ctx context.Context, moduleID, _ string, _ []byte) (tool.Result, error) {
	b.call(ctx, moduleID)
	return tool.Result{Success: true}, nil
}

// A server is called with the token of the calling user, or not at all.
func TestUserAuth_TheCallersTokenReachesTheModule(t *testing.T) {
	var got []string
	bus := &authBus{call: func(ctx context.Context, moduleID string) {
		ac, _ := pkgmodule.AuthContextFrom(ctx)
		got = append(got, moduleID+":"+ac.Token)
	}}
	a := &BusAdapter{Bus: bus, UserAuth: authFor{"anna": "tok-anna", "zoe": "sign-in"}}
	call := func(user, module string) tool.Result {
		ctx := tool.WithIdentity(context.Background(), tool.Identity{UserID: user, AppID: "app"})
		res, _ := a.callBus(ctx, "app", module, "mcp_host__read", nil)
		return res
	}
	if res := call("anna", "mcp"); !res.Success || got[0] != "mcp:tok-anna" {
		t.Fatalf("anna's call carries her token: %+v %v", res, got)
	}
	for _, user := range []string{"bob", "zoe"} {
		if res := call(user, "mcp"); res.Success || len(got) != 1 {
			t.Fatalf("%s has no token: the server is not called: %+v %v", user, res, got)
		}
	}
	if res := call("bob", "filesystem"); !res.Success || got[1] != "filesystem:" {
		t.Fatalf("other modules get no user token: %+v %v", res, got)
	}
}
