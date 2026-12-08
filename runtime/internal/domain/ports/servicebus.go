package ports

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type ServiceBus interface {
	Register(m module.Module) error
	Unregister(id string) error
	Get(id string) (module.Module, bool)
	List() []module.Module
	Call(ctx context.Context, moduleID, toolName string, params []byte) (tool.Result, error)
}
