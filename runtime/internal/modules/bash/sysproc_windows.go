//go:build windows

package bash

import (
	"os/exec"
	"strconv"
	"syscall"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime/background"
)

var (
	errSignalINT  = background.ErrSignalINT
	errSignalTERM = background.ErrSignalTERM
)

const (
	syscallSIGINT  = syscall.Signal(0x2)
	syscallSIGTERM = syscall.Signal(0xf)
)

func setSysProc(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

func killProcessTree(pid int) {
	_ = exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
}

func signalProcessTree(pid int, _ syscall.Signal) {
	killProcessTree(pid)
}
