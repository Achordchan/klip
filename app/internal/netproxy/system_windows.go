package netproxy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The current user's proxy settings and the running of their script, through
// WinHTTP: WinHttpGetIEProxyConfigForCurrentUser reads what Internet Options
// (and the tools that set the system proxy) wrote, the active connection's
// included; WinHttpGetProxyForUrlEx downloads and runs a PAC script, and
// gives every way it names, DIRECT included (WinHttpGetProxyForUrl, used where
// the Ex one is missing, before Windows 8, stops its list at a DIRECT).

var (
	winhttp            = windows.NewLazySystemDLL("winhttp.dll")
	procIEProxyConfig  = winhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	procOpen           = winhttp.NewProc("WinHttpOpen")
	procCloseHandle    = winhttp.NewProc("WinHttpCloseHandle")
	procSetTimeouts    = winhttp.NewProc("WinHttpSetTimeouts")
	procGetProxyForURL = winhttp.NewProc("WinHttpGetProxyForUrl")
	procCreateResolver = winhttp.NewProc("WinHttpCreateProxyResolver")
	procSetCallback    = winhttp.NewProc("WinHttpSetStatusCallback")
	procGetProxyEx     = winhttp.NewProc("WinHttpGetProxyForUrlEx")
	procGetProxyResult = winhttp.NewProc("WinHttpGetProxyResult")
	procFreeResult     = winhttp.NewProc("WinHttpFreeProxyResult")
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

// WINHTTP_PROXY_RESULT_ENTRY
type proxyResultEntry struct {
	Proxy  int32 // fProxy: FALSE for DIRECT
	Bypass int32
	Scheme int32 // INTERNET_SCHEME
	Host   *uint16
	Port   uint16
}

// WINHTTP_PROXY_RESULT
type proxyResult struct {
	Count   uint32
	Entries *proxyResultEntry
}

// WINHTTP_ASYNC_RESULT
type asyncResult struct {
	Result uintptr
	Error  uint32
}

const (
	flagAsync           = 0x10000000 // WINHTTP_FLAG_ASYNC
	statusProxyComplete = 0x01000000 // WINHTTP_CALLBACK_STATUS_GETPROXYFORURL_COMPLETE (and its flag)
	statusRequestError  = 0x00200000 // WINHTTP_CALLBACK_STATUS_REQUEST_ERROR (and its flag)
	errorIOPending      = 997
	schemeHTTPS         = 2 // INTERNET_SCHEME_HTTPS
	schemeSOCKS         = 4 // INTERNET_SCHEME_SOCKS
	pacExWait           = 3 * pacTimeoutMs * time.Millisecond
)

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

// systemPAC runs the script at pacURL for u: the ways it names, in its
// order, as "scheme://host:port" or DIRECT, joined by ";"; "" for DIRECT
// alone.
func systemPAC(pacURL string, u *url.URL) (string, error) {
	if procGetProxyEx.Find() == nil && procCreateResolver.Find() == nil && procGetProxyResult.Find() == nil {
		return systemPACEx(pacURL, u)
	}
	return systemPACOld(pacURL, u)
}

// The answers of WinHttpGetProxyForUrlEx, by the context its call was given.
var (
	pacWaits  sync.Map // uintptr -> chan pacDone
	pacNextID atomic.Uintptr
	// One callback for every call: Windows callbacks are few and never freed.
	pacCallback = windows.NewCallback(func(_, ctx, status uintptr, info *asyncResult, _ uintptr) uintptr {
		if ch, ok := pacWaits.LoadAndDelete(ctx); ok {
			d := pacDone{status: uint32(status)}
			if uint32(status) == statusRequestError && info != nil {
				d.err = syscall.Errno(info.Error)
			}
			ch.(chan pacDone) <- d
		}
		return 0
	})
)

type pacDone struct {
	status uint32
	err    error
}

func systemPACEx(pacURL string, u *url.URL) (string, error) {
	agent, _ := windows.UTF16PtrFromString("Klip")
	target, err := windows.UTF16PtrFromString(u.String())
	if err != nil {
		return "", err
	}
	script, err := windows.UTF16PtrFromString(pacURL)
	if err != nil {
		return "", err
	}
	session, _, e := procOpen.Call(uintptr(unsafe.Pointer(agent)), accessTypeNoProxy, 0, 0, flagAsync)
	if session == 0 {
		return "", e
	}
	defer procCloseHandle.Call(session)
	procSetTimeouts.Call(session, pacTimeoutMs, pacTimeoutMs, pacTimeoutMs, pacTimeoutMs)
	var resolver uintptr
	if r, _, _ := procCreateResolver.Call(session, uintptr(unsafe.Pointer(&resolver))); r != 0 {
		return "", fmt.Errorf("WinHttpCreateProxyResolver: %w", syscall.Errno(r))
	}
	defer procCloseHandle.Call(resolver)
	if r, _, e := procSetCallback.Call(resolver, pacCallback, statusProxyComplete|statusRequestError, 0); r == ^uintptr(0) {
		return "", fmt.Errorf("WinHttpSetStatusCallback: %w", e)
	}
	id := pacNextID.Add(1)
	ch := make(chan pacDone, 1)
	pacWaits.Store(id, ch)
	defer pacWaits.Delete(id)
	// No automatic sign-in: a script's server (or whoever answers for it on
	// the network) asking for credentials gets none of the user's Windows
	// ones. A script behind a sign-in is not had, and the fixed proxy serves.
	opts := autoProxyOptions{Flags: autoProxyConfigURL, AutoConfigURL: script}
	if r, _, _ := procGetProxyEx.Call(resolver, uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(&opts)), id); r != errorIOPending {
		return "", fmt.Errorf("WinHttpGetProxyForUrlEx: %w", syscall.Errno(r))
	}
	var done pacDone
	select {
	case done = <-ch:
	case <-time.After(pacExWait):
		return "", errors.New("WinHttpGetProxyForUrlEx: no answer")
	}
	if done.status != statusProxyComplete {
		if done.err == nil {
			done.err = errors.New("failed")
		}
		return "", fmt.Errorf("WinHttpGetProxyForUrlEx: %w", done.err)
	}
	var res proxyResult
	if r, _, _ := procGetProxyResult.Call(resolver, uintptr(unsafe.Pointer(&res))); r != 0 {
		return "", fmt.Errorf("WinHttpGetProxyResult: %w", syscall.Errno(r))
	}
	defer procFreeResult.Call(uintptr(unsafe.Pointer(&res)))
	var ways []string
	if res.Count > 0 && res.Entries != nil {
		for _, e := range unsafe.Slice(res.Entries, res.Count) {
			ways = append(ways, resultWay(e))
		}
	}
	if len(ways) == 1 && ways[0] == "DIRECT" {
		return "", nil
	}
	return strings.Join(ways, ";"), nil
}

// resultWay is an entry of the script's answer as order reads it.
func resultWay(e proxyResultEntry) string {
	if e.Proxy == 0 || e.Host == nil {
		return "DIRECT"
	}
	scheme := "http"
	switch e.Scheme {
	case schemeHTTPS:
		scheme = "https"
	case schemeSOCKS:
		scheme = "socks4" // a script's SOCKS: version 4, as WinINet takes it
	}
	return scheme + "://" + net.JoinHostPort(windows.UTF16PtrToString(e.Host), strconv.Itoa(int(e.Port)))
}

// systemPACOld is the script's answer by WinHttpGetProxyForUrl: its list
// ends where the script said DIRECT.
func systemPACOld(pacURL string, u *url.URL) (string, error) {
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
