//go:build !windows

package netproxy

import "net/url"

// Elsewhere only the environment is read, as Go does.
func systemSettings() settings { return settings{} }

var systemPAC func(pacURL string, u *url.URL) (string, error)
