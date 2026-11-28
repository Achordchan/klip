//go:build darwin

package update

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

var errNotSupported error = unix.ENOTSUP

// When what runs cannot be listed, nothing counts as ended.
func TestStopAppWithoutAProcessListFails(t *testing.T) {
	old := listProcesses
	listProcesses = func() (string, error) { return "", errors.New("fork: resource temporarily unavailable") }
	defer func() { listProcesses = old }()
	if err := stopApp("/Applications/Klip.app"); err == nil {
		t.Fatal("an unknown state taken for ended")
	}
}

func setAtomicSwapForTest(v *bool) { testAtomicSwap = v }
