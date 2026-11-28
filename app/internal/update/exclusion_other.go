//go:build !windows

package update

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// updateLockPath is the lock of the helpers. In dir (a bundle's folder,
// /Applications): one lock for every account that may replace what is
// there. Without dir: the lock of this user's helpers.
func updateLockPath(dir string) string {
	if dir != "" {
		return filepath.Join(dir, ".Klip-update.lock")
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	return filepath.Join(cache, "Klip", "update.lock")
}

// holdUpdateExclusion takes the lock of the helpers, or fails at once when
// another holds it. The lock goes with the process: a helper that dies holds
// nothing. The file is left in place (removing it would let two helpers lock
// two files) and readable by all, so that another account can lock it too.
// Klip itself does not take it, and a start of Klip does not wait for it
// (UpdateInProgress): only the helpers change the installation.
func holdUpdateExclusion(dir string) (func(), error) {
	path := updateLockPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o644)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(0o644) // as created by another account's umask, perhaps narrower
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
