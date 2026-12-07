package netproxy

import (
	"bufio"
	"context"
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

// socks4Server speaks SOCKS4 only: anything else is dropped. It grants
// (or, with refuse, rejects) each request and relays to the address asked.
func socks4Server(t *testing.T, refuse bool, asked *atomic.Value) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				head := make([]byte, 8)
				if _, err := io.ReadFull(r, head); err != nil || head[0] != 4 || head[1] != 1 {
					return // a SOCKS5 greeting (5, n, methods...) ends here
				}
				if id, err := r.ReadString(0); err != nil || id != "\x00" {
					return
				}
				dst := net.JoinHostPort(net.IP(head[4:8]).String(), strconv.Itoa(int(head[2])<<8|int(head[3])))
				asked.Store(dst)
				if refuse {
					c.Write([]byte{0, 91, 0, 0, 0, 0, 0, 0})
					return
				}
				up, err := net.Dial("tcp", dst)
				if err != nil {
					c.Write([]byte{0, 91, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				c.Write([]byte{0, 90, 0, 0, 0, 0, 0, 0})
				go io.Copy(up, r)
				io.Copy(c, up)
			}()
		}
	}()
	return ln
}

// The system's socks= proxy is spoken to as SOCKS4, which a SOCKS4-only
// server takes; the name is resolved here.
func TestSystemSOCKSIsSOCKS4(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "origin "+r.URL.Path) }))
	defer origin.Close()
	_, originPort, _ := net.SplitHostPort(strings.TrimPrefix(origin.URL, "http://"))
	var asked atomic.Value
	ln := socks4Server(t, false, &asked)
	defer ln.Close()
	old := lookupIP4
	lookupIP4 = func(_ context.Context, host string) ([]net.IP, error) {
		if host == "origin.test" {
			return []net.IP{net.ParseIP("::1"), net.ParseIP("127.0.0.1")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	defer func() { lookupIP4 = old }()

	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{Server: "http=127.0.0.9:1;socks=" + ln.Addr().String()} },
		now:    func() time.Time { return time.Unix(1, 0) },
	}
	if p, _ := r.proxy(req(t, "https://origin.test/")); p == nil || p.Scheme != "socks4" {
		t.Fatalf("socks= is %s", str(p))
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = r.proxyFunc
	f := &failover{base: tr, r: r}
	defer func() {
		for _, t := range f.socks4 {
			t.CloseIdleConnections()
		}
	}()
	c := &http.Client{Transport: f}
	// Without a proxy of its own for http, the request goes through socks=.
	r.system = func() settings { return settings{Server: "socks=" + ln.Addr().String()} }
	r.readAt = time.Time{}
	resp, err := c.Get("http://origin.test:" + originPort + "/x")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "origin /x" || asked.Load() != "127.0.0.1:"+originPort {
		t.Fatalf("got %q, asked %v", got, asked.Load())
	}
}

func TestSOCKS4Refused(t *testing.T) {
	var asked atomic.Value
	ln := socks4Server(t, true, &asked)
	defer ln.Close()
	dial := socks4Dial(ln.Addr().String(), (&net.Dialer{}).DialContext)
	if _, err := dial(context.Background(), "tcp", "127.0.0.1:80"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("refused: %v", err)
	}
	if _, err := dial(context.Background(), "tcp", "[::1]:80"); err == nil {
		t.Fatal("an IPv6 address through SOCKS4")
	}
	// A proxy that does not answer: the request's end ends the wait.
	quiet, _ := net.Listen("tcp", "127.0.0.1:0")
	defer quiet.Close()
	go func() {
		for {
			c, err := quiet.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := socks4Dial(quiet.Addr().String(), (&net.Dialer{}).DialContext)(ctx, "tcp", "127.0.0.1:80"); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("quiet proxy: %v after %s", err, time.Since(start))
	}
}

// A SOCKS4 proxy that takes the connection and never answers, through the
// real transport: the handshake gives up on its own, the connection is
// closed, and the request goes on to the script's next way.
func TestSOCKS4SilentProxyThroughTransport(t *testing.T) {
	old := socks4Handshake
	socks4Handshake = 200 * time.Millisecond
	defer func() { socks4Handshake = old }()
	oldLookup := lookupIP4
	lookupIP4 = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("127.0.0.1")}, nil }
	defer func() { lookupIP4 = oldLookup }()

	silent, _ := net.Listen("tcp", "127.0.0.1:0")
	defer silent.Close()
	closed := make(chan struct{}, 4)
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			go func() {
				io.Copy(io.Discard, c) // until the dialer gives up and closes
				c.Close()
				closed <- struct{}{}
			}()
		}
	}()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "origin") }))
	defer origin.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(origin.URL, "http://"))
	var asked atomic.Value
	good := socks4Server(t, false, &asked)
	defer good.Close()

	r := &resolver{
		envSet: func() bool { return false },
		system: func() settings { return settings{PAC: "http://pac/"} },
		pac: func(string, *url.URL) (string, error) {
			return "socks4://" + silent.Addr().String() + ";socks4://" + good.Addr().String(), nil
		},
		now: func() time.Time { return time.Unix(1, 0) },
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = r.proxyFunc
	f := &failover{base: tr, r: r}
	defer func() {
		for _, t := range f.socks4 {
			t.CloseIdleConnections()
		}
	}()
	start := time.Now()
	resp, err := (&http.Client{Transport: f}).Get("http://origin.test:" + port + "/")
	if err != nil {
		t.Fatalf("after a silent proxy: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "origin" || time.Since(start) > 5*time.Second {
		t.Fatalf("got %q after %s", got, time.Since(start))
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection to the silent proxy was left open")
	}
}
