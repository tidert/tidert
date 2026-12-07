//go:build unix

package diskguard

import "syscall"

// statfsFree returns available bytes for unprivileged writes on the volume
// holding root. Uses Bavail (blocks free to non-root), matching what a normal
// process can actually write.
func statfsFree(root string) (int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}
