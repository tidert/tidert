package middleware

import (
	"log/slog"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
)

type constructor func(cfg map[string]any, deps Deps) (ports.AppMiddleware, error)

var builtins = map[string]constructor{
	"mask_secrets":    newMaskSecrets,
	"prompt_inject":   newPromptInject,
	"content_filter":  newContentFilter,
	"rag_inject":      newRagInject,
	"response_filter": newResponseFilter,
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

func Build(entries []schema.MiddlewareEntry, deps Deps, logger *slog.Logger) *Pipeline {
	if logger == nil {
		logger = slog.Default()
	}
	var chain []ports.AppMiddleware
	for _, e := range entries {
		if e.Name == "" {
			continue
		}
		if e.Enabled != nil && !*e.Enabled {
			continue
		}
		var (
			mw  ports.AppMiddleware
			err error
		)
		switch {
		case e.Name == "custom":
			if deps.CustomFactory == nil {
				logger.Warn("app_middleware_custom_not_wired", slog.String("name", e.Name))
				continue
			}
			mw, err = deps.CustomFactory(e.Name, e.Config)
		default:
			ctor, ok := builtins[e.Name]
			if !ok {
				logger.Warn("app_middleware_unknown", slog.String("name", e.Name))
				continue
			}
			mw, err = ctor(e.Config, deps)
		}
		if err != nil {
			logger.Warn("app_middleware_config_error", slog.String("name", e.Name), slog.String("err", err.Error()))
			continue
		}
		chain = append(chain, mw)
	}
	if len(chain) == 0 {
		return nil
	}
	return New(chain, logger)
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

func cfgBool(cfg map[string]any, key string, def bool) bool {
	if cfg == nil {
		return def
	}
	if b, ok := cfg[key].(bool); ok {
		return b
	}
	return def
}

func cfgStrSlice(cfg map[string]any, key string) []string {
	if cfg == nil {
		return nil
	}
	switch v := cfg[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
