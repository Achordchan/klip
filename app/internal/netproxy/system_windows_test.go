package netproxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// A real script, run by WinHTTP: what it names for a host is what is used,
// DIRECT included, in its order.
func TestSystemPAC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		w.Write([]byte(`function FindProxyForURL(url, host) {
	if (host == "direct.test") return "DIRECT";
	return "PROXY 10.1.2.3:8080; DIRECT";
}`))
	}))
	defer srv.Close()
	r := &resolver{now: time.Now}
	ways := func(list string) string {
		var s []string
		for _, p := range r.order(list, "https") {
			s = append(s, str(p))
		}
		return strings.Join(s, " ")
	}
	u, _ := url.Parse("https://github.com/Achordchan/klip")
	list, err := systemPAC(srv.URL+"/proxy.pac", u)
	if err != nil {
		t.Fatal(err)
	}
	if got := ways(list); got != "http://10.1.2.3:8080 direct:" {
		t.Fatalf("list %q gives %s", list, got)
	}
	d, _ := url.Parse("https://direct.test/")
	if list, err := systemPAC(srv.URL+"/proxy.pac", d); err != nil || list != "" {
		t.Fatalf("DIRECT: %q %v", list, err)
	}
	// The older call stops at DIRECT.
	if list, err := systemPACOld(srv.URL+"/proxy.pac", u); err != nil || ways(list) != "http://10.1.2.3:8080" {
		t.Fatalf("older call: %q %v", list, err)
	}
	if list, err := systemPACOld(srv.URL+"/proxy.pac", d); err != nil || list != "" {
		t.Fatalf("older call, DIRECT: %q %v", list, err)
	}
	// Many at once: each gets its own answer.
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			host, want := "github.com", "http://10.1.2.3:8080;DIRECT"
			if i%2 == 1 {
				host, want = "direct.test", ""
			}
			v, _ := url.Parse("https://" + host + "/")
			if list, err := systemPAC(srv.URL+"/proxy.pac", v); err != nil || list != want {
				errs <- fmt.Errorf("%s: %q %v", host, list, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// A script's server that asks for a sign-in gets no credentials of the user:
// the script is not had, and nothing was sent but the plain request.
func TestSystemPACNoAutoLogon(t *testing.T) {
	var mu sync.Mutex
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Add("WWW-Authenticate", "Negotiate")
		w.Header().Add("WWW-Authenticate", "NTLM")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	u, _ := url.Parse("https://github.com/")
	if list, err := systemPAC(srv.URL+"/proxy.pac", u); err == nil {
		t.Fatalf("a script behind a sign-in was had: %q", list)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, a := range auth {
		if a != "" {
			t.Fatalf("credentials sent: %q", a)
		}
	}
}
