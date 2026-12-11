package servicebus

import (
	"context"
	"fmt"
	"sync"

	"github.com/tidert/tidert/runtime/internal/domain/module"
	"github.com/tidert/tidert/runtime/internal/domain/ports"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

type Bus struct {
	mu      sync.RWMutex
	modules map[string]module.Module
}

func New() *Bus {
	return &Bus{modules: make(map[string]module.Module)}
}

func (b *Bus) Register(m module.Module) error {
	if m == nil {
		return fmt.Errorf("servicebus: nil module")
	}
	id := m.Manifest().ID
	if id == "" {
		return fmt.Errorf("servicebus: module has empty ID")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.modules[id] = m
	return nil
}

func (b *Bus) Unregister(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.modules, id)
	return nil
}

func (b *Bus) Get(id string) (module.Module, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	m, ok := b.modules[id]
	return m, ok
}

func (b *Bus) List() []module.Module {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]module.Module, 0, len(b.modules))
	for _, m := range b.modules {
		out = append(out, m)
	}
	return out
}

func (b *Bus) Call(ctx context.Context, moduleID, toolName string, params []byte) (tool.Result, error) {
	m, ok := b.Get(moduleID)
	if !ok {
		return tool.Result{Success: false, Error: "module not found"}, fmt.Errorf("servicebus: module %q not registered", moduleID)
	}
	return m.Invoke(ctx, toolName, params)
}

var _ ports.ServiceBus = (*Bus)(nil)
