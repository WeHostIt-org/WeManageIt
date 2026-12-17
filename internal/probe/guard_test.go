package probe

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestDialGuard(t *testing.T) {
	ip := netip.MustParseAddr
	for _, a := range []string{"169.254.169.254", "fd00:ec2::254", "100.100.100.200", "::ffff:169.254.169.254"} {
		if !IsMetadata(ip(a)) {
			t.Errorf("%s is not a metadata address", a)
		}
	}
	for a, want := range map[string]bool{"10.1.2.3": true, "127.0.0.1": true, "::1": true, "fe80::1": true, "100.64.0.1": true,
		"192.168.0.1": true, "0.0.0.0": true, "8.8.8.8": false, "2606:4700::1111": false} {
		if IsPrivate(ip(a)) != want {
			t.Errorf("IsPrivate(%s) = %v", a, !want)
		}
	}

	g := &dialGuard{}
	if g.check(ip("169.254.169.254")) == nil {
		t.Fatal("metadata allowed")
	}
	if (&dialGuard{allowMetadata: true}).check(ip("169.254.169.254")) != nil {
		t.Fatal("metadata refused when allowed")
	}
	// Private targets are fine, also after redirects within them.
	g = &dialGuard{}
	first := g.check(ip("10.0.0.1"))
	g.redirect()
	if first != nil || g.check(ip("10.0.0.2")) != nil || g.check(ip("8.8.8.8")) != nil {
		t.Fatal("a private check could not follow its redirects")
	}
	// A public start may not be redirected inside.
	g = &dialGuard{}
	if g.check(ip("8.8.8.8")) != nil || g.check(ip("10.0.0.1")) != nil {
		t.Fatal("a second connection before any redirect was refused")
	}
	g.redirect()
	if g.check(ip("1.1.1.1")) != nil || g.check(ip("10.0.0.1")) == nil || g.check(ip("::1")) == nil {
		t.Fatal("a public start reached a private address after a redirect")
	}
}

// spoofConn reports another remote address, as if the dial had reached it.
type spoofConn struct {
	net.Conn
	addr net.Addr
}

func (c spoofConn) RemoteAddr() net.Addr { return c.addr }

// TestHTTPRedirectGuard follows redirects through a dialer that pretends
// each name resolved to a given address.
func TestHTTPRedirectGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "public.test", "public2.test":
			if to := r.URL.Query().Get("to"); to != "" {
				http.Redirect(w, r, "http://"+to+"/", http.StatusFound)
				return
			}
		}
		w.Write([]byte("secret-token-from-" + r.Host))
	}))
	defer srv.Close()
	addrs := map[string]string{"public.test": "93.184.216.34", "public2.test": "1.1.1.1", "inside.test": "10.0.0.7",
		"meta.test": "169.254.169.254"}
	env := &Env{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, _ := net.SplitHostPort(address)
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			return nil, err
		}
		return spoofConn{c, net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(addrs[host]), uint16(atoi(port))))}, nil
	}}
	tests := []struct {
		url   string
		allow bool
		up    bool
		msg   string
	}{
		{"http://public.test/", false, true, "200 OK"},
		{"http://public.test/?to=public2.test", false, true, "200 OK"},
		{"http://public.test/?to=inside.test", false, false, "redirect from a public address to a private one blocked"},
		{"http://public.test/?to=meta.test", false, false, "cloud metadata address blocked"},
		{"http://public.test/?to=meta.test", true, true, "200 OK"},
		{"http://meta.test/", false, false, "cloud metadata address blocked"},
		{"http://inside.test/", false, true, "200 OK"},
	}
	for _, tt := range tests {
		s := Spec{Type: "keyword", URL: tt.url, Keyword: "nothing-like-this", InvertKeyword: true, AllowMetadata: tt.allow, TimeoutMs: 3000}
		r := Run(context.Background(), &s, env)
		if r.Up != tt.up || !strings.HasPrefix(r.Message, tt.msg) {
			t.Errorf("%s (allow %v): got up=%v %q, want up=%v %q", tt.url, tt.allow, r.Up, r.Message, tt.up, tt.msg)
		}
		if strings.Contains(r.Message, "secret-token") {
			t.Errorf("%s: the response leaked into the message %q", tt.url, r.Message)
		}
	}
	// A failed keyword never quotes the response.
	s := Spec{Type: "keyword", URL: "http://inside.test/", Keyword: "absent", TimeoutMs: 3000}
	if r := Run(context.Background(), &s, env); r.Up || r.Message != `keyword "absent" not found` {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// Audit 2026-11 L-13: special IPv4 ranges and IPv6 addresses that reach
// IPv4 are classified by what they reach.
func TestIsPrivateSpecialRanges(t *testing.T) {
	for _, s := range []string{"0.1.2.3", "192.0.0.8", "198.18.0.1", "198.19.255.1", "240.0.0.1", "255.255.255.255",
		"64:ff9b::7f00:1", "64:ff9b::a00:1", "64:ff9b:1::a9fe:a9fe", "2002:7f00:1::", "2002:c0a8:101::1", "2001:0:4136:e378::1"} {
		if !IsPrivate(netip.MustParseAddr(s)) {
			t.Errorf("%s counted as public", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "64:ff9b::808:808", "2002:808:808::1", "2606:4700::1111"} {
		if IsPrivate(netip.MustParseAddr(s)) {
			t.Errorf("%s counted as private", s)
		}
	}
	if !IsMetadata(netip.MustParseAddr("64:ff9b::a9fe:a9fe")) {
		t.Error("metadata through NAT64 not recognised")
	}
}

// TestPrivateOnlyDialer: a call the AI policy allowed as local dials
// private addresses only, checked against the address actually dialled, so
// a name that resolves elsewhere at dial time is refused.
func TestPrivateOnlyDialer(t *testing.T) {
	d := PrivateOnlyDialer(time.Second)
	for addr, want := range map[string]bool{
		"127.0.0.1:80":       true,
		"10.0.0.5:11434":     true,
		"[fd00::5]:443":      true,
		"203.0.113.9:443":    false,
		"8.8.8.8:53":         false,
		"169.254.10.10:80":   false,
		"169.254.169.254:80": false,
		"[fe80::1]:80":       false,
	} {
		if err := d.Control("tcp", addr, nil); (err == nil) != want {
			t.Errorf("%s: %v", addr, err)
		}
	}
}
