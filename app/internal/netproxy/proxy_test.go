package netproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func req(t *testing.T, s string) *http.Request {
	t.Helper()
	r, err := http.NewRequest(http.MethodGet, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func str(u *url.URL) string {
	if u == nil {
		return "DIRECT"
	}
	return u.String()
}

func TestParseServer(t *testing.T) {
	for _, c := range []struct{ list, scheme, want string }{
		{"127.0.0.1:7890", "https", "http://127.0.0.1:7890"},
		{"127.0.0.1:7890", "http", "http://127.0.0.1:7890"},
		{"http://proxy.lan:8080", "https", "http://proxy.lan:8080"},
		{"http=a:1;https=b:2;socks=c:3", "https", "http://b:2"},
		{"http=a:1;https=b:2;socks=c:3", "http", "http://a:1"},
		{"http=a:1;socks=c:3", "https", "socks4://c:3"},
		{"http=a:1", "https", "DIRECT"},
		{"HTTPS=b:2", "https", "http://b:2"},
		{"10.0.0.1:3128; 10.0.0.2:3128", "https", "http://10.0.0.1:3128"}, // a script's list: the first
		{"", "https", "DIRECT"},
	} {
		if got := str(parseServer(c.list, c.scheme)); got != c.want {
			t.Errorf("parseServer(%q, %q) = %s, want %s", c.list, c.scheme, got, c.want)
		}
	}
}

func TestBypassed(t *testing.T) {
	list := "localhost;127.*;10.*;*.corp.example.com;intranet;<local>;api.test:8443;<-loopback>;[fd00::1]:8443;[fd00::2];fd00::3;http://plain.example.com;HTTPS://secure.example.com:8443"
	for _, c := range []struct {
		u    string
		want bool
	}{
		{"https://github.com/", false},
		{"https://10.1.2.3/", true},
		{"http://plain.example.com/", true},        // the rule's scheme
		{"https://plain.example.com/", false},      // another scheme
		{"https://secure.example.com:8443/", true}, // scheme, host and port
		{"http://secure.example.com:8443/", false}, // another scheme
		{"https://[fd00::1]:8443/", true},          // IPv6 with its port
		{"https://[fd00::1]/", false},              // another port
		{"http://[fd00::1]:8443/", true},           // the port given
		{"https://[FD00::2]:9/", true},             // IPv6 in brackets, any port
		{"https://[fd00::3]/", true},               // IPv6 bare
		{"https://[fd00::4]:8443/", false},         // another address
		{"https://build.corp.example.com/x", true},
		{"https://corp.example.com/", false},
		{"http://intranet/", true},
		{"http://nas/", true},                   // <local>: no dot
		{"http://[2001:db8::1]/", false},        // an address is not a local name
		{"https://api.test:8443/", true},        // the pattern's port
		{"https://api.test/", false},            // another port
		{"https://GitHub.COM/", false},          // case
		{"https://WWW.Corp.Example.com/", true}, // case
	} {
		u, _ := url.Parse(c.u)
		if got := bypassed(list, u); got != c.want {
			t.Errorf("bypassed(%s) = %v, want %v", c.u, got, c.want)
		}
	}
	u, _ := url.Parse("http://nas/")
	if bypassed("", u) || bypassed("*.lan", u) {
		t.Fatal("bypassed without a pattern for it")
	}
}

type fake struct {
	set      settings
	reads    int
	pacCalls int
	pacList  string
	pacErr   error
	env      bool
	now      time.Time
}

func (f *fake) resolver() *resolver {
	return &resolver{
		envSet: func() bool { return f.env },
		env:    func(*http.Request) (*url.URL, error) { return url.Parse("http://from-env:1") },
		system: func() settings { f.reads++; return f.set },
		pac: func(string, *url.URL) (string, error) {
			f.pacCalls++
			return f.pacList, f.pacErr
		},
		now: func() time.Time { return f.now },
	}
}

func TestOrder(t *testing.T) {
	f := &fake{set: settings{Server: "127.0.0.1:7890", Bypass: "*.lan"}, now: time.Unix(1, 0)}
	r := f.resolver()
	got := func(s string) string {
		u, err := r.proxy(req(t, s))
		if err != nil {
			t.Fatal(err)
		}
		return str(u)
	}
	if g := got("https://github.com/x"); g != "http://127.0.0.1:7890" {
		t.Fatalf("fixed proxy: %s", g)
	}
	if g := got("https://nas.lan/"); g != "DIRECT" {
		t.Fatalf("bypass: %s", g)
	}
	for _, s := range []string{"http://127.0.0.1:8080/m.json", "http://localhost/", "http://[::1]:9/"} {
		if g := got(s); g != "DIRECT" {
			t.Fatalf("loopback %s: %s", s, g)
		}
	}
	f.env = true
	if g := got("https://github.com/"); g != "http://from-env:1" {
		t.Fatalf("the environment wins: %s", g)
	}
	if g := got("http://127.0.0.1/"); g != "DIRECT" {
		t.Fatalf("loopback, environment set: %s", g)
	}
	f.env = false

	// A script: its answer, before the fixed proxy.
	f.set.PAC, f.pacList = "http://pac.lan/proxy.pac", "10.0.0.9:3128"
	f.now = f.now.Add(settingsFor)
	if g := got("https://github.com/"); g != "http://10.0.0.9:3128" {
		t.Fatalf("pac: %s", g)
	}
	f.pacList = ""
	f.now = f.now.Add(pacFor)
	if g := got("https://github.com/"); g != "DIRECT" {
		t.Fatalf("pac DIRECT: %s", g)
	}
	// The script fails: the fixed proxy.
	f.pacErr = errors.New("no script")
	f.now = f.now.Add(pacFor)
	if g := got("https://github.com/"); g != "http://127.0.0.1:7890" {
		t.Fatalf("pac failing: %s", g)
	}
}

func TestCaches(t *testing.T) {
	f := &fake{set: settings{Server: "p:1", PAC: "http://pac/"}, pacList: "q:2", now: time.Unix(1, 0)}
	r := f.resolver()
	for range 5 {
		if _, err := r.proxy(req(t, "https://github.com/a")); err != nil {
			t.Fatal(err)
		}
	}
	if f.reads != 1 || f.pacCalls != 1 {
		t.Fatalf("reads=%d pac=%d", f.reads, f.pacCalls)
	}
	// Another host asks the script again; the settings are read again in time.
	_, _ = r.proxy(req(t, "https://objects.githubusercontent.com/b"))
	f.now = f.now.Add(settingsFor)
	_, _ = r.proxy(req(t, "https://github.com/a"))
	if f.reads != 2 || f.pacCalls != 2 {
		t.Fatalf("reads=%d pac=%d", f.reads, f.pacCalls)
	}
	// A proxy tool switched off: the next read has no proxy.
	f.set = settings{}
	f.now = f.now.Add(settingsFor)
	if u, _ := r.proxy(req(t, "https://github.com/a")); u != nil {
		t.Fatalf("still %s", u)
	}
	// A failure is asked again sooner than an answer.
	f2 := &fake{set: settings{PAC: "http://pac/"}, pacErr: errors.New("x"), now: time.Unix(1, 0)}
	r2 := f2.resolver()
	_, _ = r2.proxy(req(t, "https://github.com/"))
	f2.now = f2.now.Add(pacErrFor)
	_, _ = r2.proxy(req(t, "https://github.com/"))
	if f2.pacCalls != 2 {
		t.Fatalf("pac calls after a failure: %d", f2.pacCalls)
	}
}

func TestTransportUsesFunc(t *testing.T) {
	if Transport().Proxy == nil {
		t.Fatal("no proxy func")
	}
	// The system's settings, whatever they are on this machine, are read
	// without failing.
	_ = systemSettings()
}

func TestPACTarget(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"https://user:pw@sync.test/sync/blob/ab?x=1#f", "https://sync.test/"},
		{"https://sync.test:8443", "https://sync.test:8443/"},
		{"http://user:pw@nas.lan/sync/a%2Fb?x=1#f", "http://nas.lan/sync/a%2Fb?x=1"},
		{"http://nas.lan", "http://nas.lan/"},
	} {
		u, _ := url.Parse(c.in)
		if got := pacTarget(u).String(); got != c.want {
			t.Errorf("pacTarget(%s) = %s, want %s", c.in, got, c.want)
		}
	}
	// What the script is asked about, and what is cached apart.
	var asked []string
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac: func(_ string, u *url.URL) (string, error) {
			asked = append(asked, u.String())
			if strings.HasPrefix(u.Path, "/sync/") {
				return "10.0.0.1:1", nil
			}
			return "", nil
		},
		now: func() time.Time { return time.Unix(1, 0) },
	}
	for _, s := range []string{"http://nas.lan/sync/a", "http://nas.lan/other", "http://nas.lan/sync/a", "https://sync.test/a", "https://sync.test/b"} {
		_, _ = r.proxy(req(t, s))
	}
	if u, _ := r.proxy(req(t, "http://nas.lan/sync/a")); str(u) != "http://10.0.0.1:1" {
		t.Fatalf("by path: %s", str(u))
	}
	if u, _ := r.proxy(req(t, "http://nas.lan/other")); u != nil {
		t.Fatalf("other path: %s", str(u))
	}
	if want := []string{"http://nas.lan/sync/a", "http://nas.lan/other", "https://sync.test/"}; strings.Join(asked, " ") != strings.Join(want, " ") {
		t.Fatalf("asked %v, want %v", asked, want)
	}
}

