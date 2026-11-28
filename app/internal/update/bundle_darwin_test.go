//go:build darwin

package update

import "golang.org/x/sys/unix"

var errNotSupported error = unix.ENOTSUP
