package sessionstore

import (
	"os"
	"path/filepath"
)

// syncObserver, set by tests only, learns of every sync this package makes,
// right after it succeeds: what reached the disk, as a power cut would leave it.
var syncObserver func(f *os.File)

// syncData makes the data written to f durable.
func syncData(f *os.File) error {
	if err := fdatasyncFile(f); err != nil {
		return err
	}
	if syncObserver != nil {
		syncObserver(f)
	}
	return nil
}

// syncFile makes f durable, data and metadata.
func syncFile(f *os.File) error {
	if err := f.Sync(); err != nil {
		return err
	}
	if syncObserver != nil {
		syncObserver(f)
	}
	return nil
}

func dirsUp(dir, root string) []string {
	root = filepath.Clean(root)
	var out []string
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		out = append(out, d)
		if d == root || filepath.Dir(d) == d {
			return out
		}
	}
}
