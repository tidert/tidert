//go:build linux

package cgjail

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func selfCgroup() (string, error) {
	f, err := os.Open("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "0::"); ok {
			return filepath.Join(cgroupFS, rest), nil
		}
	}
	return "", errors.New("cgroup v2 not found for this process")
}

func write(dir, file, value string) error {
	return os.WriteFile(filepath.Join(dir, file), []byte(value), 0o644)
}

func (l Limits) apply(dir string) error {
	var errs []error
	if l.MemoryBytes > 0 {
		errs = append(errs, write(dir, "memory.max", strconv.FormatInt(l.MemoryBytes, 10)))
		_ = write(dir, "memory.swap.max", "0")
		_ = write(dir, "memory.oom.group", "1")
	}
	if l.CPUs > 0 {
		errs = append(errs, write(dir, "cpu.max", fmt.Sprintf("%d 100000", int64(l.CPUs*100000))))
	}
	if l.Pids > 0 {
		errs = append(errs, write(dir, "pids.max", strconv.FormatInt(l.Pids, 10)))
	}
	return errors.Join(errs...)
}

func Setup(envelope Limits) (string, error) {
	root, err := selfCgroup()
	if err != nil {
		return "", err
	}
	daemon := filepath.Join(root, "daemon")
	if err := os.MkdirAll(daemon, 0o755); err != nil {
		return "", fmt.Errorf("cgroup not delegated: %w", err)
	}
	if err := write(daemon, "cgroup.procs", strconv.Itoa(os.Getpid())); err != nil {
		return "", fmt.Errorf("move into %s: %w", daemon, err)
	}
	if err := write(root, "cgroup.subtree_control", "+memory +pids +cpu"); err != nil {
		return "", fmt.Errorf("enable controllers in %s: %w", root, err)
	}
	jails := filepath.Join(root, "jails")
	if err := os.MkdirAll(jails, 0o755); err != nil {
		return "", err
	}
	if err := write(jails, "cgroup.subtree_control", "+memory +pids +cpu"); err != nil {
		return "", fmt.Errorf("enable controllers in %s: %w", jails, err)
	}
	if err := envelope.apply(jails); err != nil {
		return "", fmt.Errorf("cap %s: %w", jails, err)
	}
	return jails, nil
}

type Jail struct {
	dir string
	fd  int
}

func New(jails string, l Limits) (*Jail, error) {
	if jails == "" {
		return nil, nil
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	dir := filepath.Join(jails, "cmd-"+hex.EncodeToString(b))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	if err := l.apply(dir); err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return &Jail{dir: dir, fd: fd}, nil
}

func (j *Jail) Attach(cmd *exec.Cmd) {
	if j == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	j.AttachAttr(cmd.SysProcAttr)
}

func (j *Jail) AttachAttr(a *syscall.SysProcAttr) {
	if j == nil || a == nil {
		return
	}
	a.UseCgroupFD = true
	a.CgroupFD = j.fd
}

func (j *Jail) Dir() string {
	if j == nil {
		return ""
	}
	return j.dir
}

func (j *Jail) OOMKilled() bool {
	if j == nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(j.dir, "memory.events"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "oom_kill" && f[1] != "0" {
			return true
		}
	}
	return false
}

func (j *Jail) Close() {
	if j == nil {
		return
	}
	_ = write(j.dir, "cgroup.kill", "1")
	_ = syscall.Close(j.fd)
	for i := 0; i < 50; i++ {
		if err := os.Remove(j.dir); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func readLimit(dir, file string) (int64, bool) {
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return 0, false
	}
	v := strings.TrimSpace(string(b))
	if v == "" || v == "max" {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.Fields(v)[0], 10, 64)
	return n, err == nil
}

func DefaultEnvelope() Limits {
	root, err := selfCgroup()
	env := Limits{}
	if err != nil {
		return env
	}
	if mem, ok := readLimit(root, "memory.max"); ok {
		env.MemoryBytes = mem * 6 / 10
	} else if total := memTotal(); total > 0 {
		env.MemoryBytes = total * 6 / 10
	}
	cpus := float64(runtime.NumCPU())
	if b, rerr := os.ReadFile(filepath.Join(root, "cpu.max")); rerr == nil {
		if f := strings.Fields(string(b)); len(f) == 2 && f[0] != "max" {
			q, _ := strconv.ParseFloat(f[0], 64)
			per, _ := strconv.ParseFloat(f[1], 64)
			if q > 0 && per > 0 {
				cpus = q / per
			}
		}
	}
	env.CPUs = cpus * 3 / 4
	if pids, ok := readLimit(root, "pids.max"); ok {
		env.Pids = pids * 6 / 10
	}
	return env
}

func memTotal() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "MemTotal:"); ok {
			kb, _ := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
			return kb << 10
		}
	}
	return 0
}
