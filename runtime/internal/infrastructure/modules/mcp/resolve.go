package mcp

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func (m *Module) resolveServer(ctx context.Context, id string, sc schema.MCPServerConfig, autoInstall bool) (connectSpec, bool) {
	// A bare reference (no transport/command/url of its own) tries the
	// caller's own managed install - Reveal() is scoped to callerUserID(ctx),
	// so this can never resolve another user's server - before falling back
	// to the generic static catalog: a personally-connected install (real
	// OAuth token, a key the user actually pasted in) is more likely to work
	// than a catalog entry that expects an env var set on the daemon host,
	// so it takes priority when both exist for the same id. Only reached
	// when sc itself declares nothing - an app.yaml with its own
	// command/url/transport is never second-guessed against the vault.
	if sc.Via != "smithery" && sc.Command == "" && sc.URL == "" && sc.Transport == "" {
		if spec, ok := m.resolveFromManaged(ctx, id); ok {
			return spec, true
		}
	}
	return resolveServerSpec(ctx, id, sc, autoInstall)
}

// resolveFromManaged looks up id in the caller's own managed-server vault
// (the dashboard "Install" flow, POST /api/mcp/servers) and, if present,
// resolves it to a connectSpec with real per-user secrets merged into Env.
// Returns false whenever there's no authenticated caller, no managed store
// wired (Setup was never called, e.g. the oauth sealer key is unavailable),
// or no install under that id for that user - resolveServerSpec's other
// paths (catalog, registry search) still get a chance in every such case.
func (m *Module) resolveFromManaged(ctx context.Context, id string) (connectSpec, bool) {
	if m.managed == nil {
		return connectSpec{}, false
	}
	userID := callerUserID(ctx)
	if userID == "" {
		return connectSpec{}, false
	}
	ms, secrets, ok, err := m.managed.Reveal(ctx, userID, id)
	if err != nil || !ok {
		return connectSpec{}, false
	}
	env := make(map[string]string, len(ms.Env)+len(secrets))
	maps.Copy(env, ms.Env)
	maps.Copy(env, secrets)
	transport := ms.Transport
	if transport == "" {
		transport = "stdio"
	}
	return connectSpec{
		Transport: transport,
		Command:   ms.Command,
		Args:      ms.Args,
		Env:       env,
		URL:       ms.URL,
		Timeout:   defaultTimeout,
	}, true
}

func resolveServerSpec(ctx context.Context, id string, sc schema.MCPServerConfig, autoInstall bool) (connectSpec, bool) {
	if sc.Via == "smithery" {
		spec, err := resolveSmithery(id, sc)
		if err != nil {
			return connectSpec{}, false
		}
		return spec, true
	}
	if sc.Command != "" || sc.URL != "" || sc.Transport != "" {
		return toConnectSpec(sc)
	}
	if entry, ok := catalogLookup(id); ok {
		return resolveFromCatalog(entry, sc, autoInstall), true
	}
	if srv, ok := searchRegistry(ctx, id); ok {
		if spec, _, ok := registryToConnectSpec(srv, sc); ok {
			return spec, true
		}
	}
	return connectSpec{}, false
}

func resolveFromCatalog(entry catalogEntry, sc schema.MCPServerConfig, autoInstall bool) connectSpec {
	transport := entry.Transport
	if transport == "" {
		transport = "stdio"
	}
	args := append([]string{}, entry.Args...)
	env := map[string]string{}
	for k, v := range entry.DefaultEnv {
		env[k] = v
	}
	for key, val := range sc.Extra {
		mapping, ok := entry.EnvMapping[key]
		if !ok {
			continue
		}
		s := fmt.Sprintf("%v", val)
		if mapping == argAppend {
			args = append(args, s)
		} else {
			env[mapping] = s
		}
	}
	for k, v := range sc.Env {
		env[k] = v
	}
	if len(sc.Args) > 0 {
		args = append([]string{}, sc.Args...)
	}

	timeout := defaultTimeout
	if entry.Timeout > 0 {
		timeout = time.Duration(entry.Timeout * float64(time.Second))
	}
	if sc.Timeout > 0 {
		timeout = time.Duration(sc.Timeout * float64(time.Second))
	}

	spec := connectSpec{
		Transport: transport,
		Command:   entry.Command,
		Args:      args,
		Env:       env,
		Headers:   sc.Headers,
		Timeout:   timeout,
	}
	applyRuntime(entry, &spec, autoInstall)
	return spec
}

func applyRuntime(entry catalogEntry, spec *connectSpec, autoInstall bool) {
	if entry.Runtime != "pip" || entry.Package == "" {
		return
	}
	if _, err := exec.LookPath(entry.Command); err == nil {
		return
	}
	if uvx, err := exec.LookPath("uvx"); err == nil {
		spec.Command = uvx
		spec.Args = append([]string{entry.Package}, spec.Args...)
		return
	}
	if autoInstall {
		_ = tryAutoInstall(entry.Package)
	}
}
