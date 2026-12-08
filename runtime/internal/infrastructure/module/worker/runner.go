package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"google.golang.org/grpc"

	"github.com/fluxrt/fluxrt/runtime/internal/application/core/servicebus"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/embeddings"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/gateway"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/service"
	workerfw "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

const EnvModules = "FLUXRT_WORKER_MODULES"

const EnvModuleConfigPrefix = "FLUXRT_MODULE_"
const EnvModuleConfigSuffix = "_CONFIG"

type Options struct {
	Registry *pkgmodule.Registry

	Logger *slog.Logger
}

func Defaults() Options {
	return Options{
		Registry: pkgmodule.Default,
		Logger:   slog.Default(),
	}
}

func Run(opts Options) error {
	if opts.Registry == nil {
		opts.Registry = pkgmodule.Default
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	log := opts.Logger

	hs, err := workerfw.ReadEnvHandshake()
	if err != nil {
		return fmt.Errorf("worker: handshake: %w", err)
	}

	modIDs := parseModulesEnv(os.Getenv(EnvModules))
	log.Info("worker starting",
		slog.String("kind", string(hs.Kind)),
		slog.Int("modules", len(modIDs)),
		slog.String("module_ids", strings.Join(modIDs, ",")),
	)

	bus, err := startModules(opts, modIDs)
	if err != nil {
		return fmt.Errorf("worker: start modules: %w", err)
	}

	workerID := fmt.Sprintf("%s#%d", hs.Kind, os.Getpid())
	emb, rer := dialServices(log)
	svc := newModuleService(bus, workerID, emb, rer)

	return workerfw.Run(workerfw.ServerConfig{
		Handshake: hs,
		BindAddr:  workerfw.BindAddrFromEnv(),
		Register: func(s *grpc.Server) {
			service.RegisterService(s, svc)
		},
	})
}

func startModules(opts Options, ids []string) (*servicebus.Bus, error) {
	bus := servicebus.New()
	ctx := context.Background()
	for _, id := range ids {
		if !opts.Registry.Has(id) {
			return nil, fmt.Errorf("module %q not in registry (forgot import _ %q in cmd/fluxrt-worker ?)",
				id, "internal/modules/"+id)
		}
		mod, err := opts.Registry.Get(id)
		if err != nil {
			return nil, fmt.Errorf("instantiate %s: %w", id, err)
		}
		cfg, err := loadModuleConfig(id)
		if err != nil {
			return nil, fmt.Errorf("decode config for %s: %w", id, err)
		}
		if err := mod.Init(ctx, cfg); err != nil {
			return nil, fmt.Errorf("init %s: %w", id, err)
		}
		if err := mod.Start(ctx); err != nil {
			return nil, fmt.Errorf("start %s: %w", id, err)
		}
		if err := bus.Register(mod); err != nil {
			return nil, fmt.Errorf("register %s: %w", id, err)
		}
		opts.Logger.Info("module started",
			slog.String("module_id", id),
			slog.Int("tools", len(mod.Manifest().Tools)),
		)
	}
	return bus, nil
}

func parseModulesEnv(v string) []string {
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func dialServices(log *slog.Logger) (pkgmodule.Embedder, pkgmodule.Reranker) {
	addr := os.Getenv(gateway.EnvGatewayAddr)
	secret := os.Getenv(gateway.EnvGatewaySecret)
	if addr == "" {
		return nil, nil
	}
	cc, err := gateway.Dial(addr, secret)
	if err != nil {
		log.Warn("worker: gateway dial failed, daemon services unavailable", slog.String("addr", addr), slog.String("err", err.Error()))
		return nil, nil
	}
	log.Info("worker: service gateway connected", slog.String("addr", addr))
	c := embeddings.NewDirectClient(cc)
	return embedderAdapter{c: c}, rerankerAdapter{c: c}
}

type embedderAdapter struct{ c *embeddings.Client }

func (a embedderAdapter) EmbedModel(ctx context.Context, model, role string, texts []string) ([][]float32, int, error) {
	vecs, dim, err := a.c.EmbedModel(ctx, model, role, texts)
	if err != nil {
		return nil, 0, err
	}
	out := make([][]float32, len(vecs))
	for i, v := range vecs {
		out[i] = []float32(v)
	}
	return out, dim, nil
}

type rerankerAdapter struct{ c *embeddings.Client }

func (a rerankerAdapter) Rerank(ctx context.Context, model, query string, docs []string) ([]float32, error) {
	return a.c.Rerank(ctx, model, query, docs)
}

func loadModuleConfig(id string) (map[string]any, error) {
	key := EnvModuleConfigPrefix + strings.ToUpper(id) + EnvModuleConfigSuffix
	v := os.Getenv(key)
	if v == "" {
		return nil, nil
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(v), &cfg); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", key, err)
	}
	return cfg, nil
}
