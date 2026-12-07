package bash

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var errNetworkFilterUnset = errors.New("code with network access is disabled: the server's internal services are not shielded from the sandbox (" + SandboxProbeAddrEnv + " unset)")

// SandboxedCommand prepares path/args to run in the isolated sandbox when the
// server enables it (FLUXRT_SANDBOX=bwrap): dir is the only writable place,
// ro are extra read-only paths, the network is on when asked, and resource
// limits apply. Without the sandbox (development) it runs as is, with env only.
// release frees the limits once the command has ended.
func SandboxedCommand(ctx context.Context, dir string, ro []string, network bool, path string, args, env []string) (*exec.Cmd, func(), error) {
	if !sandboxRequired() {
		c := exec.CommandContext(ctx, path, args...)
		c.Dir = dir
		c.Env = env
		return c, func() {}, nil
	}
	if err := sandboxReady(); err != nil {
		return nil, nil, err
	}
	j := &jail{dir: dir, ro: ro, network: network}
	if network {
		if strings.TrimSpace(os.Getenv(SandboxProbeAddrEnv)) == "" {
			return nil, nil, errNetworkFilterUnset
		}
		if err := shielded(dir); err != nil {
			return nil, nil, err
		}
	}
	p, a := j.command(path, args, env)
	c := exec.CommandContext(ctx, p, a...)
	cg, err := j.limits()
	if err != nil {
		return nil, nil, errors.Join(errLimitsUnavailable, err)
	}
	cg.Attach(c)
	return c, cg.Close, nil
}

// SandboxEnabled reports whether code runs in the isolated sandbox here.
func SandboxEnabled() bool { return sandboxRequired() }

var (
	shieldMu  sync.Mutex
	shieldAt  time.Time
	shieldErr error
)

// shielded checks, at most every few minutes, that networked sandboxes cannot
// reach the server's internal services.
func shielded(dir string) error {
	shieldMu.Lock()
	defer shieldMu.Unlock()
	if !shieldAt.IsZero() && time.Since(shieldAt) < sandboxRecheck {
		return shieldErr
	}
	shieldErr = internalReachable(dir)
	shieldAt = time.Now()
	return shieldErr
}
