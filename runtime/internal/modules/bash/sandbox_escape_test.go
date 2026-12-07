package bash

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func resetSandboxProbe() {
	probeMu.Lock()
	probeAt, probeResult = time.Time{}, nil
	probeMu.Unlock()
}

func sandboxedModule(t *testing.T) (*Module, string) {
	t.Helper()
	t.Setenv(SandboxEnv, "bwrap")
	t.Setenv("FLUXRT_TEST_DAEMON_SECRET", "s3cr3t-must-never-leak")
	resetSandboxProbe()
	if err := sandboxReady(); err != nil {
		t.Skipf("bubblewrap cannot start here: %v", err)
	}
	m := testModule(t)
	return m, m.cfg.Workdir
}

func TestSandbox_TheWorkspaceIsReadableAndWritableAndSeenFromOutside(t *testing.T) {
	m, ws := sandboxedModule(t)
	out := invoke(t, m, "s1", "echo from-inside > note.txt && cat note.txt && pwd")
	if out.ExitCode != 0 || !strings.Contains(out.Stdout, "from-inside") {
		t.Fatalf("the agent works normally in its own workspace: %+v", out)
	}
	b, err := os.ReadFile(filepath.Join(ws, "note.txt"))
	if err != nil || strings.TrimSpace(string(b)) != "from-inside" {
		t.Fatalf("a file written in the sandbox is the real workspace file, seen at once from outside: %q %v", b, err)
	}
}

func TestSandbox_AnotherWorkspaceDoesNotExist(t *testing.T) {
	m, ws := sandboxedModule(t)
	other := t.TempDir()
	secret := filepath.Join(other, "client-b.txt")
	if err := os.WriteFile(secret, []byte("client B private data"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := invoke(t, m, "s2", fmt.Sprintf("cat %q; ls %q; cat ../*/client-b.txt; find / -name client-b.txt 2>/dev/null | head -3", secret, other))
	if strings.Contains(out.Stdout, "client B private data") || strings.Contains(out.Stdout, "client-b.txt") {
		t.Fatalf("another client's file must be invisible: %+v", out)
	}
	if err := os.Symlink(secret, filepath.Join(ws, "shortcut")); err != nil {
		t.Fatal(err)
	}
	out = invoke(t, m, "s2", "cat shortcut")
	if strings.Contains(out.Stdout, "client B private data") {
		t.Fatalf("a link pointing out of the workspace leads nowhere: %+v", out)
	}
}

func TestSandbox_TheDaemonAndItsSecretsAreInvisible(t *testing.T) {
	m, _ := sandboxedModule(t)
	out := invoke(t, m, "s3", `env; for f in /proc/[0-9]*/environ; do cat "$f" 2>/dev/null | tr '\0' '\n'; done; ls /proc | grep -c '^[0-9]'`)
	if strings.Contains(out.Stdout, "s3cr3t-must-never-leak") {
		t.Fatalf("the daemon's environment must be unreachable: %+v", out)
	}
	lines := strings.Split(strings.TrimSpace(out.Stdout), "\n")
	var procs int
	fmt.Sscanf(lines[len(lines)-1], "%d", &procs)
	if procs == 0 || procs > 10 {
		t.Fatalf("only the command's own processes are visible, got %d", procs)
	}
	home, _ := os.UserHomeDir()
	out = invoke(t, m, "s3", fmt.Sprintf("ls %q 2>&1; cat /etc/shadow 2>&1; ls /opt /root /var 2>&1", home))
	if out.ExitCode == 0 && strings.Contains(out.Stdout, ".bashrc") {
		t.Fatalf("the server's home directory must be invisible: %+v", out)
	}
	if strings.Contains(out.Stdout, "root:") {
		t.Fatalf("/etc/shadow must be unreadable: %+v", out)
	}
}

func TestSandbox_NoNetworkUnlessTheAppIsAllowed(t *testing.T) {
	m, _ := sandboxedModule(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_, _ = c.Write([]byte("internal-service-reached\n"))
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	probe := fmt.Sprintf("timeout 3 bash -c 'cat < /dev/tcp/127.0.0.1/%d' 2>&1; echo done", port)
	t.Setenv(SandboxNetAppsEnv, "another-app")
	out := invoke(t, m, "s4", probe)
	if strings.Contains(out.Stdout, "internal-service-reached") {
		t.Fatalf("an internal service of the server must be unreachable: %+v", out)
	}
	t.Setenv(SandboxNetAppsEnv, "app")
	out = invoke(t, m, "s4-net", probe)
	if !strings.Contains(out.Stdout, "internal-service-reached") {
		t.Logf("with network allowed the command reached: %q", out.Stdout)
	}
}

func TestSandbox_WritesOutsideTheWorkspaceVanish(t *testing.T) {
	m, _ := sandboxedModule(t)
	marker := fmt.Sprintf("/tmp/escape-%d", time.Now().UnixNano())
	invoke(t, m, "s5", "echo x > "+marker+"; echo y > /usr/escape 2>&1; true")
	if _, err := os.Stat(marker); err == nil {
		os.Remove(marker)
		t.Fatal("a file written to /tmp inside the sandbox must not land on the server")
	}
	if _, err := os.Stat("/usr/escape"); err == nil {
		t.Fatal("system folders are read-only")
	}
}

func TestSandbox_NoSandboxNoCommand(t *testing.T) {
	m := testModule(t)
	t.Setenv(SandboxEnv, "bwrap")
	t.Setenv("PATH", t.TempDir())
	resetSandboxProbe()
	defer resetSandboxProbe()
	ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "app", SessionID: "s6"})
	raw, _ := json.Marshal(runParams{Command: "echo should-not-run"})
	res, err := m.run(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if rr, ok := res.Data.(runResult); ok && strings.Contains(rr.Stdout, "should-not-run") {
		t.Fatal("when the sandbox cannot start, the command is refused instead of running unprotected")
	}
	if !strings.Contains(res.Error, "sandbox") {
		t.Fatalf("the refusal says why: %q", res.Error)
	}
}

func TestSandbox_EveryLaunchPathIsInside(t *testing.T) {
	m, _ := sandboxedModule(t)
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "b.txt"), []byte("client B private data"), 0o600); err != nil {
		t.Fatal(err)
	}
	attack := fmt.Sprintf("cat %q 2>&1; ls /proc | grep -c '^[0-9]'", filepath.Join(other, "b.txt"))
	ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "app", SessionID: "s7"})
	for _, p := range []runParams{
		{Command: "cat - ; " + attack, Input: "from-stdin\n"},
		{Command: attack, PTY: true},
	} {
		raw, _ := json.Marshal(p)
		res, err := m.run(ctx, raw)
		if err != nil {
			t.Fatal(err)
		}
		rr, _ := res.Data.(runResult)
		if strings.Contains(rr.Stdout, "client B private data") {
			t.Fatalf("launch path %+v escaped the sandbox: %+v", p, rr)
		}
		if p.Input != "" && !strings.Contains(rr.Stdout, "from-stdin") {
			t.Fatalf("a command fed on stdin still works inside: %+v", rr)
		}
	}
}

