package runtime

import (
	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"
)

var (
	_ agentrun.Runner               = (*Engine)(nil)
	_ agentrun.OneShotInvoker       = (*Engine)(nil)
	_ agentrun.ToolExecutor         = (*Engine)(nil)
	_ agentrun.VoiceContextProvider = (*Engine)(nil)
	_ agentrun.SessionPrewarmer     = (*Engine)(nil)
	_ agentrun.BusinessVarExpander  = (*Engine)(nil)
)

var (
	_ agentrun.ToolSurfaceDebugger = (*Engine)(nil)
	_ agentrun.RealtimeToolHost    = (*Engine)(nil)
)

func (e *Engine) ContextCacheDebug() []string {
	if cb, ok := e.Context.(interface{ CacheDebug() []string }); ok {
		return cb.CacheDebug()
	}
	return nil
}
