//go:build !probe_lean

package probe

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPageProxy is all a local browser can reach.
func TestPageProxy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		fmt.Fprint(w, "hello ", r.Host, " ", r.URL.RawQuery)
	}))
	defer srv.Close()
	n := &names{srv: srv.Listener.Addr().String(), hosts: map[string][]string{
		"shop.example.com": {"203.0.113.9", "203.0.113.9", "203.0.113.9", "10.0.0.5", "127.0.0.1", "169.254.169.254"},
		"cdn.example.com":  {"127.0.0.1"}, "meta.example.com": {"169.254.169.254"}, "other.example.net": {"203.0.113.10"}}}
	way, refused := pageNetFor(t, true, n, "shop.example.com", "cdn.example.com", "meta.example.com", "169.254.169.254", "192.0.2.7")
	way.open("shop.example.com")
	proxy, _ := url.Parse(way.proxy)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 10 * time.Second}
	get := func(raw string) string {
		resp, err := client.Get(raw)
		if err != nil {
			return "failed"
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return fmt.Sprint(resp.StatusCode, " ", string(b))
	}
	// tunnel is how a browser opens HTTPS and every WebSocket.
	tunnel := func(addr string) string {
		c, err := net.Dial("tcp", proxy.Host)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
		r := bufio.NewReader(c)
		line, _ := r.ReadString('\n')
		if !strings.Contains(line, " 200 ") {
			return strings.TrimSpace(line)
		}
		r.ReadString('\n')
		fmt.Fprintf(c, "GET /ws HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", addr)
		b, _ := io.ReadAll(r)
		return string(b)
	}
	if got := get("http://shop.example.com/a?b=1;c"); got != "200 hello shop.example.com b=1;c" {
		t.Fatal(got)
	}
	if got := tunnel("shop.example.com:443"); !strings.Contains(got, "hello shop.example.com:443") {
		t.Fatal(got)
	}
	// Not on the list: refused before anything is dialed, whatever asks.
	if got := get("http://other.example.net/"); !strings.HasPrefix(got, "403") {
		t.Error(got)
	}
	if got := tunnel("other.example.net:80"); !strings.Contains(got, " 403 ") {
		t.Error(got)
	}
	if got := tunnel("127.0.0.1:22"); !strings.Contains(got, " 403 ") {
		t.Error(got)
	}
	if n.mu.Lock(); slices.ContainsFunc(n.seen, func(s string) bool { return strings.HasPrefix(s, "other") }) {
		t.Error("dialed an unlisted host")
	}
	n.mu.Unlock()
	// The journey began at a public address: a listed host only the page
	// asks for may not lead inside.
	if got := tunnel("cdn.example.com:443"); !strings.Contains(got, " 502 ") {
		t.Error(got)
	}
	if got := tunnel("192.0.2.7:443"); !strings.Contains(got, "hello") {
		t.Error("an address the list names: " + got)
	}
	// A listed host whose name now leads elsewhere.
	if got := get("http://shop.example.com/"); !strings.HasPrefix(got, "200") {
		t.Error(got)
	}
	for _, to := range []string{"10.0.0.5", "127.0.0.1", "169.254.169.254"} {
		if got := tunnel("shop.example.com:80"); !strings.Contains(got, " 502 ") {
			t.Errorf("rebound to %s: %s", to, got)
		}
	}
	if got := get("http://shop.example.com/"); got != "failed" {
		t.Error(got)
	}
	for _, host := range []string{"meta.example.com", "169.254.169.254"} {
		if got := tunnel(host + ":80"); !strings.Contains(got, " 502 ") {
			t.Errorf("%s: %s", host, got)
		}
	}
	if got := refused(); !slices.Contains(got, "cdn.example.com") || !slices.Contains(got, "meta.example.com") || !slices.Contains(got, "shop.example.com") {
		t.Errorf("%q", got)
	}
	if got := way.reason("shop.example.com"); got != "the host leads to an address this check may not reach" {
		t.Error(got)
	}
	// Nothing answers once the run is over.
	way.close()
	if c, err := net.DialTimeout("tcp", proxy.Host, time.Second); err == nil {
		c.Close()
		t.Error("the proxy outlived the run")
	}
}

// TestPageProxyAnyHost is a real-browser check's proxy: no list of hosts,
// the same guard.
func TestPageProxyAnyHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://in.example.com/", 302)
			return
		}
		fmt.Fprint(w, "hello")
	}))
	defer srv.Close()
	for start, inside := range map[string]bool{"www.example.com": false, "203.0.113.9": false, "in.example.com": true, "10.0.0.5": true} {
		n := &names{srv: srv.Listener.Addr().String(), hosts: map[string][]string{"www.example.com": {"203.0.113.9"}, "cdn.example.com": {"203.0.113.10"},
			"in.example.com": {"10.0.0.5"}, "meta.example.com": {"169.254.169.254"}}}
		way, _ := pageNetFor(t, true, n)
		way.any = true
		way.open(start)
		proxy, _ := url.Parse(way.proxy)
		client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 10 * time.Second}
		reached := func(raw string) bool {
			resp, err := client.Get(raw)
			if err != nil {
				return false
			}
			resp.Body.Close()
			return resp.StatusCode == 200
		}
		for _, x := range []struct {
			url string
			ok  bool
		}{{"http://" + start + "/", true}, {"http://cdn.example.com/x.js", true}, {"http://" + start + "/away", inside}, {"http://in.example.com/", inside},
			{"http://10.0.0.5/", inside}, {"http://127.0.0.1/", inside}, {"http://meta.example.com/", false}, {"http://169.254.169.254/", false}} {
			if got := reached(x.url); got != x.ok {
				t.Errorf("from %s, %s: %v", start, x.url, got)
			}
		}
	}
}
