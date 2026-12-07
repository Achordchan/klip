package netproxy

import (
	"context"
	"errors"
	"net"
	"net/http"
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
		{"http=a:1;socks=c:3", "https", "socks5://c:3"},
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
	list := "localhost;127.*;10.*;*.corp.example.com;intranet;<local>;api.test:8443;<-loopback>"
	for _, c := range []struct {
		u    string
		want bool
	}{
		{"https://github.com/", false},
		{"https://10.1.2.3/", true},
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

// A script's proxy that cannot be reached: the dial goes on to the next of
// its list, which serves from then on, and the first is tried again later.
func TestPACFailover(t *testing.T) {
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	dead.Close()
	live, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	go func() {
		for {
			c, err := live.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	f := &fake{set: settings{PAC: "http://pac/"}, pacList: deadAddr + "; " + live.Addr().String(), now: time.Unix(1, 0)}
	r := f.resolver()
	first, _ := r.proxy(req(t, "https://github.com/"))
	if first == nil || first.Host != deadAddr {
		t.Fatalf("first: %s", str(first))
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	c, err := r.dial(d.DialContext)(context.Background(), "tcp", deadAddr)
	if err != nil {
		t.Fatalf("no failover: %v", err)
	}
	if c.RemoteAddr().String() != live.Addr().String() {
		t.Fatalf("dialed %s", c.RemoteAddr())
	}
	c.Close()
	if u, _ := r.proxy(req(t, "https://github.com/")); u == nil || u.Host != live.Addr().String() {
		t.Fatalf("after the failure: %s", str(u))
	}
	f.now = f.now.Add(badFor)
	if u, _ := r.proxy(req(t, "https://github.com/x")); u == nil || u.Host != deadAddr {
		t.Fatalf("tried again later: %s", str(u))
	}
	// An address no script named is dialed as it is.
	if _, err := r.dial(d.DialContext)(context.Background(), "tcp", "127.0.0.1:1"); err == nil {
		t.Fatal("a direct dial was redirected")
	}
}