func TestSandbox_NoResourceLimitsNoCommand(t *testing.T) {
	m := testModule(t)
	t.Setenv(SandboxEnv, "bwrap")
	t.Setenv("FLUXRT_CGROUP_REQUIRED", "1")
	t.Setenv("FLUXRT_CGROUP_JAILS", "")
	resetSandboxProbe()
	defer resetSandboxProbe()
	ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "app", SessionID: "s8"})
	raw, _ := json.Marshal(runParams{Command: "echo should-not-run"})
	res, err := m.run(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if rr, ok := res.Data.(runResult); ok && strings.Contains(rr.Stdout, "should-not-run") {
		t.Fatal("without resource limits the command is refused")
	}
	if !strings.Contains(res.Error, "resource limits") {
		t.Fatalf("the refusal says why: %q", res.Error)
	}
	if SandboxHealth() == nil {
		t.Fatal("the readiness check reports the missing protection")
	}
}

func TestSandbox_TheServersAccountsAreNotListed(t *testing.T) {
	m, _ := sandboxedModule(t)
	out := invoke(t, m, "s9", "cat /etc/passwd; echo; id -un; git config --global user.name probe && git config --global user.name")
	if strings.Count(strings.TrimSpace(strings.Split(out.Stdout, "\n\n")[0]), "\n") > 2 {
		t.Fatalf("only the agent's own account is listed: %q", out.Stdout)
	}
	if !strings.Contains(out.Stdout, "agent") || !strings.Contains(out.Stdout, "probe") {
		t.Fatalf("tools that need a user name still work: %+v", out)
	}
}

func TestSandbox_NetworkAgentsReachingInternalServicesRefuseCommands(t *testing.T) {
	_, _ = sandboxedModule(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			c.Close()
		}
	}()
	t.Setenv(SandboxNetAppsEnv, "app")
	t.Setenv(SandboxProbeAddrEnv, ln.Addr().String())
	resetSandboxProbe()
	defer resetSandboxProbe()
	if err := SandboxHealth(); err == nil || !strings.Contains(err.Error(), "internal services") {
		t.Fatalf("without the network filter, a network-enabled sandbox reaching 127.0.0.1 makes the protection fail: %v", err)
	}
	t.Setenv(SandboxNetAppsEnv, "")
	resetSandboxProbe()
	if err := SandboxHealth(); err == nil || !strings.Contains(err.Error(), "internal services") {
		t.Fatalf("every agent has the network by default, so the filter must still be checked: %v", err)
	}
}

func TestSandbox_EveryAgentHasTheNetworkUnlessTheOperatorNamesTheOnlyOnes(t *testing.T) {
	t.Setenv(SandboxNetAppsEnv, "")
	if !networkFor("studio-builder") || !networkFor("any-app") {
		t.Fatal("an agent without a list has no network")
	}
	t.Setenv(SandboxNetAppsEnv, "fluxrt-craft, fluxrt-code")
	if !networkFor("fluxrt-craft") || networkFor("studio-builder") {
		t.Fatal("an operator's list is not respected")
	}
	t.Setenv(SandboxNetAppsEnv, "*")
	if !networkFor("studio-builder") {
		t.Fatal("* does not open the network to every agent")
	}
}

