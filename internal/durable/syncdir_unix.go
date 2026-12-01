//go:build !windows

package durable

import "os"

// SyncDir syncs a directory, so the files created, renamed or removed in it stay that way after a power cut.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
