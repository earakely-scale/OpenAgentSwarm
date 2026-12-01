//go:build !windows

package durable

import "os"

// rename moves from over to; the directory sync that follows makes it durable.
func rename(from, to string) error { return os.Rename(from, to) }

// SyncDir syncs a directory, so the files created, renamed or removed in it stay that way after a power cut.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
