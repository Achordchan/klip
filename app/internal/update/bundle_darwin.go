//go:build darwin

package update

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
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
// killed after a while.
func stopApp(app string) {
	exe := filepath.Join(app, "Contents", "MacOS", bundleExe)
	_ = exec.Command("/usr/bin/pkill", "-TERM", "-f", exe).Run()
	for i := 0; i < 30; i++ {
		if exec.Command("/usr/bin/pgrep", "-f", exe).Run() != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = exec.Command("/usr/bin/pkill", "-KILL", "-f", exe).Run()
}

// dirWritable says whether this process may create and rename entries in
// dir, without writing anything there (inside the bundle a file would break
// its seal).
func dirWritable(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }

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