// A request that ends stops waiting for a script that does not answer; the
// script runs once for everyone, and its answer is kept.
func TestPACCancel(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/", Server: "fixed:1"} },
		pac: func(string, *url.URL) (string, error) {
			calls.Add(1)
			<-release
			return "10.0.0.1:1", nil
		},
		now: func() time.Time { return time.Unix(1, 0) },
	}
	ctx, cancel := context.WithCancel(context.Background())
	waiting := make(chan error, 2)
	for range 2 {
		go func() {
			r2, _ := http.NewRequestWithContext(ctx, "GET", "https://sync.test/a", nil)
			_, err := r.proxy(r2)
			waiting <- err
		}()
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	for range 2 {
		select {
		case err := <-waiting:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting for the script after the request ended")
		}
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		u, err := r.proxy(req(t, "https://sync.test/b"))
		if err != nil {
			t.Fatal(err)
		}
		if str(u) == "http://10.0.0.1:1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run's answer: %s", str(u))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("script ran %d times", n)
	}
}

func TestPACCacheBounded(t *testing.T) {
	now := time.Unix(1, 0)
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac:    func(string, *url.URL) (string, error) { return "", nil },
		now:    func() time.Time { return now },
	}
	for i := range 3 * pacKept {
		_, _ = r.proxy(req(t, "http://nas.lan/blob/"+strconv.Itoa(i)))
		if i == pacKept {
			now = now.Add(pacFor)
		}
	}
	if n := len(r.pacs); n > pacKept {
		t.Fatalf("%d answers kept", n)
	}
}

