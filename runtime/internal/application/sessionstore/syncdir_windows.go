//go:build windows

package sessionstore

// syncDir: NTFS journals a directory's names with the file itself, and a
// directory cannot be flushed on Windows.
func syncDir(string) error { return nil }
