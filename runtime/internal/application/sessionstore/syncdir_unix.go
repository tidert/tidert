//go:build !windows

package sessionstore

import "os"

// syncDir makes the names in dir durable: files created or renamed into it.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return syncFile(d)
}