// NO_PROXY counts set alone too: the hosts it names go direct, past the
// system's proxy and script.
func TestNoProxyAlone(t *testing.T) {
	f := &fake{set: settings{Server: "127.0.0.1:7890", PAC: "http://pac/"}, pacList: "10.0.0.9:3128", now: time.Unix(1, 0)}
	r := f.resolver()
	r.noProxy = func() string { return "sync.corp.example,.lan" }
	for _, s := range []string{"https://sync.corp.example/sync", "http://nas.lan/", "https://a.nas.lan/"} {
		if u, err := r.proxy(req(t, s)); err != nil || u != nil {
			t.Fatalf("%s: %s %v", s, str(u), err)
		}
	}
	if f.pacCalls != 0 {
		t.Fatalf("the script was asked about an excluded host")
	}
	if u, _ := r.proxy(req(t, "https://github.com/")); str(u) != "http://10.0.0.9:3128" {
		t.Fatalf("not excluded: %s", str(u))
	}
}

// A script's proxy that cannot be reached: the request goes again through
// the next of its list, with its body; the connection is kept under the proxy
// it is to, and the proxy that failed is passed over for a while.
func TestPACFailover(t *testing.T) {
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	a := dead.Addr().String()
	dead.Close()
	var hits atomic.Int32
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "via b %s %s", r.URL, body)
	}))
	defer b.Close()
	bAddr := strings.TrimPrefix(b.URL, "http://")
	now := time.Unix(1, 0)
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac: func(_ string, u *url.URL) (string, error) {
			if u.Path == "/only-a" {
				return a, nil
			}
			return a + "; " + bAddr, nil
		},
		now: func() time.Time { return now },
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = r.proxyFunc
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: &failover{base: tr, r: r}}

	resp, err := c.Post("http://sync.test/both", "text/plain", strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("no failover: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "via b http://sync.test/both hello" {
		t.Fatalf("got %q", got)
	}
	// A request the script sends through a alone is not given b's connection.
	if resp, err := c.Get("http://sync.test/only-a"); err == nil {
		resp.Body.Close()
		t.Fatalf("went through b: %s", resp.Status)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("b served %d", n)
	}
	// Passed over now: b first; a again later.
	if p, _ := r.proxy(req(t, "http://sync.test/both")); p == nil || p.Host != bAddr {
		t.Fatalf("after the failure: %s", str(p))
	}
	now = now.Add(badFor)
	if p, _ := r.proxy(req(t, "http://sync.test/both")); p == nil || p.Host != a {
		t.Fatalf("tried again later: %s", str(p))
	}
	// A body that cannot be sent again stops at the first proxy.
	rq, _ := http.NewRequest(http.MethodPost, "http://sync.test/both", io.NopCloser(strings.NewReader("x")))
	if resp, err := c.Do(rq); err == nil {
		resp.Body.Close()
		t.Fatal("a body that cannot be replayed was sent again")
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("b served %d", n)
	}
}

