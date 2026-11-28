//go:build !darwin

package update

import "errors"

var (
	errNotSupported = errors.New("not supported")
	renameSwap      = func(string, string) error { return errNotSupported }
)

func setAtomicSwapForTest(*bool) {}
