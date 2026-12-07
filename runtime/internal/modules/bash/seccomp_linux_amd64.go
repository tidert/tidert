package bash

import "golang.org/x/sys/unix"

const (
	seccompArch     = 0xc000003e
	seccompX32Guard = true
)

var seccompArchDenied = []uintptr{unix.SYS_IOPL, unix.SYS_IOPERM, unix.SYS_MKNOD}
