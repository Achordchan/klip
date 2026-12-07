// Package netproxy picks the proxy of a request as the system has it. Go
// reads only the environment (HTTP_PROXY and the like); on Windows the proxy
// a VPN or a proxy tool sets is the system's (Internet Options, WinINet), so a
// request of Klip went straight past it and timed out where the direct way
// is blocked.
//
// The order: a proxy set in the environment wins, as for any Go program; then
// the system's automatic configuration script (PAC), then its fixed proxy with
// its bypass list. "Automatically detect settings" (WPAD) is not followed: it
// would make every request wait for a discovery that most networks do not
// answer. A loopback address never goes through a proxy.
package netproxy

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Func is the Proxy of an http.Transport: the proxy for req, nil for none.
func Func(req *http.Request) (*url.URL, error) { return std.proxy(req) }

// Transport is http.DefaultTransport with Func as its proxy.
func Transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = Func
	return t
}

// settings are the system's proxy settings: the script's address, the fixed
// proxy ("host:port" or "http=host:port;https=host:port;socks=host:port") and
// its bypass list ("localhost;*.lan;<local>"). Empty when not set.
type settings struct {
	PAC, Server, Bypass string
}

const (
	settingsFor = 10 * time.Second // the system's settings are read again after this
	pacFor      = 5 * time.Minute  // a script's answer for a host is kept this long
	pacErrFor   = time.Minute      // and its failure this long
)

type pacAnswer struct {
	list string // "" for DIRECT
	err  error
	at   time.Time
}

type resolver struct {
	envSet func() bool
	env    func(*http.Request) (*url.URL, error)
	system func() settings
	// pac runs the script at pacURL for u: the proxies it names ("host:port;
	// host2:port"), or "" to go direct.
	pac func(pacURL string, u *url.URL) (string, error)
	now func() time.Time

	mu     sync.Mutex
	set    settings
	readAt time.Time
	pacs   map[string]pacAnswer
}

var std = &resolver{envSet: envSet, env: http.ProxyFromEnvironment, system: systemSettings, pac: systemPAC, now: time.Now}

// envSet says whether the environment names a proxy.
func envSet() bool {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func (r *resolver) proxy(req *http.Request) (*url.URL, error) {
	u := req.URL
	host := u.Hostname()
	if loopback(host) {
		return nil, nil
	}
	if r.envSet() {
		return r.env(req)
	}
	s := r.settings()
	if s.PAC != "" && r.pac != nil {
		if list, err := r.runPAC(s.PAC, u); err == nil {
			if list == "" {
				return nil, nil
			}
			return parseServer(list, u.Scheme), nil
		}
		// The script could not be had or run: the fixed proxy, if any.
	}
	if s.Server == "" || bypassed(s.Bypass, u) {
		return nil, nil
	}
	return parseServer(s.Server, u.Scheme), nil
}

func (r *resolver) settings() settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now := r.now(); r.readAt.IsZero() || now.Sub(r.readAt) >= settingsFor {
		r.set, r.readAt = r.system(), now
	}
	return r.set
}

func (r *resolver) runPAC(pacURL string, u *url.URL) (string, error) {
	key := pacURL + "\x00" + u.Scheme + "\x00" + u.Host
	now := r.now()
	r.mu.Lock()
	a, ok := r.pacs[key]
	r.mu.Unlock()
	if ok && (a.err == nil && now.Sub(a.at) < pacFor || a.err != nil && now.Sub(a.at) < pacErrFor) {
		return a.list, a.err
	}
	list, err := r.pac(pacURL, &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"})
	r.mu.Lock()
	if r.pacs == nil {
		r.pacs = map[string]pacAnswer{}
	}
	r.pacs[key] = pacAnswer{list: list, err: err, at: now}
	r.mu.Unlock()
	return list, err
}

// loopback says whether host is this machine.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// parseServer is the proxy for a request of scheme in a WinINet proxy list:
// one "host:port" for every scheme, or "scheme=host:port" entries, of which
// socks= serves the schemes without their own (as SOCKS5, the one Go
// speaks). nil when the list has none for scheme.
func parseServer(list, scheme string) *url.URL {
	entries := strings.FieldsFunc(list, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' })
	if len(entries) == 0 {
		return nil
	}
	if !strings.Contains(list, "=") {
		return proxyURL(entries[0], "http")
	}
	var socks string
	for _, e := range entries {
		k, v, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		switch k = strings.ToLower(strings.TrimSpace(k)); {
		case k == strings.ToLower(scheme):
			return proxyURL(v, "http")
		case k == "socks" && socks == "":
			socks = v
		}
	}
	if socks != "" {
		return proxyURL(socks, "socks5")
	}
	return nil
}

// proxyURL is the address of a proxy, given with or without its scheme.
func proxyURL(s, scheme string) *url.URL {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = scheme + "://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}

// bypassed says whether u goes direct by the bypass list: patterns with *
// wildcards matched against the host (or host:port when the pattern has a
// port), and <local> for the names without a dot.
func bypassed(list string, u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	for _, p := range strings.FieldsFunc(strings.ToLower(list), func(r rune) bool { return r == ';' || r == ',' || r == ' ' || r == '\t' }) {
		if _, rest, ok := strings.Cut(p, "://"); ok {
			p = rest
		}
		switch {
		case p == "<local>":
			if !strings.Contains(host, ".") && net.ParseIP(host) == nil {
				return true
			}
		case strings.HasPrefix(p, "<"):
		case strings.Count(p, ":") == 1:
			if glob(p, net.JoinHostPort(host, port)) {
				return true
			}
		case glob(p, host):
			return true
		}
	}
	return false
}

// glob matches s against a pattern in which * stands for any run of
// characters.
func glob(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	ok, _ := regexp.MatchString("^"+strings.Join(parts, ".*")+"$", s)
	return ok
}
