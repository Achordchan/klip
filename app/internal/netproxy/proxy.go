// Package netproxy picks the proxy of a request as the system has it. Go
// reads only the environment (HTTP_PROXY and the like); on Windows the proxy
// a VPN or a proxy tool sets is the system's (Internet Options, WinINet), so a
// request of Klip went straight past it and timed out where the direct way
// is blocked.
//
// The order: a proxy set in the environment wins, as for any Go program, and
// so does its NO_PROXY, set alone too; then the system's automatic
// configuration script (PAC), then its fixed proxy with its bypass list. "Automatically detect settings" (WPAD) is not followed: it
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

	"golang.org/x/net/http/httpproxy"
)

// Func is the Proxy of an http.Transport: the proxy for req, nil for none.
func Func(req *http.Request) (*url.URL, error) { return std.proxy(req) }

// Transport is http.DefaultTransport with Func as its proxy, and a dialer that
// goes on to the script's next proxy when the one it named cannot be reached.
func Transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = Func
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	t.DialContext = std.dial(d.DialContext)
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
	badFor      = 2 * time.Minute  // a script's proxy that could not be reached is passed over this long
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
	envSet  func() bool
	env     func(*http.Request) (*url.URL, error)
	noProxy func() string // the environment's NO_PROXY
	system  func() settings
	// pac runs the script at pacURL for u: the proxies it names ("host:port;
	// host2:port"), or "" to go direct.
	pac func(pacURL string, u *url.URL) (string, error)
	now func() time.Time

	mu      sync.Mutex
	set     settings
	readAt  time.Time
	pacs    map[string]pacAnswer
	running map[string]*pacRun
	// The proxies a script named, by address ("host:port"): the ones after
	// each in its list, and until when one that could not be reached is
	// passed over.
	after map[string][]string
	bad   map[string]time.Time
}

var std = &resolver{envSet: envSet, env: http.ProxyFromEnvironment, noProxy: noProxy, system: systemSettings, pac: systemPAC, now: time.Now}

// envSet says whether the environment names a proxy.
func envSet() bool {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// noProxy is the environment's NO_PROXY.
func noProxy() string {
	if v := os.Getenv("NO_PROXY"); v != "" {
		return v
	}
	return os.Getenv("no_proxy")
}

// excluded says whether NO_PROXY (list) sends u direct, as Go reads it.
func excluded(list string, u *url.URL) bool {
	if list == "" || u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	c := httpproxy.Config{HTTPProxy: "http://proxy.invalid", HTTPSProxy: "http://proxy.invalid", NoProxy: list}
	p, err := c.ProxyFunc()(u)
	return err == nil && p == nil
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
	if r.noProxy != nil && excluded(r.noProxy(), u) {
		return nil, nil
	}
	s := r.settings()
	if s.PAC != "" && r.pac != nil {
		list, err := r.runPAC(req.Context(), s.PAC, u)
		if err == nil {
			if list == "" {
				return nil, nil
			}
			return r.pick(list, u.Scheme), nil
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

// pick is the proxy of a script's list ("host:port;host2:port", in order of
// preference) to use: the first that has not lately failed to be reached, or
// the first of all when each has. The list is kept, so that dial can go on to
// the next when this one cannot be reached.
func (r *resolver) pick(list, scheme string) *url.URL {
	if strings.Contains(list, "=") {
		return parseServer(list, scheme)
	}
	var all []*url.URL
	for _, e := range strings.FieldsFunc(list, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' }) {
		if p := proxyURL(e, "http"); p != nil {
			all = append(all, p)
		}
	}
	if len(all) == 0 {
		return nil
	}
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.after == nil {
		r.after = map[string][]string{}
	}
	addrs := make([]string, len(all))
	for i, p := range all {
		addrs[i] = proxyAddr(p)
	}
	for i := range addrs {
		r.after[addrs[i]] = addrs[i+1:]
	}
	for i, a := range addrs {
		if !now.Before(r.bad[a]) {
			return all[i]
		}
	}
	return all[0]
}

// proxyAddr is the address the transport dials for proxy p.
func proxyAddr(p *url.URL) string {
	port := p.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080"}[p.Scheme]
	}
	return net.JoinHostPort(p.Hostname(), port)
}

// dial wraps the transport's dialer: when a proxy a script named cannot be
// reached, it is passed over for a while and the next ones of its list are
// tried in its place, so the request goes on through a working one. A
// script's proxies are all HTTP proxies (WinHTTP keeps no other kind), so
// any of them takes the same exchange.
func (r *resolver) dial(base func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := base(ctx, network, addr)
		if err == nil || ctx.Err() != nil {
			return c, err
		}
		for _, next := range r.failed(addr) {
			if c2, err2 := base(ctx, network, next); err2 == nil {
				return c2, nil
			} else if ctx.Err() != nil {
				return nil, err2
			}
			r.failed(next)
		}
		return c, err
	}
}

// failed notes that addr could not be reached, if it is a script's proxy,
// and gives the ones after it in its list that have not failed lately.
func (r *resolver) failed(addr string) []string {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	after, ok := r.after[addr]
	if !ok {
		return nil
	}
	if r.bad == nil {
		r.bad = map[string]time.Time{}
	}
	r.bad[addr] = now.Add(badFor)
	var next []string
	for _, a := range after {
		if !now.Before(r.bad[a]) {
			next = append(next, a)
		}
	}
	return next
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
