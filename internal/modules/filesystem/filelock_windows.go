//go:build windows

package filesystem

// lockFile is a no-op on Windows (no flock); concurrent same-file writes degrade
// to last-writer-wins there. The unlock func is always safe to call.
func lockFile(abs string) (func(), error) {
	return func() {}, nil
}
