package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/tidert/tidert/clients/cli/internal/devstack"
)

func NewDev() *cobra.Command {
	var noOpen, printLink, noLocalModels bool
	var localModels []string
	cmd := &cobra.Command{
		Use:   "dev",
		Short: "Start the runtime, the gateway and its dashboard on this machine",
		Long: "Starts tided and tide-gateway on 127.0.0.1 with keys made for this machine,\n" +
			"kept in ~/.tide/dev and never shown, then opens the dashboard already signed in.\n" +
			"Run it again while it runs to open the dashboard once more. Ctrl+C stops both.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			models, err := devstack.LocalModels(localModels)
			if err != nil {
				return err
			}
			o := devOptions{open: !noOpen, printLink: printLink, localModels: models, noLocalModels: noLocalModels}
			return runDev(cmd.Context(), cmd.OutOrStdout(), o)
		},
	}
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "do not open the browser")
	cmd.Flags().StringSliceVar(&localModels, "local-model", nil, "host:port of another model server on your machine the gateway may call, besides the usual ports of Ollama, LM Studio and llama.cpp; repeat it for several")
	cmd.Flags().BoolVar(&noLocalModels, "no-local-models", false, "let the gateway call no model server on this machine")
	cmd.Flags().BoolVar(&printLink, "print-link", false, "print the one-time sign-in link (valid 2 minutes, once)")
	return cmd
}

type devOptions struct {
	open          bool
	printLink     bool
	localModels   []string
	noLocalModels bool
}

func runDev(ctx context.Context, out io.Writer, o devOptions) error {
	root, err := devstack.DefaultRoot()
	if err != nil {
		return err
	}
	paths := devstack.PathsAt(root)
	secrets, err := devstack.Prepare(paths)
	if err != nil {
		return err
	}
	if st, ok := devstack.Running(ctx, paths, secrets); ok {
		fmt.Fprintln(out, "tide dev is already running:")
		database, _ := devstack.GatewayDatabase(paths)
		printSummary(out, paths, st, devstack.Port{Port: st.RuntimePort, Preferred: st.RuntimePort}, devstack.Port{Port: st.GatewayPort, Preferred: st.GatewayPort}, devstack.DescribeDatabase(database))
		return openDashboard(ctx, out, st.GatewayPort, secrets, o)
	}
	tided, err := devstack.FindBinary("tided")
	if err != nil {
		return fmt.Errorf("tided not found next to tide or in PATH: install TideRT first (https://tidert.dev/docs/install)")
	}
	gateway, err := devstack.FindBinary("tide-gateway")
	if err != nil {
		return fmt.Errorf("tide-gateway not found next to tide or in PATH: install TideRT first (https://tidert.dev/docs/install)")
	}
	rport, err := devstack.FreePort(devstack.RuntimePort)
	if err != nil {
		return err
	}
	gport, err := devstack.FreePort(devstack.GatewayPort)
	if err != nil {
		return err
	}
	if gport.Port == rport.Port {
		if gport, err = devstack.FreePort(0); err != nil {
			return err
		}
		gport.Preferred = devstack.GatewayPort
	}
	tidePorts := []int{rport.Port, gport.Port, devstack.RuntimePort, devstack.GatewayPort}
	var models, dropped []string
	var skipped []devstack.Skipped
	if !o.noLocalModels {
		models, skipped = devstack.DefaultLocalModels(tidePorts...)
		var extra []string
		extra, dropped = devstack.WithoutOwnPorts(o.localModels, tidePorts...)
		models = append(models, extra...)
	}
	if err := os.WriteFile(paths.RuntimeConfig(), devstack.RuntimeConfigYAML(paths, rport.Port, gport.Port), 0o600); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	rt, err := startChild(tided, []string{"-config", paths.RuntimeConfig(), "run"}, paths.Runtime, devstack.RuntimeEnv(os.Environ(), paths), filepath.Join(paths.Logs, "runtime.log"))
	if err != nil {
		return fmt.Errorf("start tided: %w", err)
	}
	defer rt.stop()
	startGateway := func() (*child, string, error) {
		database, err := devstack.GatewayDatabase(paths)
		if err != nil {
			return nil, "", err
		}
		gw, err := startChild(gateway, nil, paths.Gateway, devstack.GatewayEnv(os.Environ(), paths, secrets, rport.Port, gport.Port, models, database), filepath.Join(paths.Logs, "gateway.log"))
		if err != nil {
			return nil, "", fmt.Errorf("start tide-gateway: %w", err)
		}
		return gw, devstack.DescribeDatabase(database), nil
	}
	gw, database, err := startGateway()
	if err != nil {
		return err
	}
	defer func() { gw.stop() }()

	readyCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := waitChild(readyCtx, rt, "the runtime", func(c context.Context) error { return devstack.RuntimeIsOurs(c, rport.Port, paths) }); err != nil {
		return err
	}
	if err := waitChild(readyCtx, gw, "the gateway", func(c context.Context) error { return devstack.GatewayIsOurs(c, gport.Port, secrets) }); err != nil {
		return err
	}
	st := devstack.State{RuntimePort: rport.Port, GatewayPort: gport.Port, RuntimePID: rt.cmd.Process.Pid, GatewayPID: gw.cmd.Process.Pid, SupervisorPID: os.Getpid()}
	if err := devstack.WriteState(paths, st); err != nil {
		return err
	}
	defer devstack.RemoveState(paths)

	printSummary(out, paths, st, rport, gport, database)
	printLocalModels(out, o, skipped, dropped)
	if err := openDashboard(ctx, out, gport.Port, secrets, o); err != nil {
		fmt.Fprintf(out, "  ! %v\n", err)
	}
	fmt.Fprintf(out, "\nLogs in %s · Ctrl+C stops everything\n", paths.Logs)

	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(out, "\nstopping…")
			return nil
		case <-rt.done:
			return fmt.Errorf("the runtime stopped: see %s", filepath.Join(paths.Logs, "runtime.log"))
		case <-gw.done:
			if gw.cmd.ProcessState == nil || gw.cmd.ProcessState.ExitCode() != gatewayRestartExitCode {
				return fmt.Errorf("the gateway stopped: see %s", filepath.Join(paths.Logs, "gateway.log"))
			}
			if gw, database, err = startGateway(); err != nil {
				return err
			}
			restartCtx, cancelRestart := context.WithTimeout(ctx, 90*time.Second)
			err := waitChild(restartCtx, gw, "the gateway", func(c context.Context) error { return devstack.GatewayIsOurs(c, gport.Port, secrets) })
			cancelRestart()
			if err != nil {
				return err
			}
			st.GatewayPID = gw.cmd.Process.Pid
			if err := devstack.WriteState(paths, st); err != nil {
				return err
			}
			fmt.Fprintf(out, "  ✓ gateway restarted on %s\n", database)
		}
	}
}

