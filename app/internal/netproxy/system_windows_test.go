package netproxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A real script, run by WinHTTP: what it names for a host is what Func uses.
func TestSystemPAC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		w.Write([]byte(`function FindProxyForURL(url, host) {
	if (host == "direct.test") return "DIRECT";
	return "PROXY 10.1.2.3:8080; DIRECT";
}`))
	}))
	defer srv.Close()
	u, _ := url.Parse("https://github.com/Achordchan/klip")
	list, err := systemPAC(srv.URL+"/proxy.pac", u)
	if err != nil {
		t.Fatal(err)
	}
	if got := str(parseServer(list, "https")); got != "http://10.1.2.3:8080" {
		t.Fatalf("list %q gives %s", list, got)
	}
	d, _ := url.Parse("https://direct.test/")
	if list, err := systemPAC(srv.URL+"/proxy.pac", d); err != nil || list != "" {
		t.Fatalf("DIRECT: %q %v", list, err)
	}
}