// Each request tries the list its own script answer gave.
func TestPACFailoverPerRequest(t *testing.T) {
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	a := dead.Addr().String()
	dead.Close()
	serve := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, name) }))
	}
	b, cc := serve("b"), serve("c")
	defer b.Close()
	defer cc.Close()
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac: func(_ string, u *url.URL) (string, error) {
			if u.Path == "/to-b" {
				return a + ";" + strings.TrimPrefix(b.URL, "http://"), nil
			}
			return a + ";" + strings.TrimPrefix(cc.URL, "http://"), nil
		},
		now: func() time.Time { return time.Unix(1, 0) },
	}
	// Both answers are had first, as two requests at once would.
	_, _ = r.choices(req(t, "http://sync.test/to-c"))
	_, _ = r.choices(req(t, "http://sync.test/to-b"))
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = r.proxyFunc
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: &failover{base: tr, r: r}}
	for path, want := range map[string]string{"/to-c": "c", "/to-b": "b"} {
		resp, err := c.Get("http://sync.test" + path)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(got) != want {
			t.Fatalf("%s went through %s", path, got)
		}
	}
}

// connectProxy is an HTTP proxy that tunnels every CONNECT to target.
func connectProxy(t *testing.T, target string, hits *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
			return
		}
		hits.Add(1)
		up, err := net.Dial("tcp", target)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			up.Close()
			return
		}
		io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() { io.Copy(up, conn); up.Close() }()
		io.Copy(conn, up)
		conn.Close()
	}))
}