const gatewayRestartExitCode = 3

func printSummary(out io.Writer, paths devstack.Paths, st devstack.State, rport, gport devstack.Port, database string) {
	moved := func(p devstack.Port) string {
		if p.Moved() {
			return fmt.Sprintf("   (%d is taken by another program)", p.Preferred)
		}
		return ""
	}
	fmt.Fprintf(out, "  ✓ runtime    %s%s\n", devstack.URL(st.RuntimePort), moved(rport))
	fmt.Fprintf(out, "  ✓ gateway    %s%s\n", devstack.URL(st.GatewayPort), moved(gport))
	fmt.Fprintf(out, "  ✓ dashboard  %s/dashboard/\n", devstack.URL(st.GatewayPort))
	fmt.Fprintf(out, "  data in %s · gateway database: %s\n", paths.Root, database)
}

func printLocalModels(out io.Writer, o devOptions, skipped []devstack.Skipped, dropped []string) {
	if o.noLocalModels {
		fmt.Fprintln(out, "  ✓ the gateway calls no model server on this machine")
		return
	}
	var names []string
	for _, srv := range devstack.LocalServers {
		taken := false
		for _, s := range skipped {
			taken = taken || s.Server == srv
		}
		if !taken {
			names = append(names, fmt.Sprintf("%s :%d", srv.Name, srv.Port))
		}
	}
	for _, m := range o.localModels {
		if !slices.Contains(dropped, m) {
			names = append(names, m)
		}
	}
	fmt.Fprintf(out, "  ✓ local models the gateway may call: %s\n", strings.Join(names, ", "))
	for _, s := range skipped {
		fmt.Fprintf(out, "  ! %s's usual port %d is also a TideRT port, so it stays closed: start %[1]s on another port and add --local-model 127.0.0.1:PORT\n", s.Server.Name, s.Taken)
	}
	for _, d := range dropped {
		fmt.Fprintf(out, "  ! --local-model %s is a TideRT port (8000, 8002 or this run's own): not opened\n", d)
	}
}

func openDashboard(ctx context.Context, out io.Writer, gatewayPort int, s devstack.Secrets, o devOptions) error {
	if !o.open && !o.printLink {
		return nil
	}
	link, err := devstack.SignInLink(ctx, gatewayPort, s)
	if err != nil {
		return err
	}
	if o.printLink {
		fmt.Fprintf(out, "  sign-in link (once, 2 minutes): %s\n", link)
	}
	if o.open {
		if err := devstack.OpenBrowser(link); err != nil {
			return fmt.Errorf("could not open a browser (%v): run tide dev --print-link", err)
		}
		fmt.Fprintln(out, "  ✓ dashboard opened in your browser, signed in")
	}
	return nil
}

type child struct {
	cmd  *exec.Cmd
	log  *os.File
	done chan struct{}
}

func startChild(bin string, args []string, dir string, env []string, logPath string) (*child, error) {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	c := exec.Command(bin, args...)
	c.Dir, c.Env, c.Stdout, c.Stderr = dir, env, f, f
	detach(c)
	if err := c.Start(); err != nil {
		_ = f.Close()
		return nil, err
	}
	ch := &child{cmd: c, log: f, done: make(chan struct{})}
	go func() { _ = c.Wait(); close(ch.done) }()
	return ch, nil
}

func (c *child) stop() {
	select {
	case <-c.done:
	default:
		terminate(c.cmd.Process)
		select {
		case <-c.done:
		case <-time.After(30 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
		}
	}
	_ = c.log.Close()
}

func waitChild(ctx context.Context, c *child, name string, check func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := devstack.WaitReady(ctx, check)
	if err == nil {
		return nil
	}
	select {
	case <-c.done:
		return fmt.Errorf("%s stopped while starting: see %s", name, c.log.Name())
	default:
	}
	if errors.Is(err, devstack.ErrNotOurs) {
		return fmt.Errorf("%s: %w; tide dev stops rather than talk to it", name, err)
	}
	return fmt.Errorf("%s did not answer: %w; see %s", name, err, c.log.Name())
}
