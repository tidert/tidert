//go:build linux && (amd64 || arm64)

package bash

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

var seccompDenied = append([]uintptr{
	unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
	unix.SYS_KEYCTL, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY,
	unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD,
	unix.SYS_KEXEC_LOAD, unix.SYS_KEXEC_FILE_LOAD,
	unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE, unix.SYS_DELETE_MODULE,
	unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_UNSHARE, unix.SYS_SETNS,
	unix.SYS_OPEN_BY_HANDLE_AT, unix.SYS_NAME_TO_HANDLE_AT,
	unix.SYS_SWAPON, unix.SYS_SWAPOFF, unix.SYS_REBOOT, unix.SYS_ACCT, unix.SYS_PIVOT_ROOT,
	unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_MOUNT_SETATTR,
	unix.SYS_FSOPEN, unix.SYS_FSMOUNT, unix.SYS_FSCONFIG, unix.SYS_FSPICK, unix.SYS_MOVE_MOUNT, unix.SYS_OPEN_TREE,
	unix.SYS_MKNODAT, unix.SYS_LOOKUP_DCOOKIE, unix.SYS_QUOTACTL, unix.SYS_SYSLOG, unix.SYS_VHANGUP,
}, seccompArchDenied...)

const (
	bpfLdWAbs   = 0x20
	bpfJeqK     = 0x15
	bpfJgeK     = 0x35
	bpfRetK     = 0x06
	retKill     = 0x80000000
	retAllow    = 0x7fff0000
	retErrnoEPe = 0x00050000 | uint32(unix.EPERM)
)

type bpfInsn struct {
	code   uint16
	jt, jf uint8
	k      uint32
}

func seccompProgram() ([]byte, error) {
	prog := []bpfInsn{
		{bpfLdWAbs, 0, 0, 4},
		{bpfJeqK, 1, 0, seccompArch},
		{bpfRetK, 0, 0, retKill},
		{bpfLdWAbs, 0, 0, 0},
	}
	if seccompX32Guard {
		prog = append(prog, bpfInsn{bpfJgeK, 0, 1, 0x40000000}, bpfInsn{bpfRetK, 0, 0, retKill})
	}
	n := len(seccompDenied)
	for i, nr := range seccompDenied {
		prog = append(prog, bpfInsn{bpfJeqK, uint8(n - i), 0, uint32(nr)})
	}
	prog = append(prog, bpfInsn{bpfRetK, 0, 0, retAllow}, bpfInsn{bpfRetK, 0, 0, retErrnoEPe})
	out := make([]byte, 0, len(prog)*8)
	for _, in := range prog {
		out = binary.LittleEndian.AppendUint16(out, in.code)
		out = append(out, in.jt, in.jf)
		out = binary.LittleEndian.AppendUint32(out, in.k)
	}
	return out, nil
}
