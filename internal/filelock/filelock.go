// Package filelock takes an exclusive lock on an open file without waiting, so that one process at a time can own a
// folder. The lock belongs to the open file: closing it lets go, and a second open of the same file, even in this
// process, can't take it.
package filelock

import "errors"

// ErrLocked is what Lock returns when another open file holds the lock.
var ErrLocked = errors.New("another process holds the lock")
