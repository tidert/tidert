//go:build windows

package commands

import (
	"os"
	"os/exec"
)

func detach(*exec.Cmd) {}

func terminate(p *os.Process) { _ = p.Kill() }
