//go:build windows

package durable

import "os"

// SyncDir confirms dir exists and does nothing more. Windows can't flush a directory: FlushFileBuffers on a handle
// opened with os.Open fails with "Access is denied", and a directory can't be opened for writing. NTFS journals the
// directory entries a rename or create changes, so the rename WriteFile does is already durable there.
func SyncDir(dir string) error {
	_, err := os.Stat(dir)
	return err
}
