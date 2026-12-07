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
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// Func is the Proxy of an http.Transport: the proxy for req, nil for none.
func Func(req *http.Request) (*url.URL, error) { return std.proxyFunc(req) }

// Transport is http.DefaultTransport with Func as its proxy.
func Transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = Func
	return t
}

// RoundTripper is t (a Transport) that, when the script names several ways
// (proxies, DIRECT) and the one it chose gives no connection (the proxy cannot
// be reached, or refuses or drops the tunnel), sends the request again the
// next way. Nothing of the request has left by then. Each try is the
// transport's own request through that proxy, so its connections are kept
// under the proxy they are to.
//
// A SOCKS proxy of the system's (socks=, a script's SOCKS) is SOCKS4, as
// WinINet speaks it; Go's transport knows only SOCKS5, so a request through
// one goes by a transport of its own that dials through it (socks4.go).
// The callers use this, not Func alone.
func RoundTripper(t *http.Transport) http.RoundTripper { return &failover{base: t, r: std} }

// chosenKey is the context key of the proxy a try goes through.
type chosenKey struct{}

// direct is the choice of no proxy: a script's DIRECT.
var direct = &url.URL{Scheme: "direct"}

type failover struct {
	base *http.Transport
	r    *resolver

	mu     sync.Mutex
	socks4 map[string]*http.Transport // by the proxy's address
}

// transportFor is the transport a try through p goes by: base, or for a
// SOCKS4 proxy the one that dials through it, its connections its own.
func (f *failover) transportFor(p *url.URL) http.RoundTripper {
	if p.Scheme != "socks4" {
		return f.base
	}
	addr := proxyAddr(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.socks4[addr]; ok {
		return t
	}
	dial := f.base.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t := f.base.Clone()
	t.Proxy = nil
	t.DialContext = socks4Dial(addr, dial)
	if f.socks4 == nil {
		f.socks4 = map[string]*http.Transport{}
	}
	f.socks4[addr] = t
	return t
}

func (f *failover) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, ok := req.Context().Value(chosenKey{}).(*url.URL); ok {
		return f.base.RoundTrip(req)
	}
	choices, err := f.r.choices(req)
	if err != nil || len(choices) == 0 || len(choices) == 1 && choices[0].Scheme != "socks4" {
		return f.base.RoundTrip(req)
	}
	var last error
	for i, p := range choices {
		try := req.Clone(context.WithValue(req.Context(), chosenKey{}, p))
		if i > 0 && req.Body != nil && req.Body != http.NoBody {
			// The body went with the try before: a request that cannot make
			// it again stops here (the proxy is passed over next time).
			if req.GetBody == nil {
				return nil, last
			}
			body, err := req.GetBody()
			if err != nil {
				return nil, last
			}
			try.Body = body
		}
		// Whether the try got its connection: until it does, the request has
		// not been sent, and the next way is safe to take.
		var (
			mu       sync.Mutex
			got, cut bool
		)
		ctx, cancel := context.WithCancel(try.Context())
		if i < len(choices)-1 {
			// Another way is left: this one has connectFor to give a
			// connection, so that a proxy that drops what is sent to it does
			// not hold the request past what its caller waits.
			t := time.AfterFunc(connectFor, func() {
				mu.Lock()
				defer mu.Unlock()
				if !got {
					cut = true
					cancel()
				}
			})
			defer t.Stop()
		}
		try = try.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) {
				mu.Lock()
				got = true
				mu.Unlock()
			},
		}))
		resp, err := f.transportFor(p).RoundTrip(try)
		if err == nil {
			resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
			return resp, nil
		}
		cancel()
		mu.Lock()
		gotConn, timedOut := got, cut
		mu.Unlock()
		if timedOut {
			err = fmt.Errorf("proxy %s: no connection in %s: %w", p.Host, connectFor, err)
		}
		// A certificate the server's name does not match is the server's,
		// whichever way is taken.
		var cert *tls.CertificateVerificationError
		if gotConn || req.Context().Err() != nil || errors.As(err, &cert) {
			return nil, err
		}
		if p != direct {
			f.r.markBad(p)
		}
		last = err
	}
	return nil, last
}

// connectFor is how long a try that has another way after it waits for its
// connection (a variable for tests).
var connectFor = 10 * time.Second

// cancelOnClose ends a try's context when its response body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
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
	badFor      = 2 * time.Minute  // a script's proxy that gave no connection is passed over this long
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
	// Until when a script's proxy that could not be reached is passed over,
	// by its address ("host:port").
	bad map[string]time.Time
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

