package realtime

import (
	"context"
	"errors"
)

type ToolsFunc struct {
	SpecsFn   func() []ToolSpec
	ExecuteFn func(ctx context.Context, callID, name, argsJSON string) (string, error)
}

func (t ToolsFunc) Specs() []ToolSpec {
	if t.SpecsFn == nil {
		return nil
	}
	return t.SpecsFn()
}

func (t ToolsFunc) Execute(ctx context.Context, callID, name, argsJSON string) (string, error) {
	if t.ExecuteFn == nil {
		return "", errors.New("realtime: no tool executor wired")
	}
	return t.ExecuteFn(ctx, callID, name, argsJSON)
}

var _ Tools = ToolsFunc{}
