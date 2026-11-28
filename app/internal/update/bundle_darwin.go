//go:build darwin

package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// unpackBundle unpacks a zip made by ditto with ditto, which puts back the
// modes, links and attributes the bundle's signature covers.
func unpackBundle(zipPath, dir string) error {
	return run("/usr/bin/ditto", "-x", "-k", zipPath, dir)
}

// copyTree copies a bundle as ditto does: everything kept.
func copyTree(src, dst string) error { return run("/usr/bin/ditto", src, dst) }

// plistValue reads one string of the bundle's Info.plist.
func plistValue(app, key string) (string, error) {
	out, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// verifySignature checks the bundle against its signature: nothing missing,
// added or changed.
func verifySignature(app string) error {
	if err := run("/usr/bin/codesign", "--verify", "--deep", "--strict", app); err != nil {
		return fmt.Errorf("signature: %w", err)
	}
	return nil
}

// swapsAtomically says whether the volume of dir exchanges two folders in
// one step (renamex_np RENAME_SWAP): APFS does. Other volumes (HFS+, network
// shares, FAT) are updated by hand. testAtomicSwap, for tests, answers instead.
func swapsAtomically(dir string) bool {
	if testAtomicSwap != nil {
		return *testAtomicSwap
	}
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return false
	}
	return unix.ByteSliceToString(st.Fstypename[:]) == "apfs"
}

var testAtomicSwap *bool

// renameSwap is renamex_np with RENAME_SWAP; tests make it unsupported.
var renameSwap = func(a, b string) error { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }

// errNoAtomicSwap is a volume that cannot exchange two folders in one step.
var errNoAtomicSwap = errors.New("the volume of the program cannot swap folders in one step (not APFS); update by hand")

// swapPaths exchanges two folders in one step (APFS). A volume without it
// (HFS+, a network share) is refused: done with two renames, a stop between
// them would leave no program at its place, and nothing could start to put
// it back. The update is then one to install by hand.
func swapPaths(a, b string) error {
	err := renameSwap(a, b)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
		return errNoAtomicSwap
	}
	return err
}

// openApp starts a bundle as the Finder does.
func openApp(app string) error { return run("/usr/bin/open", app) }

// stopApp ends the programs that run from the bundle app: asked first,
// killed after a while, and waited for until they are gone. It fails when
// one is still there after that.
func stopApp(app string) error {
	exe := filepath.Join(app, "Contents", "MacOS", bundleExe)
	// A list that cannot be had says nothing: it is never taken for "none".
	signal := func(sig syscall.Signal) (bool, error) {
		pids, err := pidsOf(exe)
		if err != nil {
			return false, err
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, sig)
		}
		return len(pids) > 0, nil
	}
	gone := func(wait time.Duration) (bool, error) {
		for waited := time.Duration(0); waited < wait; waited += 100 * time.Millisecond {
			time.Sleep(100 * time.Millisecond)
			pids, err := pidsOf(exe)
			if err != nil {
				return false, err
			}
			if len(pids) == 0 {
				return true, nil
			}
		}
		return false, nil
	}
	some, err := signal(syscall.SIGTERM)
	if err != nil {
		return fmt.Errorf("cannot tell what runs: %w", err)
	}
	if !some {
		return nil
	}
	if ok, err := gone(3 * time.Second); err != nil {
		return fmt.Errorf("cannot tell what runs: %w", err)
	} else if ok {
		return nil
	}
	if _, err := signal(syscall.SIGKILL); err != nil {
		return fmt.Errorf("cannot tell what runs: %w", err)
	}
	if ok, err := gone(5 * time.Second); err != nil {
		return fmt.Errorf("cannot tell what runs: %w", err)
	} else if ok {
		return nil
	}
	return errors.New("the new version does not end")
}

// pidsOf lists the processes whose program is exe, the path compared as it
// is (pgrep and pkill would read it as a pattern: a folder named with
// parentheses or a dot would not, or would wrongly, match).
func pidsOf(exe string) ([]int, error) {
	out, err := listProcesses()
	if err != nil {
		return nil, err
	}
	return matchPIDs(out, exe, os.Getpid()), nil
}

// listProcesses is ps, one "pid program" a line; tests make it fail.
var listProcesses = func() (string, error) {
	out, err := exec.Command("/bin/ps", "-axww", "-o", "pid=,comm=").Output()
	return string(out), err
}

// canRenameIn says whether this process may rename the entry app of dir and
// put one of its own beside it: dir writable and, when dir is sticky, app its
// own. The bundle's own modes do not matter: within one folder a rename does
// not touch what is inside.
func canRenameIn(dir, app string) bool {
	if unix.Access(dir, unix.W_OK|unix.X_OK) != nil {
		return false
	}
	st, err := os.Stat(dir)
	if err != nil {
		return false
	}
	if st.Mode()&os.ModeSticky == 0 {
		return true
	}
	var ast unix.Stat_t
	return unix.Lstat(app, &ast) == nil && int(ast.Uid) == os.Geteuid()
}

// macAlert shows a message as macOS does, the helper having no window.
func macAlert(title, msg string) {
	_ = exec.Command("/usr/bin/osascript",
		"-e", "on run argv", "-e", "display alert (item 1 of argv) message (item 2 of argv)", "-e", "end run",
		title, msg).Run()
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return fmt.Errorf("%s: %v: %s", filepath.Base(name), err, s)
		}
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return nil
}
