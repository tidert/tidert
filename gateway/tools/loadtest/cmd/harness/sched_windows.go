//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// boostSchedulerResolution asks Windows to drop the system timer
// resolution to 1 ms for the lifetime of this process. The default
// Windows scheduler timer fires at ~15.6 ms which alone caps any
// ticker-based driver at ~64 events/s — even with rate.Limiter the
// finer resolution helps once the Go runtime needs to park goroutines.
//
// The change is process-scoped and reverted at exit automatically.
// On non-Windows platforms this is a no-op (separate build file).
func boostSchedulerResolution() {
	winmm, err := syscall.LoadLibrary("winmm.dll")
	if err != nil {
		return
	}
	timeBeginPeriod, err := syscall.GetProcAddress(winmm, "timeBeginPeriod")
	if err != nil {
		return
	}
	const targetMs = 1
	_, _, _ = syscall.SyscallN(uintptr(timeBeginPeriod), uintptr(targetMs))
	_ = unsafe.Sizeof(uintptr(0))
}
