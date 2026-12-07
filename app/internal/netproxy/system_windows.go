package netproxy

import (
	"errors"
	"net/url"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The current user's proxy settings and the running of their script, through
// WinHTTP: WinHttpGetIEProxyConfigForCurrentUser reads what Internet Options
// (and the tools that set the system proxy) wrote, the active connection's
// included; WinHttpGetProxyForUrl downloads and runs a PAC script.

var (
	winhttp            = windows.NewLazySystemDLL("winhttp.dll")
	procIEProxyConfig  = winhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	procOpen           = winhttp.NewProc("WinHttpOpen")
	procCloseHandle    = winhttp.NewProc("WinHttpCloseHandle")
	procSetTimeouts    = winhttp.NewProc("WinHttpSetTimeouts")
	procGetProxyForURL = winhttp.NewProc("WinHttpGetProxyForUrl")
	procGlobalFree     = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

// WINHTTP_CURRENT_USER_IE_PROXY_CONFIG
type ieProxyConfig struct {
	AutoDetect    int32
	AutoConfigURL *uint16
	Proxy         *uint16
	ProxyBypass   *uint16
}

// WINHTTP_AUTOPROXY_OPTIONS
type autoProxyOptions struct {
	Flags                 uint32
	AutoDetectFlags       uint32
	AutoConfigURL         *uint16
	Reserved              uintptr
	ReservedDword         uint32
	AutoLogonIfChallenged int32
}

// WINHTTP_PROXY_INFO
type proxyInfo struct {
	AccessType  uint32
	Proxy       *uint16
	ProxyBypass *uint16
}

const (
	accessTypeNoProxy    = 1 // WINHTTP_ACCESS_TYPE_NO_PROXY
	accessTypeNamedProxy = 3 // WINHTTP_ACCESS_TYPE_NAMED_PROXY
	autoProxyConfigURL   = 2 // WINHTTP_AUTOPROXY_CONFIG_URL
	pacTimeoutMs         = 5000
)

// takeString is a string WinHTTP allocated, which it frees.
func takeString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	procGlobalFree.Call(uintptr(unsafe.Pointer(p)))
	return s
}

func systemSettings() settings {
	if procIEProxyConfig.Find() != nil {
		return settings{}
	}
	var c ieProxyConfig
	if r, _, _ := procIEProxyConfig.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return settings{}
	}
	return settings{PAC: takeString(c.AutoConfigURL), Server: takeString(c.Proxy), Bypass: takeString(c.ProxyBypass)}
}

func systemPAC(pacURL string, u *url.URL) (string, error) {
	if err := procGetProxyForURL.Find(); err != nil {
		return "", err
	}
	agent, _ := windows.UTF16PtrFromString("Klip")
	target, err := windows.UTF16PtrFromString(u.String())
	if err != nil {
		return "", err
	}
	script, err := windows.UTF16PtrFromString(pacURL)
	if err != nil {
		return "", err
	}
	h, _, e := procOpen.Call(uintptr(unsafe.Pointer(agent)), accessTypeNoProxy, 0, 0, 0)
	if h == 0 {
		return "", e
	}
	defer procCloseHandle.Call(h)
	procSetTimeouts.Call(h, pacTimeoutMs, pacTimeoutMs, pacTimeoutMs, pacTimeoutMs)
	// No automatic sign-in: a script's server (or whoever answers for it on
	// the network) asking for credentials gets none of the user's Windows
	// ones. A script behind a sign-in is not had, and the fixed proxy serves.
	opts := autoProxyOptions{Flags: autoProxyConfigURL, AutoConfigURL: script}
	var info proxyInfo
	r, _, e := procGetProxyForURL.Call(h, uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(&opts)), uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		if e == nil {
			e = errors.New("WinHttpGetProxyForUrl failed")
		}
		return "", e
	}
	list := takeString(info.Proxy)
	takeString(info.ProxyBypass)
	if info.AccessType != accessTypeNamedProxy {
		return "", nil
	}
	return list, nil
}
