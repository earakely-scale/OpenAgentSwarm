//go:build windows

package durable

import (
	"os"

	"golang.org/x/sys/windows"
)

// rename moves from over to and doesn't return before the move is on disk. NTFS writes its metadata log lazily, so
// a plain MoveFileEx (what os.Rename calls) can return before the new entry is durable, and after a power cut the
// file can be back at its old version or missing. MOVEFILE_WRITE_THROUGH makes the call wait for the flush.
func rename(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// SyncDir confirms dir exists and does nothing more. Windows can't flush a directory: FlushFileBuffers on a handle
// opened with os.Open fails with "Access is denied", and a directory can't be opened for writing. The rename that
// WriteFile does is written through (see rename), so the entry it changes is already on disk.
func SyncDir(dir string) error {
	_, err := os.Stat(dir)
	return err
}
