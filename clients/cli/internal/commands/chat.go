package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
	"github.com/fluxrt/fluxrt/clients/cli/internal/tui"
)

func NewChat() *cobra.Command {
	var sessionID string
	var workdir string
	cmd := &cobra.Command{
		Use:   "chat [app-id]",
		Short: "Chat with an app in the terminal",
		Long: "Open a chat with an installed app in the terminal. Without an app id, " +
			"the only installed app is used.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			appID := ""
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

func pickChatApp(apps []client.App, requested string) (client.App, error) {
	if requested != "" {
		for _, app := range apps {
			if app.AppID == requested {
				return app, nil
			}
		}
		return client.App{}, fmt.Errorf("app %q is not installed; install it with: fluxrt install <dir>", requested)
	}
	switch len(apps) {
	case 0:
		return client.App{}, fmt.Errorf("no app is installed; install one with: fluxrt install <dir>")
	case 1:
		return apps[0], nil
	}
	ids := make([]string, 0, len(apps))
	for _, app := range apps {
		ids = append(ids, app.AppID)
	}
	sort.Strings(ids)
	return client.App{}, fmt.Errorf("several apps are installed (%s); name one: fluxrt chat <app-id>", strings.Join(ids, ", "))
}

func runChat(ctx context.Context, appID, resumeSessionID, workdir string) error {
	c, err := dialClient(ctx)
	if err != nil {
		return err
	}
	apps, err := c.ListApps(ctx, false)
	if err != nil {
		return err
	}
	app, err := pickChatApp(apps, appID)
	if err != nil {
		return err
	}
	creds, err := loadFreshCreds(ctx)
	if err != nil {
		return err
	}
	model := tui.New(tui.Options{
		Client:          c,
		AppID:           app.AppID,
		AppName:         app.Name,
		Credentials:     creds,
		ResumeSessionID: resumeSessionID,
		Workdir:         workdir,
	})
	if _, err := tea.NewProgram(model, tea.WithContext(ctx)).Run(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
