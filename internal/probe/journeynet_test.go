package probe

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// posing is a connection that says it goes to another address.
type posing struct {
	net.Conn
	addr net.TCPAddr
}

func (c posing) RemoteAddr() net.Addr { return &c.addr }

// names is a network where each name leads to the listed addresses, one
// more with every connection; srv answers on all of them.
type names struct {
	mu    sync.Mutex
	srv   string
	hosts map[string][]string
	seen  []string
}

func (n *names) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	n.mu.Lock()
	defer n.mu.Unlock()
	list := n.hosts[host]
	if len(list) == 0 {
		if net.ParseIP(host) == nil {
			return nil, &net.DNSError{Name: host, IsNotFound: true}
		}
		list = []string{host}
	}
	if len(list) > 1 {
		n.hosts[host] = list[1:]
	}
	n.seen = append(n.seen, host+">"+list[0])
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", n.srv)
	if err != nil {
		return nil, err
	}
	return posing{c, net.TCPAddr{IP: net.ParseIP(list[0]), Port: 80}}, nil
}

func pageNetFor(t *testing.T, local bool, n *names, hosts ...string) (*pageNet, func() []string) {
	t.Helper()
	way, err := newPageNet(context.Background(), &Spec{Journey: &Journey{}}, &Env{Dial: n.dial}, hosts, local)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(way.close)
	var mu sync.Mutex
	refused := []string{}
	way.refused = func(h string) {
		mu.Lock()
		defer mu.Unlock()
		refused = append(refused, h)
	}
	return way, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(refused)
	}
}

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
	if got := way.reason("shop.example.com"); got != "the host leads to an address this journey may not reach" {
		t.Error(got)
	}
	// Nothing answers once the run is over.
	way.close()
	if c, err := net.DialTimeout("tcp", proxy.Host, time.Second); err == nil {
		c.Close()
		t.Error("the proxy outlived the run")
	}
}

// TestPageAnswers has Core make a remote browser's requests.
func TestPageAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, "http://169.254.169.254/latest", 302)
			return
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			return
		case "/huge":
			for range journeyPageBytes>>20 + 1 {
				if _, err := w.Write(make([]byte, 1<<20)); err != nil {
					return
				}
			}
			return
		}
		b, _ := io.ReadAll(r.Body)
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "1"})
		http.SetCookie(w, &http.Cookie{Name: "b", Value: "2"})
		fmt.Fprintf(w, "%s %s %s", r.Method, r.Header.Get("X-One"), b)
	}))
	defer srv.Close()
	n := &names{srv: srv.Listener.Addr().String(), hosts: map[string][]string{"shop.example.com": {"203.0.113.9"}, "cdn.example.com": {"10.1.1.1"}}}
	way, refused := pageNetFor(t, false, n, "shop.example.com", "cdn.example.com")
	if way.proxy != journeyNowhere {
		t.Fatal(way.proxy)
	}
	way.open("shop.example.com")
	ask := func(raw, method, body string) (map[string]any, string) {
		ev := &pausedRequest{RequestID: "R"}
		ev.Request.URL, ev.Request.Method, ev.Request.PostData = raw, method, body
		ev.Request.Headers = map[string]string{"X-One": "one", "Accept-Encoding": "br"}
		reply, _, reason := way.answer(context.Background(), ev)
		return reply, reason
	}
	reply, reason := ask("http://shop.example.com/cart#top", "POST", "x=1")
	if reason != "" || reply["responseCode"] != 200 {
		t.Fatalf("%v %s", reply, reason)
	}
	if b, _ := base64.StdEncoding.DecodeString(reply["body"].(string)); string(b) != "POST one x=1" {
		t.Fatalf("%s", b)
	}
	cookies := 0
	for _, h := range reply["responseHeaders"].([]map[string]string) {
		if h["name"] == "Set-Cookie" {
			cookies++
		}
	}
	if cookies != 2 {
		t.Fatal(reply)
	}
	// A redirect goes back to the browser, which asks again.
	if reply, _ := ask("http://shop.example.com/away", "GET", ""); reply["responseCode"] != 302 {
		t.Fatal(reply)
	}
	for raw, want := range map[string]string{"http://cdn.example.com/x.js": "BlockedByClient", "http://169.254.169.254/latest": "BlockedByClient",
		"http://none.example.com/": "NameNotResolved", "http://shop.example.com/events": "BlockedByClient", "http://shop.example.com/huge": "BlockedByClient"} {
		if _, reason := ask(raw, "GET", ""); reason != want {
			t.Errorf("%s: %q", raw, reason)
		}
	}
	if got := refused(); !slices.Contains(got, "cdn.example.com") || !slices.Contains(got, "169.254.169.254") {
		t.Errorf("%q", got)
	}
	if !errors.Is(way.why["cdn.example.com"], errPrivateRedirect) {
		t.Error(way.why)
	}
}

// TestJourneyBrowserFlags keeps a local browser from going around.
func TestJourneyBrowserFlags(t *testing.T) {
	got := strings.Join(journeyBrowserFlags("http://127.0.0.1:4000"), "\n")
	for _, want := range []string{"--proxy-server=http://127.0.0.1:4000", "--proxy-bypass-list=<-loopback>", "--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1", "--disable-quic", "disable_non_proxied_udp"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s", want)
		}
	}
}
