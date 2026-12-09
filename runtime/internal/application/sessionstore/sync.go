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

// syncDirsUp syncs dir and each directory above it up to root included, so a
// path created under root is found after a power cut.
func syncDirsUp(dir, root string) error {
	root = filepath.Clean(root)
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if err := syncDir(d); err != nil {
			return err
		}
		if d == root || filepath.Dir(d) == d {
			return nil
		}
	}
}
