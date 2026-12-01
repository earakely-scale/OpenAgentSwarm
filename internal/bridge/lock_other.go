//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package bridge

import "os"

// lockFile can't lock on this platform: nothing stops a second bridge on one folder here.
func lockFile(*os.File) error { return nil }

func unlockFile(*os.File) error { return nil }
