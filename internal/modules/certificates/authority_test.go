package certificates

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestAuthorityConstraintsAndOnDemandLimits: a new local authority is
// limited to Core's names, private names and private addresses, and
// on-demand certificates are issued only for those names, keeping the most
// recently used ones when the cache is full.
func TestAuthorityConstraintsAndOnDemandLimits(t *testing.T) {
	m, _ := testDB(t)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	caPEM, _ := m.Authority(ctx)
	b, _ := pem.Decode([]byte(caPEM))
	ca, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ca.PermittedDNSDomains, "wmi.test") || !slices.Contains(ca.PermittedDNSDomains, "lan") || len(ca.PermittedIPRanges) == 0 {
		t.Fatalf("constraints %v %v", ca.PermittedDNSDomains, ca.PermittedIPRanges)
	}
	if ca.NotAfter.After(time.Now().AddDate(authorityYears, 0, 1)) {
		t.Fatalf("authority valid until %s", ca.NotAfter)
	}
	if s, _ := m.Status(ctx); !s.AuthorityConstrained {
		t.Fatal("status: not constrained")
	}
	srv, _ := serve(t, m, nil)
	dial := func(name string) (*x509.Certificate, error) {
		conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: pool(t, caPEM), ServerName: name})
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0], nil
	}
	if c, err := dial("nas.lan"); err != nil || c.Subject.CommonName != "nas.lan" {
		t.Fatalf("private name: %v", err)
	}
	if c, err := dial("api.wmi.test"); err != nil || c.Subject.CommonName != "api.wmi.test" {
		t.Fatalf("name below Core's: %v", err)
	}
	// A public name nobody configured gets no certificate of its own.
	if _, err := dial("bank.example.com"); err == nil {
		t.Fatal("verified a certificate for a name outside Core's")
	}
	m.mu.RLock()
	_, issued := m.extra["bank.example.com"]
	m.mu.RUnlock()
	if issued {
		t.Fatal("issued for an arbitrary name")
	}
	// A full cache drops the least recently used name, not the new one.
	for i := 0; i < maxOnDemand+5; i++ {
		if c := m.onDemand(fmt.Sprintf("host%d.lan", i)); c == nil {
			t.Fatalf("host%d.lan refused", i)
		}
	}
	m.mu.RLock()
	size := len(m.extra)
	_, oldest := m.extra["host0.lan"]
	_, newest := m.extra[fmt.Sprintf("host%d.lan", maxOnDemand+4)]
	m.mu.RUnlock()
	if size != maxOnDemand || oldest || !newest {
		t.Fatalf("cache size %d, oldest kept %v, newest kept %v", size, oldest, newest)
	}
}

// TestAuthorityRotation stages a new authority (trusted beside the current
// one), activates it (the served certificate comes from it) and refuses
// stale versions.
func TestAuthorityRotation(t *testing.T) {
	m, _ := testDB(t)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Status(ctx)
	old := s.Authority.Fingerprint
	if _, err := m.Rotate(ctx, RotateStage, s.Version+1, "admin"); err == nil {
		t.Fatal("stale version accepted")
	}
	if _, err := m.Rotate(ctx, RotateActivate, s.Version, "admin"); err == nil {
		t.Fatal("activated without a staged authority")
	}
	s, err := m.Rotate(ctx, RotateStage, s.Version, "admin")
	if err != nil || s.NextAuthority == nil || s.Authority.Fingerprint != old {
		t.Fatalf("stage: %+v %v", s, err)
	}
	both, _ := m.Authority(ctx)
	if strings.Count(both, "BEGIN CERTIFICATE") != 2 {
		t.Fatalf("authority during rotation: %q", both)
	}
	s, err = m.Rotate(ctx, RotateActivate, s.Version, "admin")
	if err != nil || s.NextAuthority != nil || s.Authority.Fingerprint == old {
		t.Fatalf("activate: %+v %v", s, err)
	}
	now, _ := m.Authority(ctx)
	if strings.Count(now, "BEGIN CERTIFICATE") != 1 {
		t.Fatal("old authority still trusted")
	}
	srv, _ := serve(t, m, nil)
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: pool(t, now), ServerName: "wmi.test"})
	if err != nil {
		t.Fatalf("served certificate is not from the new authority: %v", err)
	}
	conn.Close()
}
