// Package durable writes files so that a crash, a kill or a full disk leaves either the old content or the new, never
// a mix, and so that what a write returned for survives a power cut: the data and the directory entry are both synced.
package durable

import (
	"os"
	"path/filepath"
)

// WriteFile replaces path with data: it writes a temporary file beside it, syncs it, renames it over path and syncs
// the directory (on Windows the rename itself is written through, and there is no directory to sync). On an error path is unchanged.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return SyncDir(dir)
}

// SyncFile syncs a file that was written without syncing, such as an append-only file synced only when its content
// is vouched for.
func SyncFile(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
