package certificates

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"slices"
	"strings"
	"testing"
)

// TestNames covers names other modules register: internal names get a
// local-authority certificate beyond the on-demand rules, acme names join
// the authority's allowed names and states, proxy names get nothing, and
// Core's own names are listed.
func TestNames(t *testing.T) {
	m, open := testDB(t)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	ca, _ := m.Authority(ctx)
	srv, _ := serve(t, m, nil)
	dial := func(name string) (*x509.Certificate, error) {
		conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: pool(t, ca), ServerName: name})
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0], nil
	}

	m.SetNames("status-pages", []Name{{Host: "Status.Example.Test.", Mode: "internal"}, {Host: "status.example.org", Mode: "acme"},
		{Host: "behind.proxy.test", Mode: "proxy"}, {Host: "*.wild.test", Mode: "acme"}, {Host: "odd", Mode: "weird"}})
	c, err := dial("status.example.test")
	if err != nil || c.Subject.CommonName != "status.example.test" {
		t.Fatalf("internal name: %v %v", c, err)
	}
	if st := m.NameState("status.example.test"); st.Mode != "internal" || st.State != "internal" || st.NotAfter == nil {
		t.Fatalf("internal state %+v", st)
	}
	// The ACME name is allowed and waiting (no authority is reachable in
	// tests); unknown names are refused by the policy.
	if err := m.acmePolicy(ctx, "status.example.org"); err != nil {
		t.Fatalf("policy refused a registered name: %v", err)
	}
	if err := m.acmePolicy(ctx, "other.example.org"); err == nil {
		t.Fatal("policy allowed an unregistered name")
	}
	if st := m.NameState("status.example.org"); st.Mode != "acme" || st.State != "waiting" {
		t.Fatalf("acme state %+v", st)
	}
	if st := m.NameState("behind.proxy.test"); st.State != "proxy" {
		t.Fatalf("proxy state %+v", st)
	}
	if st := m.NameState("odd"); st.Mode != "proxy" {
		t.Fatalf("unknown modes become proxy: %+v", st)
	}
	if st := m.NameState("*.wild.test"); st.State != "unavailable" {
		t.Fatalf("a wildcard was registered: %+v", st)
	}
	// Replacing a source's names drops the old ones.
	m.SetNames("status-pages", nil)
	if err := m.acmePolicy(ctx, "status.example.org"); err == nil {
		t.Fatal("a removed name is still allowed")
	}
	if st := m.NameState("status.example.test"); st.State != "unavailable" {
		t.Fatalf("removed name state %+v", st)
	}
	names := m.CoreNames()
	if !slices.Contains(names, "wmi.test") {
		t.Fatalf("core names %v", names)
	}
	// With TLS off, every name is the proxy's.
	plain := open(Options{Enabled: false})
	plain.SetNames("status-pages", []Name{{Host: "status.example.org", Mode: "acme"}})
	if st := plain.NameState("status.example.org"); st.State != "proxy" || !strings.Contains(st.Error, "TLS=off") || plain.ServesTLS() {
		t.Fatalf("TLS off: %+v", st)
	}
}
