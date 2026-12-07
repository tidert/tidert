package toolmw

import (
	"context"
	"log/slog"
)

type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

type ToolSuggestion struct {
	ModuleID    string
	ToolName    string
	Description string
}

type ToolResolver func(moduleID, toolName string) []ToolSuggestion

type Deps struct {
	Embedder     Embedder
	ToolResolver ToolResolver
	Logger       *slog.Logger
}

type constructor func(cfg map[string]any, deps Deps) (Middleware, error)

var builtins = map[string]constructor{
	"retry":           newRetry,
	"timeout":         newTimeout,
	"circuit_breaker": newCircuitBreaker,
	"audit":           newAudit,
	"dedup":           newDedup,
	"semantic_cache":  newSemanticCache,
	"auto_heal":       newAutoHeal,
	"cross_context":   newCrossContext,
	"budget":          newBudget,
}

func BuiltinNames() []string {
	out := make([]string, 0, len(builtins))
	for n := range builtins {
		out = append(out, n)
	}
	return out
}

func IsBuiltin(name string) bool {
	_, ok := builtins[name]
	return ok
}

func Build(entries []map[string]any, deps Deps, logger *slog.Logger) *Pipeline {
	if logger == nil {
		logger = slog.Default()
	}
	deps.Logger = logger
	var chain []Middleware
	for _, e := range entries {
		name, cfg, enabled := entryFields(e)
		if name == "" || !enabled {
			continue
		}
		ctor, ok := builtins[name]
		if !ok {
			logger.Warn("tool_middleware_unknown", slog.String("name", name))
			continue
		}
		mw, err := ctor(cfg, deps)
		if err != nil {
			logger.Warn("tool_middleware_config_error", slog.String("name", name), slog.String("err", err.Error()))
			continue
		}
		chain = append(chain, mw)
	}
	return New(chain, logger)
}

func entryFields(e map[string]any) (name string, cfg map[string]any, enabled bool) {
	enabled = true
	if n, ok := e["name"].(string); ok && n != "" {
		name = n
		if c, ok := e["config"].(map[string]any); ok {
			cfg = c
		}
		if b, ok := e["enabled"].(bool); ok {
			enabled = b
		}
		return name, cfg, enabled
	}
	if len(e) == 1 {
		for k, v := range e {
			name = k
			if c, ok := v.(map[string]any); ok {
				cfg = c
				if b, ok := c["enabled"].(bool); ok {
					enabled = b
				}
			}
		}
	}
	return name, cfg, enabled
}

func cfgStr(cfg map[string]any, key, def string) string {
	if cfg == nil {
		return def
	}
	if s, ok := cfg[key].(string); ok {
		return s
	}
	return def
}

func cfgInt(cfg map[string]any, key string, def int) int {
	if cfg == nil {
		return def
	}
	switch v := cfg[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return def
}

func cfgFloat(cfg map[string]any, key string, def float64) float64 {
	if cfg == nil {
		return def
	}
	switch v := cfg[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return def
}

func cfgBool(cfg map[string]any, key string, def bool) bool {
	if cfg == nil {
		return def
	}
	if b, ok := cfg[key].(bool); ok {
		return b
	}
	return def
}
