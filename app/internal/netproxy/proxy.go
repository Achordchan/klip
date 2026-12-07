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
	"context"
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
	pacFor      = 5 * time.Minute  // a script's answer for an address is kept this long
	pacErrFor   = time.Minute      // and its failure this long
	pacKept     = 256              // answers kept at most
)

type pacAnswer struct {
	list string // "" for DIRECT
	err  error
	at   time.Time
}

// pacRun is a run of the script under way: the requests that need its answer
// wait for done, or for their own end.
type pacRun struct {
	done chan struct{}
	list string
	err  error
}

type resolver struct {
	envSet func() bool
	env    func(*http.Request) (*url.URL, error)
	system func() settings
	// pac runs the script at pacURL for u: the proxies it names ("host:port;
	// host2:port"), or "" to go direct.
	pac func(pacURL string, u *url.URL) (string, error)
	now func() time.Time

	mu      sync.Mutex
	set     settings
	readAt  time.Time
	pacs    map[string]pacAnswer
	running map[string]*pacRun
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
		list, err := r.runPAC(req.Context(), s.PAC, u)
		if err == nil {
			if list == "" {
				return nil, nil
			}
			return parseServer(list, u.Scheme), nil
		}
		if cerr := req.Context().Err(); cerr != nil {
			return nil, cerr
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

// pacTarget is the address the script is asked about. For https it is the
// origin alone, as Chrome and Firefox give it: the path and query of an https
// request are not the network's to see, and a script can carry what it is
// given off the machine (in a DNS lookup, say). For http, which the network
// sees whole anyway, it is the whole address, so a script that routes by path
// is followed. Never the user name, password or fragment.
func pacTarget(u *url.URL) *url.URL {
	t := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}
	if !strings.EqualFold(u.Scheme, "https") {
		t.Path, t.RawPath, t.RawQuery = u.Path, u.RawPath, u.RawQuery
		if t.Path == "" {
			t.Path = "/"
		}
	}
	return t
}

// runPAC is the script's answer for u, from the cache while it is fresh. The
// script runs once for the requests that ask at the same time; a request that
// ends (cancelled, past its deadline) stops waiting for it, and the run goes
// on to fill the cache.
func (r *resolver) runPAC(ctx context.Context, pacURL string, u *url.URL) (string, error) {
	target := pacTarget(u)
	key := pacURL + "\x00" + target.String()
	now := r.now()
	r.mu.Lock()
	if a, ok := r.pacs[key]; ok && (a.err == nil && now.Sub(a.at) < pacFor || a.err != nil && now.Sub(a.at) < pacErrFor) {
		r.mu.Unlock()
		return a.list, a.err
	}
	run, ok := r.running[key]
	if !ok {
		run = &pacRun{done: make(chan struct{})}
		if r.running == nil {
			r.running = map[string]*pacRun{}
		}
		r.running[key] = run
		go func() {
			list, err := r.pac(pacURL, target)
			r.mu.Lock()
			run.list, run.err = list, err
			r.keep(key, pacAnswer{list: list, err: err, at: now})
			delete(r.running, key)
			r.mu.Unlock()
			close(run.done)
		}()
	}
	r.mu.Unlock()
	select {
	case <-run.done:
		return run.list, run.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// keep puts an answer in the cache, which holds pacKept at most: when it is
// full the stale answers go, and if none is stale, all of them. r.mu is held.
func (r *resolver) keep(key string, a pacAnswer) {
	if r.pacs == nil {
		r.pacs = map[string]pacAnswer{}
	}
	if _, ok := r.pacs[key]; !ok && len(r.pacs) >= pacKept {
		for k, old := range r.pacs {
			if a.at.Sub(old.at) >= pacFor || old.err != nil && a.at.Sub(old.at) >= pacErrFor {
				delete(r.pacs, k)
			}
		}
		if len(r.pacs) >= pacKept {
			clear(r.pacs)
		}
	}
	r.pacs[key] = a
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
