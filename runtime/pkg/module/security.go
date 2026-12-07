package module

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type SecurityGate interface {
	Authorize(ctx context.Context, moduleID, toolName string, params json.RawMessage) error
}

type PolicyEnforcer interface {
	Acquire(ctx context.Context, moduleID, toolName string) (release func(), err error)
}

var ErrUnauthorized = errors.New("unauthorized")

var ErrRateLimited = errors.New("rate limited")

type gateKey struct{}
type policyKey struct{}

func WithSecurityGate(ctx context.Context, g SecurityGate) context.Context {
	if g == nil {
		return ctx
	}
	return context.WithValue(ctx, gateKey{}, g)
}

func GateFrom(ctx context.Context) SecurityGate {
	g, _ := ctx.Value(gateKey{}).(SecurityGate)
	return g
}

func WithPolicyEnforcer(ctx context.Context, p PolicyEnforcer) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, policyKey{}, p)
}

func PolicyFrom(ctx context.Context) PolicyEnforcer {
	p, _ := ctx.Value(policyKey{}).(PolicyEnforcer)
	return p
}

func applyGuards(ctx context.Context, moduleID, toolName string, params json.RawMessage) (release func(), err error) {
	if g := GateFrom(ctx); g != nil {
		if err := g.Authorize(ctx, moduleID, toolName, params); err != nil {
			return nil, err
		}
	}
	if p := PolicyFrom(ctx); p != nil {
		return p.Acquire(ctx, moduleID, toolName)
	}
	return func() {}, nil
}

func resultFor(err error) tool.Result {
	if err == nil {
		return tool.Result{Success: true}
	}
	return tool.Result{Success: false, Error: err.Error()}
}