// An https request whose first proxy refuses the tunnel (502) or drops it
// goes through the next; the origin sees the request once.
func TestPACFailoverConnect(t *testing.T) {
	var served atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "origin %s", body)
	}))
	defer origin.Close()
	refuses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no route", http.StatusBadGateway)
	}))
	defer refuses.Close()
	drops := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
	}))
	defer drops.Close()
	var tunnels atomic.Int32
	good := connectProxy(t, strings.TrimPrefix(origin.URL, "https://"), &tunnels)
	defer good.Close()
	host := func(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "http://") }

	for _, first := range []*httptest.Server{refuses, drops} {
		r := &resolver{
			envSet: func() bool { return false },
			system: func() settings { return settings{PAC: "http://pac/"} },
			pac:    func(string, *url.URL) (string, error) { return host(first) + ";" + host(good), nil },
			now:    func() time.Time { return time.Unix(1, 0) },
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = r.proxyFunc
		tr.TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		tr.TLSClientConfig.ServerName = "example.com"
		c := &http.Client{Transport: &failover{base: tr, r: r}}
		served.Store(0)
		resp, err := c.Post("https://sync.test/upload", "text/plain", strings.NewReader("data"))
		if err != nil {
			t.Fatalf("first %s: %v", first.URL, err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		tr.CloseIdleConnections()
		if string(got) != "origin data" || served.Load() != 1 {
			t.Fatalf("first %s: %q, served %d", first.URL, got, served.Load())
		}
		if p, _ := r.proxy(req(t, "https://sync.test/")); p == nil || p.Host != host(good) {
			t.Fatalf("first %s still first: %s", first.URL, str(p))
		}
	}
}

// A script's DIRECT after a proxy that gives no connection: the request goes
// direct; DIRECT alone, or first, is no proxy.
func TestPACDirectFallback(t *testing.T) {
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	a := dead.Addr().String()
	dead.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "direct") }))
	defer origin.Close()
	list := a + "; DIRECT"
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac:    func(string, *url.URL) (string, error) { return list, nil },
		now:    func() time.Time { return time.Unix(1, 0) },
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = r.proxyFunc
	defer tr.CloseIdleConnections()
	// The origin is on this machine: the request names it by another name,
	// which only a direct dial is told the address of.
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "origin.test:80" {
			addr = strings.TrimPrefix(origin.URL, "http://")
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	c := &http.Client{Transport: &failover{base: tr, r: r}}
	resp, err := c.Get("http://origin.test/")
	if err != nil {
		t.Fatalf("no direct fallback: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "direct" {
		t.Fatalf("got %q", got)
	}
	// The proxy failed: DIRECT comes first now, which is no proxy.
	if p, err := r.proxy(req(t, "http://origin.test/")); p != nil || err != nil {
		t.Fatalf("after the failure: %s %v", str(p), err)
	}
	for _, l := range []string{"DIRECT", "direct; " + a} {
		list = l
		if c := r.order(l, "http"); len(c) == 0 || c[0] != direct {
			t.Fatalf("%q: %v", l, c)
		}
	}
}

// A script's first proxy that takes the connection attempt and never answers
// (packets dropped): the try gives up after connectFor, the request goes
// through the next proxy, and the first is passed over from then on.
func TestPACFailoverStalledDial(t *testing.T) {
	old := connectFor
	connectFor = 200 * time.Millisecond
	defer func() { connectFor = old }()
	stalled := "10.255.255.1:3128"
	release := make(chan struct{})
	defer close(release)
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "via b") }))
	defer b.Close()
	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac: func(string, *url.URL) (string, error) {
			return stalled + ";" + strings.TrimPrefix(b.URL, "http://"), nil
		},
		now: func() time.Time { return time.Unix(1, 0) },
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = r.proxyFunc
	base := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == stalled {
			<-release // the transport dials apart from the request: only the test ends this
			return nil, errors.New("dropped")
		}
		return base(ctx, network, addr)
	}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: &failover{base: tr, r: r}}
	start := time.Now()
	resp, err := c.Get("http://sync.test/a")
	if err != nil {
		t.Fatalf("no failover from a stalled proxy: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "via b" || time.Since(start) > 5*time.Second {
		t.Fatalf("got %q after %s", got, time.Since(start))
	}
	if p, _ := r.proxy(req(t, "http://sync.test/a")); p == nil || p.Host != strings.TrimPrefix(b.URL, "http://") {
		t.Fatalf("the stalled proxy is still first: %s", str(p))
	}
	// The response's body is read after the try's timer would have fired.
	time.Sleep(2 * connectFor)
	resp, err = c.Get("http://sync.test/b")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * connectFor)
	if got, err := io.ReadAll(resp.Body); err != nil || string(got) != "via b" {
		t.Fatalf("body after the timer: %q %v", got, err)
	}
	resp.Body.Close()
}