func TestSandbox_DangerousKernelCallsAreRefused(t *testing.T) {
	m, _ := sandboxedModule(t)
	out := invoke(t, m, "s10", "unshare -r id 2>&1; unshare -m true 2>&1; echo end")
	if strings.Contains(out.Stdout, "uid=0") {
		t.Fatalf("a namespace inside the sandbox must be refused: %+v", out)
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 needed to call the kernel directly")
	}
	script := fmt.Sprintf(`python3 -c 'import ctypes;l=ctypes.CDLL(None,use_errno=True)
for nr in (%d,%d,%d,%d,%d):
    r=l.syscall(nr,0,0,0,0,0);print(nr,r,ctypes.get_errno())'`, seccompDenied[0], seccompDenied[3], seccompDenied[6], seccompDenied[8], seccompDenied[14])
	out = invoke(t, m, "s10", script)
	lines := strings.Split(strings.TrimSpace(out.Stdout), "\n")
	if len(lines) != 5 {
		t.Fatalf("python ran each call: %+v", out)
	}
	for _, l := range lines {
		if !strings.HasSuffix(l, " -1 1") {
			t.Fatalf("io_uring, keyctl, bpf, userfaultfd and ptrace answer 'operation not permitted': %q", out.Stdout)
		}
	}
}

func TestSandbox_TheServersNamesDoNotLeak(t *testing.T) {
	m, _ := sandboxedModule(t)
	out := invoke(t, m, "s11", `id -u; echo "$USER $LOGNAME"; echo "$PATH"; tr '\0' '\n' < /proc/1/environ; echo x > /etc/planted 2>/dev/null; test -e /etc/planted && echo PLANTED-IN-ETC`)
	lines := strings.Split(out.Stdout, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "1000" || strings.TrimSpace(lines[1]) != "agent agent" {
		t.Fatalf("the agent is always user 1000 named agent: %q", out.Stdout)
	}
	home, _ := os.UserHomeDir()
	if strings.Contains(lines[2], home) || strings.Contains(out.Stdout, "USER="+os.Getenv("USER")) || strings.Contains(out.Stdout, "HOME="+home) {
		t.Fatalf("neither the PATH nor the sandbox's own launcher carry the server's account: %q", out.Stdout)
	}
	if strings.Contains(out.Stdout, "PLANTED-IN-ETC") {
		t.Fatalf("the sandbox's own root is read-only: %q", out.Stdout)
	}
}

func TestSandbox_EverydayToolsStillWork(t *testing.T) {
	m, _ := sandboxedModule(t)
	for tool, cmd := range map[string]string{
		"python3": `python3 -c 'import threading,subprocess,json;t=threading.Thread(target=print,args=("py-ok",));t.start();t.join();print(subprocess.run(["echo","sub-ok"],capture_output=True,text=True).stdout.strip())'`,
		"node":    `node -e 'const {execSync}=require("child_process");require("fs").writeFileSync("n.txt","x");console.log("node-ok",execSync("echo sub-ok").toString().trim())'`,
		"soffice": `printf hello > a.txt && timeout 120 soffice --headless --norestore --convert-to pdf a.txt >/dev/null 2>&1; test -s a.pdf && echo soffice-ok sub-ok`,
		"git":     `git init -q r && cd r && echo a>a && git add a && git -c user.email=a@b -c user.name=a commit -qm m && git log --oneline | wc -l | sed 's/^/git-ok /'`,
	} {
		if _, err := os.Stat("/usr/bin/" + tool); err != nil {
			continue
		}
		out := invoke(t, m, "s12-"+tool, cmd)
		if out.ExitCode != 0 || !strings.Contains(out.Stdout, "-ok") || (tool != "git" && !strings.Contains(out.Stdout, "sub-ok")) {
			t.Fatalf("%s works inside the sandbox: %+v", tool, out)
		}
	}
}

func TestSandbox_AnAgentCannotStopTheServer(t *testing.T) {
	m, ws := sandboxedModule(t)
	victim := exec.Command("sleep", "300")
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	defer victim.Process.Kill()
	exited := make(chan struct{})
	go func() { victim.Wait(); close(exited) }()
	invoke(t, m, "s13", fmt.Sprintf(`kill -9 %d %d; kill -9 -1; pkill -9 sleep; echo 1 > /sys/fs/cgroup/cgroup.kill; mkfifo trap; true`, os.Getpid(), victim.Process.Pid))
	select {
	case <-exited:
		t.Fatal("a process of the server was killed from inside the sandbox")
	case <-time.After(500 * time.Millisecond):
	}
	if fi, err := os.Lstat(filepath.Join(ws, "trap")); err == nil && fi.Mode()&os.ModeNamedPipe != 0 {
		t.Fatal("an agent cannot leave a pipe that would block the daemon reading its workspace")
	}
	if out := invoke(t, m, "s13", "echo still-serving"); !strings.Contains(out.Stdout, "still-serving") {
		t.Fatalf("the daemon keeps serving: %+v", out)
	}
}
