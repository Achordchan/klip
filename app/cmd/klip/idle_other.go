//go:build !windows && !darwin

package main

import "time"

// systemIdle: updates install by themselves on Windows and macOS only, so elsewhere
// the user is never taken to be away.
func systemIdle() time.Duration { return 0 }
