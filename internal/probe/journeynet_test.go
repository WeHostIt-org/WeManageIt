package probe

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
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
