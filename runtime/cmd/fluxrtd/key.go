package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

type agentList []string

func (a *agentList) String() string { return strings.Join(*a, ",") }

func (a *agentList) Set(v string) error {
	for _, id := range strings.Split(v, ",") {
		if id = strings.TrimSpace(id); id != "" {
			*a = append(*a, id)
		}
	}
	return nil
}

// runKey is `fluxrtd -config runtime.yaml key create --agent <app_id>`: an
// API key for the named agents, made where the runtime runs, so a developer
// starts with a key and one header. The key is printed once; only its hash is
// stored. It returns the process exit code.
func runKey(cfgPath string, args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] != "create" {
		fmt.Fprintln(errOut, "usage: fluxrtd -config <file> key create --agent <app_id> [--agent <app_id>] [--name <name>]")
		return 2
	}
	fs := flag.NewFlagSet("key create", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var agents agentList
	fs.Var(&agents, "agent", "an agent (app id) the key may talk to; repeat it, or separate with commas")
	name := fs.String("name", "", "a name for the key's project (default: its agents)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if len(agents) == 0 {
		fmt.Fprintln(errOut, "key create: name at least one agent with --agent (its app_id)")
		return 2
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(errOut, "key create: %v\n", err)
		return 1
	}
	if !cfg.PublicAPI.Enabled {
		fmt.Fprintln(errOut, "key create: the public API is off in this config: set public_api.enabled to true, then try again")
		return 1
	}
	gdb, err := db.Open(db.Options{Driver: cfg.Database.Driver, DSN: cfg.Database.DSN, LogLevel: "silent"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		fmt.Fprintf(errOut, "key create: open the database: %v\n", err)
		return 1
	}
	if err := db.AutoMigrate(gdb); err != nil {
		fmt.Fprintf(errOut, "key create: prepare the database: %v\n", err)
		return 1
	}
	raw, err := publicapi.New(gdb).CreateOperatorKey(context.Background(), agents, *name)
	if err != nil {
		fmt.Fprintf(errOut, "key create: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "%s\n\nThe key for %s. It is shown once: keep it on your server, never in a web page.\n  curl %s/v1/agents -H \"Authorization: Bearer %s\"\n",
		raw, strings.Join(agents, ", "), baseURL(cfg), raw)
	return 0
}

func baseURL(cfg *config.Config) string {
	if u := strings.TrimRight(cfg.Server.PublicBaseURL, "/"); u != "" {
		return u
	}
	return fmt.Sprintf("http://%s:%d", cfg.Server.Host, cfg.Server.Port)
}

func runKeyCommand(cfgPath string, args []string) {
	os.Exit(runKey(cfgPath, args, os.Stdout, os.Stderr))
}
