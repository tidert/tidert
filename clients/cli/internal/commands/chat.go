package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/tidert/tidert/clients/cli/internal/client"
)

func NewChat() *cobra.Command {
	var sessionID string
	var workdir string
	cmd := &cobra.Command{
		Use:   "chat [app-id]",
		Short: "Open the TUI to chat with an app",
		Long: "Open the tide TUI for the given app. Defaults to tide-code " +
			"when no app id is given. Uses the tide-tui binary.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			appID := "tide-code"
			if len(args) > 0 {
				appID = args[0]
			}
			return runChat(cmd.Context(), appID, sessionID, resolveWorkdir(workdir))
		},
	}
	cmd.Flags().StringVarP(&sessionID, "session", "s", "", "resume an existing session by ID")
	cmd.Flags().StringVarP(&workdir, "workdir", "w", "",
		"agent working directory for a new session (default: the current directory)")
	return cmd
}

func resolveWorkdir(flag string) string {
	if flag == "" {
		if cwd, err := os.Getwd(); err == nil {
			return cwd
		}
		return ""
	}
	if abs, err := filepath.Abs(flag); err == nil {
		return abs
	}
	return flag
}

func tuiBinary() (path string, isDir bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	root := filepath.Dir(exe)

	bin := filepath.Join(root, "tide-tui")
	if fi, err := os.Stat(bin); err == nil && !fi.IsDir() {
		return bin, false
	}

	if abs, err := filepath.Abs(filepath.Join(root, "..", "..", "..", "tide-tui")); err == nil {
		if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
			return abs, true
		}
	}

	dev := filepath.Join(root, "..", "..", "..", "clients", "opencode-fork")
	if fi, err := os.Stat(dev); err == nil && fi.IsDir() {
		return dev, true
	}

	return "", false
}

func runChat(ctx context.Context, appID, resumeSessionID, workdir string) error {
	creds, err := loadFreshCreds(ctx)
	if err != nil {
		return err
	}
	if creds == nil || creds.AccessToken == "" {
		return fmt.Errorf("not signed in — run `tide login` first")
	}
	url, err := client.DiscoverAndPing(ctx, 0)
	if err != nil {
		if client.IsUnreachable(err) {
			return fmt.Errorf("%w\n\nIs the daemon running? Try: tided -config config.yaml run", err)
		}
		return err
	}
	tui, isDir := tuiBinary()
	if tui == "" {
		return fmt.Errorf("tide-tui not found — place the 'tide-tui' binary next to tide")
	}
	env := os.Environ()
	env = append(env, "TIDE_APP="+appID)
	env = append(env, "TIDE_URL="+url)
	if os.Getenv("TIDE_GATEWAY_URL") == "" {
		env = append(env, "TIDE_GATEWAY_URL=http://127.0.0.1:8002/v1")
	}
	if workdir != "" {
		env = append(env, "TIDE_CWD="+workdir)
	}
	if resumeSessionID != "" {
		env = append(env, "TIDE_SESSION="+resumeSessionID)
	}
	fmt.Fprintf(os.Stderr, "▶ app: %s   daemon: %s\n", appID, url)
	var cmd *exec.Cmd
	if isDir {
		if _, err := exec.LookPath("bun"); err != nil {
			return fmt.Errorf("bun not found — install with: curl -fsSL https://bun.sh/install | bash")
		}
		cmd = exec.CommandContext(ctx, "bun", "run", "dev")
		cmd.Dir = tui
	} else {
		cmd = exec.CommandContext(ctx, tui)
	}
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("tide-tui: %w", err)
	}
	return nil
}
