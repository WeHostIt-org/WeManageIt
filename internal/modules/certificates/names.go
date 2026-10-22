package certificates

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Name is a host another module serves on Core's listener, such as a
// status page's custom domain, with how its certificate is obtained: acme
// (from Core's ACME authority, Let's Encrypt by default), internal (from
// Core's local authority) or proxy (a reverse proxy in front terminates
// TLS, so Core requests nothing).
type Name struct {
	Host string
	Mode string
}

// NameState is what Core knows about a Name's certificate.
type NameState struct {
	Mode string `json:"mode"`
	// State is waiting, valid or failed (acme), internal, proxy, or
	// unavailable (internal without a local authority, or no HTTPS).
	State    string     `json:"state"`
	Error    string     `json:"error,omitempty"`
	NotAfter *time.Time `json:"notAfter,omitempty"`
	Issuer   string     `json:"issuer,omitempty"`
}

// SetNames replaces the names a source serves. ACME names are requested in
// the background with the same backoff as Core's own; their number is not
// limited, so callers add only names that already reach Core.
func (m *Module) SetNames(source string, names []Name) {
	clean := []Name{}
	for _, n := range names {
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(n.Host), "."))
		if host == "" || !hostname.MatchString(host) || strings.HasPrefix(host, "*.") {
			continue
		}
		if n.Mode != "acme" && n.Mode != "internal" {
			n.Mode = "proxy"
		}
		clean = append(clean, Name{Host: host, Mode: n.Mode})
	}
	m.acme.mu.Lock()
	if m.acme.extra == nil {
		m.acme.extra = map[string][]Name{}
	}
	m.acme.extra[source] = clean
	m.acme.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.configureACME(ctx)
}

// extraName finds a source's Name for host; the caller holds acme.mu.
func (a *acmeState) extraName(host string) (Name, bool) {
	for _, list := range a.extra {
		for _, n := range list {
			if n.Host == host {
				return n, true
			}
		}
	}
	return Name{}, false
}

// extraACME lists the hosts other sources want from the ACME authority;
// the caller holds acme.mu.
func (a *acmeState) extraACME() []string {
	out := []string{}
	for _, list := range a.extra {
		for _, n := range list {
			if n.Mode == "acme" && PublicName(n.Host) && !slices.Contains(out, n.Host) {
				out = append(out, n.Host)
			}
		}
	}
	slices.Sort(out)
	return out
}

// internalName says whether host asked for a local-authority certificate.
func (m *Module) internalName(host string) bool {
	m.acme.mu.RLock()
	defer m.acme.mu.RUnlock()
	n, ok := m.acme.extraName(host)
	return ok && n.Mode == "internal"
}

// NameState reports a registered name's certificate.
func (m *Module) NameState(host string) NameState {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	m.acme.mu.RLock()
	n, ok := m.acme.extraName(host)
	var st NameState
	if ok && n.Mode == "acme" {
		st.Mode, st.State = "acme", "waiting"
		if a := m.acme.names[host]; a != nil {
			st.State, st.Error = a.state, a.err
			if a.cert != nil && a.cert.Leaf != nil {
				t := a.cert.Leaf.NotAfter
				st.NotAfter, st.Issuer = &t, a.cert.Leaf.Issuer.CommonName
			}
		}
		if !PublicName(host) {
			st.State, st.Error = "failed", "Public authorities only issue certificates for public DNS names"
		}
	}
	m.acme.mu.RUnlock()
	if !ok {
		return NameState{Mode: "", State: "unavailable", Error: "Not registered"}
	}
	if !m.Options.Enabled {
		return NameState{Mode: n.Mode, State: "proxy", Error: "Core serves plain HTTP behind a proxy (TLS=off); the proxy provides the certificate"}
	}
	switch n.Mode {
	case "proxy":
		return NameState{Mode: "proxy", State: "proxy"}
	case "internal":
		st = NameState{Mode: "internal", State: "internal"}
		if c := m.issueFor(host); c != nil && c.Leaf != nil {
			t := c.Leaf.NotAfter
			st.NotAfter, st.Issuer = &t, c.Leaf.Issuer.CommonName
		} else if ca := m.authorityCert(); ca != nil && !permittedBy(ca, host) {
			st.State, st.Error = "unavailable", "The local authority's name constraints do not include this name; rotate the authority under Settings → HTTPS to add it"
		} else {
			st.State, st.Error = "unavailable", "Core has no local authority to issue from (it serves an uploaded certificate or files)"
		}
	}
	return st
}

// CoreNames are the names Core itself answers to: its public URL's host,
// the names in its served certificate and its ACME domains. Other modules
// may not claim them.
func (m *Module) CoreNames() []string {
	out := []string{}
	add := func(h string) {
		h = strings.ToLower(strings.TrimSuffix(h, "."))
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	if m.PublicURL != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if u, err := url.Parse(m.PublicURL(ctx)); err == nil {
			add(u.Hostname())
		}
		cancel()
	}
	for _, h := range m.Options.Hostnames {
		add(h)
	}
	m.mu.RLock()
	if m.leaf != nil {
		for _, h := range m.leaf.DNSNames {
			add(h)
		}
	}
	m.mu.RUnlock()
	m.acme.mu.RLock()
	for _, h := range m.acme.domains {
		add(h)
	}
	m.acme.mu.RUnlock()
	return out
}

// authorityCert is the current local authority, or nil.
func (m *Module) authorityCert() *x509.Certificate {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var caPEM string
	if m.DB.QueryRow(ctx, `SELECT ca_certificate FROM core_tls`).Scan(&caPEM) != nil {
		return nil
	}
	b, _ := pem.Decode([]byte(caPEM))
	if b == nil {
		return nil
	}
	ca, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return nil
	}
	return ca
}

// ServesTLS says whether Core terminates TLS itself.
func (m *Module) ServesTLS() bool { return m.Options.Enabled }

// issueFor returns a local-authority certificate for a registered internal
// name, without the on-demand limits: only names registered by a source
// get one.
func (m *Module) issueFor(host string) *tls.Certificate {
	return m.issue(host, true)
}
