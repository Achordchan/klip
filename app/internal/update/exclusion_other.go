//go:build !windows

package update

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// updateLockPath is the lock of the helpers of this user: one file, wherever
// the data is, so that two helpers never work on the installation at once.
func updateLockPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "Klip", "update.lock")
}

// holdUpdateExclusion takes the lock of the helpers, or fails at once when
// another holds it. The lock goes with the process: a helper that dies holds
// nothing. Klip itself does not take it, and a start of Klip does not wait
// for it (UpdateInProgress): only the helpers change the installation.
func holdUpdateExclusion() (func(), error) {
	path := updateLockPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errUpdateBusy
		}
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func UpdateInProgress() bool { return false }
