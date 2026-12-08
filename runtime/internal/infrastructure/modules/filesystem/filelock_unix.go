//go:build !windows

package filesystem

import (
	"os"
	"syscall"
)

// lockFile takes an exclusive advisory (flock) lock on an EXISTING file so a
// concurrent read-modify-write on the same path can't clobber it (lost update).
// Different paths never contend. Returns an error for a non-existent file (a new
// write has no prior content to lose) — the caller then proceeds unlocked.
func lockFile(abs string) (func(), error) {
	f, err := os.OpenFile(abs, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
