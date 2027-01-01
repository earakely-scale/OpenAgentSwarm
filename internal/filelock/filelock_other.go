//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package filelock

import (
	"errors"
	"os"
)

// Lock can't lock on this platform, so it refuses rather than let two processes share a folder.
func Lock(*os.File) error { return errors.New("no file locks on this platform") }
