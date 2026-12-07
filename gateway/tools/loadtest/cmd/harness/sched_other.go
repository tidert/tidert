//go:build !windows

package main

// boostSchedulerResolution is a no-op on platforms where the OS
// scheduler already runs at ≤ 1 ms resolution (Linux, macOS).
func boostSchedulerResolution() {}
