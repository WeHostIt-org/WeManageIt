package guard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for addr, want := range map[string]error{
		"169.254.169.254":        ErrMetadata,
		"::ffff:169.254.169.254": ErrMetadata,
		"fd00:ec2::254":          ErrMetadata,
		"100.100.100.200":        ErrMetadata,
		"10.0.0.1":               ErrPrivate,
		"127.0.0.1":              ErrPrivate,
		"::1":                    ErrPrivate,
		"100.64.1.1":             ErrPrivate,
		"192.168.1.1":            ErrPrivate,
		"fe80::1":                ErrPrivate,
		"8.8.8.8":                nil,
	} {
		if got := Check(netip.MustParseAddr(addr), Options{}); !errors.Is(got, want) {
			t.Errorf("%s: got %v, want %v", addr, got, want)
		}
	}
	if err := Check(netip.MustParseAddr("10.0.0.1"), Options{AllowPrivate: true}); err != nil {
		t.Fatal(err)
	}
	if err := Check(netip.MustParseAddr("169.254.169.254"), Options{AllowPrivate: true}); !errors.Is(err, ErrMetadata) {
		t.Fatal("metadata allowed with AllowPrivate")
	}
}

func TestClientRefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	_, err := Client(Options{}).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("loopback reached without AllowPrivate: %v", err)
	}
	resp, err := Client(Options{AllowPrivate: true}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestDialContext(t *testing.T) {
	_, err := DialContext(Options{})(context.Background(), "tcp", "127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("got %v", err)
	}
}

func TestValidURLAndScrub(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://prom.example.com":         true,
		"http://10.0.0.5:9090":             true,
		"ftp://x":                          false,
		"https://user:pw@prom.example.com": false,
		"http://169.254.169.254/latest":    false,
		"":                                 false,
	} {
		if err := ValidURL(raw); (err == nil) != ok {
			t.Errorf("%q: %v", raw, err)
		}
	}
	s := Scrub(`Get "https://bob:hunter2@x.example/api?token=abc&q=1": refused`)
	if strings.Contains(s, "hunter2") || strings.Contains(s, "abc") || !strings.Contains(s, "q=1") {
		t.Fatalf("scrub: %s", s)
	}
}
