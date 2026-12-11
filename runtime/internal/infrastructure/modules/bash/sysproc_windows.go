//go:build windows

package bash

import (
	"os/exec"
	"strconv"
	"syscall"

	"github.com/tidert/tidert/runtime/internal/application/bgtask"
)

var (
	errSignalINT  = bgtask.ErrSignalINT
	errSignalTERM = bgtask.ErrSignalTERM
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
