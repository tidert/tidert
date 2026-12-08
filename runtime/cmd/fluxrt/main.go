package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/codegen"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/hostenv"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/version"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"

	// Same blank-imports as fluxrtd so lint/compile see the real module catalog.
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/appdb"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/catalog"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/database"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/http"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/imagetool"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/lsp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/preview"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/rag"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/web"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/workspace"
)

func newCompiler() *compiler.Compiler {
	return compiler.New().WithSources(catalog.RegistrySource{Registry: module.Default})
}

func main() {
	hostenv.Allow(true, nil)
	root := &cobra.Command{
		Use:     "fluxrt",
		Short:   "FluxRT CLI - manage agent apps and the local daemon.",
		Version: version.String(),
	}

	root.AddCommand(lintCmd())
	root.AddCommand(compileCmd())
	root.AddCommand(inspectCmd())
	root.AddCommand(versionCmd())
	root.AddCommand(chatCmd())

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func lintCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "lint <path>",
		Short: "Validate an app YAML manifest (powered by the javac-grade compiler)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := newCompiler()
			res, err := c.CompileFile(args[0])
			if err != nil {
				return err
			}
			diagnostic.FormatBag(os.Stderr, res.Diagnostics, diagnostic.DefaultFormatOptions())
			if !res.OK() {
				os.Exit(1)
			}
			fmt.Printf("OK: app %q (version %s) - %d agent(s)\n",
				res.Definition.App.AppID,
				res.Definition.App.Version,
				len(res.Definition.Agents),
			)
			return nil
		},
	}
}

func compileCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "compile <bundle>",
		Short: "Compile an app bundle to a .frc artifact",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := newCompiler()
			res, err := c.Compile(args[0])
			if err != nil {
				return err
			}
			diagnostic.FormatBag(os.Stderr, res.Diagnostics, diagnostic.DefaultFormatOptions())
			if !res.OK() {
				os.Exit(1)
			}
			art, err := c.Build(res)
			if err != nil {
				return err
			}
			if output == "" {
				output = res.Definition.App.AppID + ".frc"
			}
			if err := codegen.WriteFile(output, art); err != nil {
				return err
			}
			fmt.Printf("compiled %s -> %s\n  app:    %s (v%s)\n  agents: %d\n  hash:   %s\n",
				args[0], output,
				res.Definition.App.AppID, res.Definition.App.Version,
				len(res.Definition.Agents),
				art.Header.VersionHash,
			)
			return nil
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "output .frc path (default: <app_id>.frc)")
	return cmd
}

func inspectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <file.frc>",
		Short: "Inspect a compiled .frc artifact",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			art, err := codegen.ReadFile(args[0])
			if err != nil {
				return err
			}
			fmt.Printf("%s\n", args[0])
			fmt.Printf("  magic:           %s\n", string(art.Header.Magic[:]))
			fmt.Printf("  format:          v%d\n", art.Header.Format)
			fmt.Printf("  compiler:        %s\n", art.Header.CompilerVersion)
			fmt.Printf("  compiled at:     %s\n", time.Unix(art.Header.CompiledAt, 0).UTC().Format(time.RFC3339))
			fmt.Printf("  version hash:    %s\n", art.Header.VersionHash)
			fmt.Printf("  app:             %s (v%s)\n", art.Definition.App.AppID, art.Definition.App.Version)
			fmt.Printf("  agents:          %d\n", len(art.Definition.Agents))
			for _, a := range art.Definition.Agents {
				fmt.Printf("    - %s (%s/%s)\n", a.ID, a.Brain.Provider, a.Brain.Model)
			}
			return nil
		},
	}
}

func chatCmd() *cobra.Command {
	var daemonURL string
	var gatewayURL string
	var app string

	cmd := &cobra.Command{
		Use:   "chat",
		Short: "Launch the FluxRT chat TUI (dev mode - bun run dev)",
		RunE: func(cmd *cobra.Command, args []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			repoRoot := filepath.Join(filepath.Dir(exe), "..", "..")
			pkg := filepath.Join(repoRoot, "clients", "opencode-fork", "packages", "opencode")
			if _, err := os.Stat(pkg); err != nil {
				pkg = filepath.Join(repoRoot, "..", "fluxrt-tui", "packages", "opencode")
			}

			cwd, _ := os.Getwd()
			env := append(os.Environ(),
				"FLUXRT_CWD="+cwd,
				"FLUXRT_URL="+daemonURL,
				"FLUXRT_APP="+app,
				"FLUXRT_GATEWAY_URL="+gatewayURL,
			)

			var bunCmd string
			if runtime.GOOS == "windows" {
				bunCmd = "bun.exe"
			} else {
				bunCmd = "bun"
			}

			c := exec.Command(bunCmd, "run", "dev")
			c.Dir = pkg
			c.Env = env
			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			return c.Run()
		},
	}

	cmd.Flags().StringVarP(&daemonURL, "url", "u", "http://localhost:8000", "Daemon URL")
	cmd.Flags().StringVarP(&gatewayURL, "gateway", "g", "http://127.0.0.1:8002", "Gateway URL")
	cmd.Flags().StringVarP(&app, "app", "a", "chat", "App ID to open")
	return cmd
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the CLI version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("fluxrt " + version.String())
		},
	}
}