// proxyFunc is the Proxy of a transport: the proxy a try of the failover
// chose, or else the first choice.
func (r *resolver) proxyFunc(req *http.Request) (*url.URL, error) {
	if p, ok := req.Context().Value(chosenKey{}).(*url.URL); ok {
		if p == direct {
			return nil, nil
		}
		return p, nil
	}
	return r.proxy(req)
}

// proxy is the proxy for req: the first of its choices.
func (r *resolver) proxy(req *http.Request) (*url.URL, error) {
	c, err := r.choices(req)
	if err != nil || len(c) == 0 || c[0] == direct {
		return nil, err
	}
	return c[0], nil
}

// choices are the proxies req may go through, the one to try first first:
// none to go direct, one, or a script's list.
func (r *resolver) choices(req *http.Request) ([]*url.URL, error) {
	u := req.URL
	host := u.Hostname()
	if loopback(host) {
		return nil, nil
	}
	if r.envSet() {
		return one(r.env(req))
	}
	if r.noProxy != nil && excluded(r.noProxy(), u) {
		return nil, nil
	}
	s := r.settings()
	if s.PAC != "" && r.pac != nil {
		list, err := r.runPAC(req.Context(), s.PAC, u)
		if err == nil {
			return r.order(list, u.Scheme), nil
		}
		if cerr := req.Context().Err(); cerr != nil {
			return nil, cerr
		}
		// The script could not be had or run: the fixed proxy, if any.
	}
	if s.Server == "" || bypassed(s.Bypass, u) {
		return nil, nil
	}
	return one(parseServer(s.Server, u.Scheme), nil)
}

func one(p *url.URL, err error) ([]*url.URL, error) {
	if p == nil {
		return nil, err
	}
	return []*url.URL{p}, err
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

// order is a script's list ("host:port;host2:port;DIRECT", in order of
// preference, "" for DIRECT alone) as the ways to try: the ones that have not
// lately failed to give a connection first, each kind in the script's order.
// DIRECT is never passed over.
func (r *resolver) order(list, scheme string) []*url.URL {
	if strings.Contains(list, "=") {
		p, _ := one(parseServer(list, scheme), nil)
		return p
	}
	if strings.TrimSpace(list) == "" {
		return nil
	}
	var fresh, failed []*url.URL
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range strings.FieldsFunc(list, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' }) {
		p := proxyURL(e, "http")
		switch {
		case strings.EqualFold(e, "DIRECT"):
			fresh = append(fresh, direct)
		case p == nil:
		case now.Before(r.bad[proxyAddr(p)]):
			failed = append(failed, p)
		default:
			fresh = append(fresh, p)
		}
	}
	return append(fresh, failed...)
}

// markBad passes proxy p over for a while: it gave no connection.
func (r *resolver) markBad(p *url.URL) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bad == nil {
		r.bad = map[string]time.Time{}
	}
	r.bad[proxyAddr(p)] = now.Add(badFor)
}

// proxyAddr is the address of proxy p, its port filled in.
func proxyAddr(p *url.URL) string {
	port := p.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks4": "1080", "socks5": "1080"}[p.Scheme]
	}
	return net.JoinHostPort(p.Hostname(), port)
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
// socks= serves the schemes without their own (as SOCKS4, the version
// WinINet speaks). nil when the list has none for scheme.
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
		return proxyURL(socks, "socks4")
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
// port; an IPv6 address with a port in brackets), and <local> for the names
// without a dot.
func bypassed(list string, u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	for _, p := range strings.FieldsFunc(strings.ToLower(list), func(r rune) bool { return r == ';' || r == ',' || r == ' ' || r == '\t' }) {
		// A rule with a scheme ("http://host") holds for that scheme only.
		if sch, rest, ok := strings.Cut(p, "://"); ok {
			if sch != strings.ToLower(u.Scheme) {
				continue
			}
			p = rest
		}
		switch {
		case p == "<local>":
			if !strings.Contains(host, ".") && net.ParseIP(host) == nil {
				return true
			}
		case strings.HasPrefix(p, "<"):
		case strings.HasPrefix(p, "[") && strings.Contains(p, "]:"), // [fd00::1]:8443
			!strings.HasPrefix(p, "[") && strings.Count(p, ":") == 1: // host:port
			if glob(p, net.JoinHostPort(host, port)) {
				return true
			}
		case strings.HasPrefix(p, "[") && strings.HasSuffix(p, "]"): // [fd00::1]
			if glob(p[1:len(p)-1], host) {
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
