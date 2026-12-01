package bridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrHeld is the error Open returns when another bridge holds the membership folder.
var ErrHeld = errors.New("another bridge runs on this membership")

// errLocked is what lockFile returns when another open file holds the lock.
var errLocked = errors.New("locked")

const lockName = "bridge.lock"

// lockDir takes the membership folder for one bridge: an exclusive lock on bridge.lock, which the OS holds until the
// file is closed or the process ends, however it ends. Two bridges on one folder would each write entries.jsonl over
// the other's lines. A lock someone else holds is tried again for a second, so a probe (Held) never makes a starting
// bridge fail.
func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for tries := 0; ; tries++ {
		err = lockFile(f)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, errLocked) || tries == 20 {
			f.Close()
			if errors.Is(err, errLocked) {
				return nil, fmt.Errorf("%w (%s holds %s): stop it with oas stop first", ErrHeld, holder(dir),
					filepath.Join(dir, lockName))
			}
			return nil, fmt.Errorf("%s: %w", lockName, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// holder names the process that runs the folder's bridge, as far as bridge.pid says.
func holder(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "bridge.pid"))
	if err != nil || len(raw) == 0 {
		return "a process"
	}
	return "process " + string(raw)
}

// Held reports whether a bridge holds the membership folder: one running, or replaying its log before it answers.
func Held(dir string) bool {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	err = lockFile(f)
	if err == nil {
		unlockFile(f)
	}
	return errors.Is(err, errLocked)
}

// Close releases the membership folder for another bridge. Call it once nothing of this bridge runs.
func (b *Bridge) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lock == nil {
		return nil
	}
	unlockFile(b.lock)
	err := b.lock.Close()
	b.lock = nil
	return err
}
