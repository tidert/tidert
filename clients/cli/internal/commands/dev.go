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
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/tidert/tidert/clients/cli/internal/devstack"
)

func NewDev() *cobra.Command {
	var noOpen, printLink bool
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
			return runDev(cmd.Context(), cmd.OutOrStdout(), devOptions{open: !noOpen, printLink: printLink, localModels: models})
		},
	}
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "do not open the browser")
	cmd.Flags().StringSliceVar(&localModels, "local-model", []string{devstack.DefaultLocalModel}, "host:port of a model server on your machine the gateway may call, such as Ollama; repeat it for several, empty for none")
	cmd.Flags().BoolVar(&printLink, "print-link", false, "print the one-time sign-in link (valid 2 minutes, once)")
	return cmd
}

type devOptions struct {
	open        bool
	printLink   bool
	localModels []string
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
		printSummary(out, paths, st, devstack.Port{Port: st.RuntimePort, Preferred: st.RuntimePort}, devstack.Port{Port: st.GatewayPort, Preferred: st.GatewayPort})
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
	gw, err := startChild(gateway, nil, paths.Gateway, devstack.GatewayEnv(os.Environ(), paths, secrets, rport.Port, gport.Port, o.localModels), filepath.Join(paths.Logs, "gateway.log"))
	if err != nil {
		return fmt.Errorf("start tide-gateway: %w", err)
	}
	defer gw.stop()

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

	printSummary(out, paths, st, rport, gport)
	if err := openDashboard(ctx, out, gport.Port, secrets, o); err != nil {
		fmt.Fprintf(out, "  ! %v\n", err)
	}
	fmt.Fprintf(out, "\nLogs in %s · Ctrl+C stops everything\n", paths.Logs)

	select {
	case <-ctx.Done():
		fmt.Fprintln(out, "\nstopping…")
		return nil
	case <-rt.done:
		return fmt.Errorf("the runtime stopped: see %s", filepath.Join(paths.Logs, "runtime.log"))
	case <-gw.done:
		return fmt.Errorf("the gateway stopped: see %s", filepath.Join(paths.Logs, "gateway.log"))
	}
}

func printSummary(out io.Writer, paths devstack.Paths, st devstack.State, rport, gport devstack.Port) {
	moved := func(p devstack.Port) string {
		if p.Moved() {
			return fmt.Sprintf("   (%d is taken by another program)", p.Preferred)
		}
		return ""
	}
	fmt.Fprintf(out, "  ✓ runtime    %s%s\n", devstack.URL(st.RuntimePort), moved(rport))
	fmt.Fprintf(out, "  ✓ gateway    %s%s\n", devstack.URL(st.GatewayPort), moved(gport))
	fmt.Fprintf(out, "  ✓ dashboard  %s/dashboard/\n", devstack.URL(st.GatewayPort))
	fmt.Fprintf(out, "  data in %s\n", paths.Root)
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
