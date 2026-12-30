package firewall

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
)

// TestAuditRecords judges a zone's records.
func TestAuditRecords(t *testing.T) {
	bad := []cfRecord{
		{Name: "www.example.com", Type: "A", Content: "203.0.113.10", Proxied: true},
		{Name: "ssh.example.com", Type: "A", Content: "203.0.113.10"},
		{Name: "nas.example.com", Type: "A", Content: "10.0.0.5"},
		{Name: "*.dev.example.com", Type: "A", Content: "203.0.113.11"},
		{Name: "old.example.com", Type: "CNAME", Content: "gone.example.com"},
		{Name: "a.example.com", Type: "CNAME", Content: "x.dev.example.com"},
		{Name: "example.com", Type: "MX", Content: "mx.example.net"},
		{Name: "example.com", Type: "TXT", Content: `"v=spf1 include:example.net +all"`},
		{Name: "_dmarc.example.com", Type: "TXT", Content: `"v=DMARC1; p=none"`},
	}
	var got []string
	for _, f := range auditRecords("example.com", bad, "disabled") {
		got = append(got, f.Kind+" "+f.Severity+" "+f.Name)
	}
	slices.Sort(got)
	want := []string{"dangling medium old.example.com", "no_caa low example.com", "no_dnssec low example.com", "open_spf high example.com", "origin_exposed medium ssh.example.com",
		"private_address medium nas.example.com", "weak_dmarc low _dmarc.example.com", "wildcard low *.dev.example.com"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	good := []cfRecord{
		{Name: "example.com", Type: "A", Content: "203.0.113.10", Proxied: true},
		{Name: "example.com", Type: "TXT", Content: "v=spf1 -all"},
		{Name: "_dmarc.example.com", Type: "TXT", Content: "v=DMARC1; p=reject"},
		{Name: "example.com", Type: "CAA", Content: `0 issue "letsencrypt.org"`},
	}
	if f := auditRecords("example.com", good, "active"); len(f) != 0 {
		t.Fatalf("a clean zone has findings: %+v", f)
	}
}

// TestDanglingNames counts only a clear "no such name", and never looks up
// names inside the zone.
func TestDanglingNames(t *testing.T) {
	m := &Module{ResolveName: func(_ context.Context, name string) error {
		switch name {
		case "gone.hosting.example":
			return &net.DNSError{Err: "no such host", IsNotFound: true}
		case "slow.hosting.example":
			return &net.DNSError{Err: "timeout", IsTimeout: true}
		case "odd.hosting.example":
			return errors.New("refused")
		}
		if strings.HasSuffix(name, "example.com") {
			t.Errorf("looked up %s", name)
		}
		return nil
	}}
	got := m.danglingNames(context.Background(), "example.com", []cfRecord{
		{Name: "shop.example.com", Type: "CNAME", Content: "gone.hosting.example"}, {Name: "a.example.com", Type: "CNAME", Content: "slow.hosting.example"},
		{Name: "b.example.com", Type: "CNAME", Content: "odd.hosting.example"}, {Name: "c.example.com", Type: "CNAME", Content: "fine.hosting.example"},
		{Name: "d.example.com", Type: "CNAME", Content: "www.example.com"},
	})
	if len(got) != 1 || got[0].Name != "shop.example.com" || got[0].Severity != "high" {
		t.Fatalf("%+v", got)
	}
}
