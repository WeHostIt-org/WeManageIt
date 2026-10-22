// Package certificates serves Core over HTTPS. The certificate is one of:
// files on disk (re-read when they change, for certbot or cert-manager), a
// certificate and key uploaded in Settings, or a certificate generated from
// a local certificate authority that WeManageIt keeps. Changes apply to new
// connections without a restart.
package certificates

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Options come from Core's environment at startup.
type Options struct {
	// Enabled serves HTTPS on Core's listening address.
	Enabled bool
	// CertFile and KeyFile, when set, are the certificate (with any
	// intermediates) and key; the stored certificate is then not used.
	CertFile, KeyFile string
	// Hostnames go into the first generated certificate.
	Hostnames []string
	// ACMEDomains (TLS_ACME_DOMAINS) get certificates from an ACME
	// authority, ACMEDirectory (default Let's Encrypt), with ACMEEmail as
	// the account contact. Without them, Settings can turn this on.
	ACMEDomains              []string
	ACMEEmail, ACMEDirectory string
}

// Certificate describes an X.509 certificate without its key.
type Certificate struct {
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	DNSNames    []string  `json:"dnsNames"`
	IPAddresses []string  `json:"ipAddresses"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	Fingerprint string    `json:"fingerprint"`
	// SelfSigned is true for a certificate issued by itself or by the local
	// certificate authority, which browsers do not trust until it is added.
	SelfSigned bool `json:"selfSigned"`
	// Chain counts the certificates served, the server certificate included.
	Chain int `json:"chain"`
}

// Status is what Settings shows about Core's HTTPS.
type Status struct {
	// Enabled is set when Core was started with TLS; Serving when it is
	// listening on HTTPS now.
	Enabled bool `json:"enabled"`
	Serving bool `json:"serving"`
	// Source is files, custom, generated or none.
	Source      string       `json:"source"`
	CertFile    string       `json:"certFile,omitempty"`
	KeyFile     string       `json:"keyFile,omitempty"`
	Certificate *Certificate `json:"certificate"`
	// Authority is the local certificate authority that signs generated
	// certificates. Trust it once on each device; regenerating keeps it.
	Authority *Certificate `json:"authority"`
	// NextAuthority is the replacement staged by a rotation, trusted next
	// to Authority until it is activated; NextAuthorityAt when it was staged.
	NextAuthority   *Certificate `json:"nextAuthority"`
	NextAuthorityAt *time.Time   `json:"nextAuthorityAt"`
	// AuthorityConstrained is set when the authority can only sign Core's
	// names and private names (name constraints); older ones can sign any.
	AuthorityConstrained bool     `json:"authorityConstrained"`
	Hostnames            []string `json:"hostnames"`
	Warnings             []string `json:"warnings"`
	// Error is the last failure to read the certificate files; the previous
	// certificate is still served.
	Error     string     `json:"error,omitempty"`
	Version   int        `json:"version"`
	UpdatedAt *time.Time `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
	// Trusted is set when the served certificate chains to public roots,
	// so browsers accept it without trusting the local authority.
	Trusted bool `json:"trusted"`
	// HSTS is auto, on or off (TLS_HSTS); auto sends it only with a
	// trusted certificate.
	HSTS string     `json:"hsts"`
	ACME ACMEStatus `json:"acme"`
	// PlainHTTP counts plain HTTP requests on the HTTPS port since Core
	// started: redirected to HTTPS, from a proxy that terminated HTTPS, or
	// from this machine.
	PlainHTTP map[string]Traffic `json:"plainHttp"`
}

// Traffic counts requests of one kind.
type Traffic struct {
	Count int64      `json:"count"`
	Last  *time.Time `json:"last"`
}

type traffic struct {
	mu    sync.Mutex
	kinds map[string]*Traffic
}

// Observe counts a plain HTTP request on the HTTPS port.
func (m *Module) Observe(kind string) {
	m.traffic.mu.Lock()
	defer m.traffic.mu.Unlock()
	if m.traffic.kinds == nil {
		m.traffic.kinds = map[string]*Traffic{}
	}
	t := m.traffic.kinds[kind]
	if t == nil {
		t = &Traffic{}
		m.traffic.kinds[kind] = t
	}
	now := m.now()
	t.Count, t.Last = t.Count+1, &now
}

// PlainTraffic is a copy of the plain HTTP counts.
func (m *Module) PlainTraffic() map[string]Traffic {
	m.traffic.mu.Lock()
	defer m.traffic.mu.Unlock()
	out := map[string]Traffic{}
	for k, v := range m.traffic.kinds {
		out[k] = *v
	}
	return out
}

// Upload replaces the served certificate with a custom one.
type Upload struct {
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
	Version     int    `json:"version"`
}

// Generate issues a new certificate from the local certificate authority.
type Generate struct {
	Hostnames []string `json:"hostnames"`
	Days      int      `json:"days"`
	Version   int      `json:"version"`
}

type Module struct {
	DB      *pgxpool.Pool
	Vault   *platform.Vault
	Options Options
	// Serving is set by Core when it listens on HTTPS.
	Serving bool
	// Now is replaced in tests.
	Now func() time.Time
	// ClientCAs returns the authority that signs agent identities. A TLS
	// handshake that offers the agent protocol (AgentALPN) is asked for a
	// client certificate verified against it, so agents connecting
	// directly authenticate at the TLS layer too. Browsers never offer it,
	// so they are never asked for a certificate.
	ClientCAs func() *x509.CertPool
	// PublicURL is Core's configured public address, offered as the
	// Let's Encrypt name.
	PublicURL func(context.Context) string
	// HSTS is "true" (always over HTTPS), "false" (never) or "" (only
	// with a certificate browsers trust for the requested name).
	HSTS string

	mu      sync.RWMutex
	current *tls.Certificate
	leaf    *x509.Certificate
	// trusted is set when the served certificate chains to a public root.
	trusted bool
	// source is the stored certificate's source (generated or custom).
	source string
	// extra holds certificates the local authority issued on demand for
	// names the served certificate does not cover; issuer is that
	// authority, read on first use.
	extra map[string]*tls.Certificate
	// used orders extra certificates by when they were last served (a
	// counter, useSeq): the least recently used goes first when full.
	used   map[string]uint64
	useSeq uint64
	issuer *authority
	// allowed caches allowedNames.
	allowed   []string
	allowedAt time.Time
	stamp     string
	// version is the stored certificate's version last loaded.
	version int
	checked time.Time
	err     string

	acme    acmeState
	traffic traffic
}

// AgentALPN is the protocol name agents add to their TLS handshake to ask
// Core for mutual TLS. Core still negotiates HTTP: the name only selects a
// configuration that requests the agent's certificate.
const AgentALPN = agentprotocol.ALPN

// publiclyTrusted reports whether a certificate chains to this machine's
// public roots, as browsers would check it.
func publiclyTrusted(pair tls.Certificate) bool {
	if pair.Leaf == nil {
		return false
	}
	inter := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		if c, err := x509.ParseCertificate(der); err == nil {
			inter.AddCert(c)
		}
	}
	_, err := pair.Leaf.Verify(x509.VerifyOptions{Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err == nil
}

// HSTSFor reports whether a response to r may ask browsers to use only
// HTTPS: never over plain HTTP, and by default only when the certificate
// served for the requested name is trusted by public roots, so a local
// authority's certificate never locks browsers out.
func (m *Module) HSTSFor(r *http.Request) bool {
	if r.TLS == nil || m.HSTS == "false" {
		return false
	}
	if m.HSTS == "true" {
		return true
	}
	host := r.TLS.ServerName
	if host == "" {
		return false
	}
	if c := m.acmeCertificate(host); c != nil {
		return true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.trusted && m.leaf != nil && m.leaf.VerifyHostname(host) == nil
}

const schema = `CREATE TABLE IF NOT EXISTS core_tls(
 id boolean PRIMARY KEY DEFAULT true CHECK(id),
 source text NOT NULL CHECK(source IN ('custom','generated')),
 certificate text NOT NULL, key text NOT NULL,
 ca_certificate text NOT NULL DEFAULT '', ca_key text NOT NULL DEFAULT '',
 hostnames text[] NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL);
-- A staged replacement for the local authority (rotation): trusted next to
-- the current one until it is activated.
ALTER TABLE core_tls ADD COLUMN IF NOT EXISTS next_ca_certificate text NOT NULL DEFAULT '';
ALTER TABLE core_tls ADD COLUMN IF NOT EXISTS next_ca_key text NOT NULL DEFAULT '';
ALTER TABLE core_tls ADD COLUMN IF NOT EXISTS next_ca_at timestamptz`

// Purposes the stored keys are sealed for (platform.Vault.SealFor), all in
// the single core_tls row.
const (
	keyPurpose     = "certificates.key"
	caKeyPurpose   = "certificates.ca-key"
	nextKeyPurpose = "certificates.next-ca-key"
	tlsRow         = "core_tls"
)

func (m *Module) seal(purpose, plain string) string { return m.Vault.SealFor(purpose, tlsRow, plain) }

func (m *Module) open(purpose, sealed string) (string, error) {
	plain, _, err := m.Vault.OpenFor(purpose, tlsRow, sealed)
	return plain, err
}

// reseal re-seals keys sealed before they were bound to their purpose.
func (m *Module) reseal(ctx context.Context) error {
	var key, caKey, nextKey string
	err := m.DB.QueryRow(ctx, `SELECT key,ca_key,next_ca_key FROM core_tls`).Scan(&key, &caKey, &nextKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, c := range []struct{ column, purpose, sealed string }{{"key", keyPurpose, key}, {"ca_key", caKeyPurpose, caKey}, {"next_ca_key", nextKeyPurpose, nextKey}} {
		if c.sealed == "" {
			continue
		}
		plain, legacy, err := m.Vault.OpenFor(c.purpose, tlsRow, c.sealed)
		if err != nil || !legacy {
			continue
		}
		if _, err = m.DB.Exec(ctx, `UPDATE core_tls SET `+c.column+`=$1 WHERE `+c.column+`=$2`, m.seal(c.purpose, plain), c.sealed); err != nil {
			return err
		}
	}
	return nil
}

var (
	errVersion = errors.New("The certificate changed since you loaded it; reload and try again")
	errFiles   = errors.New("Core reads its certificate from TLS_CERT_FILE and TLS_KEY_FILE; replace those files instead")
	hostname   = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, o Options) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.certificates.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+";"+acmeSchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Options: o}
	if err = m.reseal(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// DefaultHostnames are used when TLS_HOSTNAMES is empty: this machine's
// name and the loopback addresses.
func DefaultHostnames() []string {
	out := []string{"localhost", "127.0.0.1", "::1"}
	if h, err := os.Hostname(); err == nil && hostname.MatchString(strings.ToLower(h)) {
		out = append([]string{strings.ToLower(h)}, out...)
	}
	return out
}

// Start loads the certificate Core serves. Without files or a stored
// certificate, it generates one for Options.Hostnames. Certificates from
// Let's Encrypt, when configured, are requested later by Run.
func (m *Module) Start(ctx context.Context) error {
	if err := m.configureACME(ctx); err != nil {
		return err
	}
	return m.start(ctx)
}

func (m *Module) start(ctx context.Context) error {
	if m.Options.CertFile != "" || m.Options.KeyFile != "" {
		if m.Options.CertFile == "" || m.Options.KeyFile == "" {
			return errors.New("set both TLS_CERT_FILE and TLS_KEY_FILE")
		}
		return m.loadFiles(true)
	}
	if err := m.load(ctx); err != nil {
		return err
	}
	m.mu.RLock()
	missing := m.current == nil
	m.mu.RUnlock()
	if !missing {
		return nil
	}
	names := m.Options.Hostnames
	if len(names) == 0 {
		names = DefaultHostnames()
	}
	if _, err := m.generate(ctx, Generate{Hostnames: names, Days: 365}, "system"); err != nil {
		// Another Core sharing the database generated it first.
		if lerr := m.load(ctx); lerr != nil || !m.loaded() {
			return err
		}
	}
	return nil
}

// loaded reports whether a certificate is in memory.
func (m *Module) loaded() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current != nil
}

// Refresh reloads the stored certificate when another Core sharing the
// database changed it, so a standby serves what the active Core renewed
// or an administrator uploaded there.
func (m *Module) Refresh(ctx context.Context) error {
	if m.Options.CertFile != "" {
		return nil
	}
	var v int
	err := m.DB.QueryRow(ctx, `SELECT version FROM core_tls`).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	m.mu.RLock()
	same := v == m.version
	m.mu.RUnlock()
	if same {
		return nil
	}
	return m.load(ctx)
}

// Own reports whether der is the certificate this Core serves, after a
// refresh when it is not: Cores sharing a database serve the same one.
func (m *Module) Own(ctx context.Context, der []byte) bool {
	same := func() bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return m.leaf != nil && bytes.Equal(m.leaf.Raw, der)
	}
	if same() {
		return true
	}
	if m.Options.CertFile != "" {
		_ = m.loadFiles(true)
	} else {
		_ = m.Refresh(ctx)
	}
	return same()
}

// RunStandby refreshes the certificate every interval until ctx ends.
func (m *Module) RunStandby(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		_ = m.Refresh(c)
		cancel()
	}
}

// TLSConfig is Core's server configuration. Certificates are looked up for
// each handshake, so a new one applies without a restart.
//
// Let's Encrypt's tls-alpn-01 challenges are answered here, and a name with
// a certificate from Let's Encrypt is served that certificate; every other
// name gets the configured one. A handshake offering AgentALPN is asked for
// an agent certificate (see ClientCAs).
func (m *Module) TLSConfig() *tls.Config {
	base := &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1", acmeALPN}, GetCertificate: m.certificate}
	base.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if m.ClientCAs == nil || !slices.Contains(hello.SupportedProtos, AgentALPN) {
			return nil, nil
		}
		pool := m.ClientCAs()
		if pool == nil {
			return nil, nil
		}
		c := base.Clone()
		c.GetConfigForClient = nil
		// Agents speak HTTP/1.1; their signed requests are checked against
		// this certificate (see agents.authenticate).
		c.NextProtos = []string{"http/1.1"}
		c.ClientAuth, c.ClientCAs = tls.VerifyClientCertIfGiven, pool
		return c, nil
	}
	return base
}

func (m *Module) certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if len(hello.SupportedProtos) == 1 && hello.SupportedProtos[0] == acmeALPN {
		return m.acmeChallenge(hello)
	}
	if c := m.acmeCertificate(hello.ServerName); c != nil {
		return c, nil
	}
	if name := strings.ToLower(strings.TrimSuffix(hello.ServerName, ".")); name != "" && m.internalName(name) {
		if c := m.issueFor(name); c != nil {
			return c, nil
		}
	}
	if m.Options.CertFile != "" {
		_ = m.loadFiles(false)
	}
	if c := m.onDemand(hello.ServerName); c != nil {
		return c, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.current == nil {
		return nil, errors.New("no certificate")
	}
	return m.current, nil
}

type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

// maxOnDemand bounds the names the local authority keeps certificates for
// in memory; beyond it, the least recently used one is dropped.
const maxOnDemand = 100

// onDemand returns a certificate from the local authority for a name the
// generated certificate does not cover, such as another DNS name for this
// machine, so a device that trusts the authority once never sees a warning
// whichever name it uses. It only applies while Core serves a generated
// certificate (never with uploaded certificates or files), and only to
// Core's own names (see allowedNames) and private names; it keeps the
// certificates in memory (90 days, replaced 30 days before expiry), at most
// maxOnDemand, least recently used first out. Clients do not send IP
// addresses as server names, so addresses still come from the generated
// certificate.
func (m *Module) onDemand(name string) *tls.Certificate {
	return m.issue(name, false)
}

// privateSuffixes are DNS names that never resolve publicly. The local
// authority may sign them on demand, and its name constraints permit them.
var privateSuffixes = []string{"localhost", "local", "lan", "internal", "home.arpa", "localdomain", "intranet", "corp", "private", "test"}

// privateRanges are the addresses the local authority's name constraints
// permit besides those Core is configured with.
var privateRanges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10"}

// withinDomain reports whether name is domain or a name below it.
func withinDomain(name, domain string) bool {
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "*"), ".")
	return domain != "" && (name == domain || strings.HasSuffix(name, "."+domain))
}

// allowedNames are the DNS names the local authority signs for on demand
// and that a new authority's name constraints permit: Core's names
// (TLS_HOSTNAMES, its public URL's host, its certificate's and ACME names),
// names other modules registered for the local authority, and private
// suffixes. Cached for a minute, since the public URL is read from the
// database.
func (m *Module) allowedNames() []string {
	m.mu.RLock()
	cached, at := m.allowed, m.allowedAt
	m.mu.RUnlock()
	if cached != nil && m.now().Sub(at) < time.Minute {
		return cached
	}
	out := []string{}
	add := func(h string) {
		h = strings.TrimPrefix(strings.ToLower(strings.TrimSuffix(h, ".")), "*.")
		if h != "" && net.ParseIP(h) == nil && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	for _, h := range m.CoreNames() {
		add(h)
	}
	m.acme.mu.RLock()
	for _, list := range m.acme.extra {
		for _, n := range list {
			if n.Mode == "internal" {
				add(n.Host)
			}
		}
	}
	m.acme.mu.RUnlock()
	for _, s := range privateSuffixes {
		add(s)
	}
	m.mu.Lock()
	m.allowed, m.allowedAt = out, m.now()
	m.mu.Unlock()
	return out
}

// allowedName reports whether name is within allowedNames.
func (m *Module) allowedName(name string) bool {
	for _, d := range m.allowedNames() {
		if withinDomain(name, d) {
			return true
		}
	}
	return false
}

// permittedBy reports whether a name-constrained authority may sign name;
// an authority without constraints (made before they were added) may sign
// anything.
func permittedBy(ca *x509.Certificate, name string) bool {
	if len(ca.PermittedDNSDomains) == 0 {
		return true
	}
	for _, d := range ca.PermittedDNSDomains {
		if withinDomain(name, d) {
			return true
		}
	}
	return false
}

// constraints are the name constraints for a new local authority: the
// names it is first generated for, allowedNames and private suffixes, and
// the addresses among names plus private ranges.
func (m *Module) constraints(names []string) ([]string, []*net.IPNet) {
	dns := []string{}
	ips := []*net.IPNet{}
	addIP := func(ip net.IP) {
		bits := 128
		if v4 := ip.To4(); v4 != nil {
			ip, bits = v4, 32
		}
		ips = append(ips, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	for _, n := range append(append([]string{}, names...), m.allowedNames()...) {
		n = strings.ToLower(n)
		if ip := net.ParseIP(n); ip != nil {
			addIP(ip)
			continue
		}
		n = strings.TrimPrefix(n, "*.")
		if n != "" && !slices.Contains(dns, n) {
			dns = append(dns, n)
		}
	}
	for _, r := range privateRanges {
		_, network, _ := net.ParseCIDR(r)
		ips = append(ips, network)
	}
	return dns, ips
}

// issue makes or reuses a local-authority certificate for name. registered
// names (another module's, such as a status page's domain) skip the
// on-demand rules: they get one whatever certificate Core serves, without
// the limit, as long as the local authority exists.
func (m *Module) issue(name string, registered bool) *tls.Certificate {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "" || len(name) > 253 || net.ParseIP(name) != nil || !hostname.MatchString(name) || strings.HasPrefix(name, "*.") {
		return nil
	}
	if !registered && m.Options.CertFile != "" {
		return nil
	}
	now := m.now()
	m.mu.Lock()
	if !registered && (m.source != "generated" || m.leaf == nil || m.leaf.VerifyHostname(name) == nil) {
		m.mu.Unlock()
		return nil
	}
	c := m.extra[name]
	issuer := m.issuer
	if c != nil && c.Leaf.NotAfter.Sub(now) > 30*24*time.Hour {
		if m.used == nil {
			m.used = map[string]uint64{}
		}
		m.useSeq++
		m.used[name] = m.useSeq
		m.mu.Unlock()
		return c
	}
	m.mu.Unlock()
	// Only Core's own and private names, never whatever a client sends.
	if !registered && !m.allowedName(name) {
		return nil
	}
	if issuer == nil {
		var caPEM, sealed string
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if m.DB.QueryRow(ctx, `SELECT ca_certificate,ca_key FROM core_tls WHERE ca_key<>''`).Scan(&caPEM, &sealed) != nil || sealed == "" {
			return nil
		}
		keyPEM, err := m.open(caKeyPurpose, sealed)
		if err != nil {
			return nil
		}
		ca, key, err := parseAuthority(caPEM, keyPEM)
		if err != nil {
			return nil
		}
		issuer = &authority{ca, key, caPEM}
	}
	// A name-constrained authority's certificate for another name would not
	// verify anywhere.
	if !permittedBy(issuer.cert, name) {
		return nil
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil
	}
	notAfter := now.Add(90 * 24 * time.Hour)
	if issuer.cert.NotAfter.Before(notAfter) {
		notAfter = issuer.cert.NotAfter
	}
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: name, Organization: []string{"WeManageIt"}}, DNSNames: []string{name},
		NotBefore: now.Add(-time.Hour), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, issuer.cert, &leafKey.PublicKey, issuer.key)
	if err != nil {
		return nil
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil
	}
	c = &tls.Certificate{Certificate: [][]byte{der, issuer.cert.Raw}, PrivateKey: leafKey, Leaf: leaf}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.source != "generated" && !registered {
		return nil
	}
	if m.extra == nil {
		m.extra = map[string]*tls.Certificate{}
	}
	if m.used == nil {
		m.used = map[string]uint64{}
	}
	if _, ok := m.extra[name]; !ok && len(m.extra) >= maxOnDemand {
		oldest, at := "", uint64(0)
		for n := range m.extra {
			if u := m.used[n]; oldest == "" || u < at {
				oldest, at = n, u
			}
		}
		delete(m.extra, oldest)
		delete(m.used, oldest)
	}
	m.useSeq++
	m.extra[name], m.used[name], m.issuer = c, m.useSeq, issuer
	return c
}

// loadFiles re-reads the certificate files when their size or modification
// time changed, at most every 30 seconds unless forced. A failed reload keeps
// the previous certificate and records the error.
func (m *Module) loadFiles(force bool) error {
	m.mu.Lock()
	if !force && m.now().Sub(m.checked) < 30*time.Second {
		m.mu.Unlock()
		return nil
	}
	m.checked = m.now()
	m.mu.Unlock()
	stamp := ""
	for _, p := range []string{m.Options.CertFile, m.Options.KeyFile} {
		info, err := os.Stat(p)
		if err != nil {
			return m.fileError(fmt.Errorf("read %s: %w", p, err))
		}
		stamp += fmt.Sprintf("%d:%d;", info.Size(), info.ModTime().UnixNano())
	}
	m.mu.RLock()
	same := stamp == m.stamp && m.current != nil
	m.mu.RUnlock()
	if same {
		return nil
	}
	certPEM, err := os.ReadFile(m.Options.CertFile)
	if err != nil {
		return m.fileError(err)
	}
	keyPEM, err := os.ReadFile(m.Options.KeyFile)
	if err != nil {
		return m.fileError(err)
	}
	pair, leaf, err := parsePair(string(certPEM), string(keyPEM), time.Time{})
	if err != nil {
		return m.fileError(err)
	}
	m.mu.Lock()
	m.current, m.leaf, m.stamp, m.err, m.trusted = &pair, leaf, stamp, "", publiclyTrusted(pair)
	m.mu.Unlock()
	return nil
}

func (m *Module) fileError(err error) error {
	m.mu.Lock()
	m.err = err.Error()
	m.mu.Unlock()
	return err
}

// load reads the stored certificate into memory.
func (m *Module) load(ctx context.Context) error {
	var certPEM, sealed, source string
	var v int
	err := m.DB.QueryRow(ctx, `SELECT certificate,key,source,version FROM core_tls`).Scan(&certPEM, &sealed, &source, &v)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	key, err := m.open(keyPurpose, sealed)
	if err != nil {
		return err
	}
	pair, leaf, err := parsePair(certPEM, key, time.Time{})
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.current, m.leaf, m.trusted, m.source, m.extra, m.issuer, m.version = &pair, leaf, publiclyTrusted(pair), source, nil, nil, v
	m.mu.Unlock()
	return nil
}

// parsePair checks a PEM certificate chain and key. The server certificate
// comes first and each following certificate must sign the one before it.
// A non-zero now rejects an expired or not yet valid server certificate.
func parsePair(certPEM, keyPEM string, now time.Time) (tls.Certificate, *x509.Certificate, error) {
	if len(certPEM) > 64<<10 || len(keyPEM) > 16<<10 {
		return tls.Certificate{}, nil, errors.New("The certificate or key is too large")
	}
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		if strings.Contains(err.Error(), "does not match") {
			return pair, nil, errors.New("The private key does not belong to the certificate")
		}
		return pair, nil, errors.New("Paste a PEM certificate (BEGIN CERTIFICATE) and its unencrypted PEM private key")
	}
	chain := make([]*x509.Certificate, 0, len(pair.Certificate))
	for _, der := range pair.Certificate {
		c, err := x509.ParseCertificate(der)
		if err != nil {
			return pair, nil, errors.New("A certificate in the chain could not be read")
		}
		chain = append(chain, c)
	}
	leaf := chain[0]
	for i := 1; i < len(chain); i++ {
		if chain[i-1].CheckSignatureFrom(chain[i]) != nil {
			return pair, nil, errors.New("Put the server certificate first, then each intermediate in order")
		}
	}
	switch k := leaf.PublicKey.(type) {
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return pair, nil, errors.New("RSA keys must be at least 2048 bits")
		}
	case *ecdsa.PublicKey, ed25519.PublicKey:
	default:
		return pair, nil, errors.New("Use an RSA, ECDSA or Ed25519 key")
	}
	if !now.IsZero() && (now.After(leaf.NotAfter) || now.Before(leaf.NotBefore)) {
		return pair, nil, fmt.Errorf("The certificate is valid only from %s to %s", leaf.NotBefore.UTC().Format(time.DateOnly), leaf.NotAfter.UTC().Format(time.DateOnly))
	}
	pair.Leaf = leaf
	return pair, leaf, nil
}

func describe(c *x509.Certificate, chain int) *Certificate {
	if c == nil {
		return nil
	}
	sum := sha256.Sum256(c.Raw)
	hexed := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(sum))
	for i := 0; i < len(hexed); i += 2 {
		parts = append(parts, hexed[i:i+2])
	}
	ips := []string{}
	for _, ip := range c.IPAddresses {
		ips = append(ips, ip.String())
	}
	dns := c.DNSNames
	if dns == nil {
		dns = []string{}
	}
	return &Certificate{Subject: c.Subject.String(), Issuer: c.Issuer.String(), DNSNames: dns, IPAddresses: ips,
		NotBefore: c.NotBefore, NotAfter: c.NotAfter, Fingerprint: strings.Join(parts, ":"),
		SelfSigned: c.Subject.String() == c.Issuer.String() || strings.HasPrefix(c.Issuer.CommonName, authorityName), Chain: chain}
}

const authorityName = "WeManageIt local CA"

// Status describes the served certificate.
func (m *Module) Status(ctx context.Context) (Status, error) {
	s := Status{Enabled: m.Options.Enabled, Serving: m.Serving, Source: "none", Hostnames: []string{}, Warnings: []string{}}
	var source, caPEM, nextPEM string
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT source,ca_certificate,next_ca_certificate,next_ca_at,hostnames,version,updated_at,updated_by FROM core_tls`).Scan(&source, &caPEM, &nextPEM, &s.NextAuthorityAt, &s.Hostnames, &s.Version, &at, &s.UpdatedBy)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	if err == nil {
		s.Source, s.UpdatedAt = source, &at
		if b, _ := pem.Decode([]byte(caPEM)); b != nil {
			if ca, err := x509.ParseCertificate(b.Bytes); err == nil {
				s.Authority = describe(ca, 1)
				s.AuthorityConstrained = len(ca.PermittedDNSDomains) > 0
				if !s.AuthorityConstrained && nextPEM == "" {
					s.Warnings = append(s.Warnings, "The local authority can sign any name; rotate it to limit it to Core's names and private names")
				}
			}
		}
		if b, _ := pem.Decode([]byte(nextPEM)); b != nil {
			if ca, err := x509.ParseCertificate(b.Bytes); err == nil {
				s.NextAuthority = describe(ca, 1)
			}
		}
	}
	if m.Options.CertFile != "" {
		_ = m.loadFiles(false)
		s.Source, s.CertFile, s.KeyFile = "files", m.Options.CertFile, m.Options.KeyFile
	} else if err == nil && m.leaf == nil {
		// Another Core process changed it; this one has not loaded it.
		_ = m.load(ctx)
	}
	m.mu.RLock()
	if m.leaf != nil {
		s.Certificate = describe(m.leaf, len(m.current.Certificate))
	}
	s.Error = m.err
	m.mu.RUnlock()
	if c := s.Certificate; c != nil {
		now := m.now()
		switch {
		case now.After(c.NotAfter):
			s.Warnings = append(s.Warnings, "The certificate has expired; browsers will refuse it")
		case c.NotAfter.Sub(now) < 14*24*time.Hour:
			s.Warnings = append(s.Warnings, "The certificate expires within 14 days")
		}
		if s.Source != "generated" {
			for _, name := range m.Options.Hostnames {
				if m.leaf.VerifyHostname(name) != nil {
					s.Warnings = append(s.Warnings, "The certificate is not valid for "+name)
				}
			}
		}
		if c.SelfSigned && !m.trustedNow() {
			s.Warnings = append(s.Warnings, "Browsers warn about this certificate until its authority is trusted on each device")
		}
	}
	if !m.Options.Enabled {
		s.Warnings = append(s.Warnings, "Core is serving plain HTTP (TLS=off); keep it that way only behind an HTTPS reverse proxy, or remove TLS=off to serve HTTPS")
	}
	s.Trusted = m.trustedNow()
	s.HSTS = map[string]string{"true": "on", "false": "off"}[m.HSTS]
	if s.HSTS == "" {
		s.HSTS = "auto"
	}
	s.ACME = m.ACMEStatus(ctx)
	for _, n := range s.ACME.Names {
		if n.State == "failed" {
			s.Warnings = append(s.Warnings, "Let's Encrypt has not issued a certificate for "+n.Domain+" yet: "+n.Error)
		}
	}
	s.PlainHTTP = m.PlainTraffic()
	return s, nil
}

// trustedNow reports whether browsers trust what Core serves: the
// configured certificate, or a certificate from the ACME authority.
func (m *Module) trustedNow() bool {
	m.mu.RLock()
	trusted := m.trusted
	m.mu.RUnlock()
	if trusted {
		return true
	}
	m.acme.mu.RLock()
	defer m.acme.mu.RUnlock()
	for _, n := range m.acme.names {
		if n.cert != nil && n.cert.Leaf != nil && m.now().Before(n.cert.Leaf.NotAfter) {
			return true
		}
	}
	return false
}

// Expiry is when the served certificate expires, or nil when Core is not
// serving HTTPS.
func (m *Module) Expiry() *time.Time {
	if !m.Options.Enabled {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.leaf == nil {
		return nil
	}
	t := m.leaf.NotAfter
	return &t
}

// Authority is the local certificate authority's PEM certificate, followed
// by the staged replacement while a rotation is under way, so devices and
// agents that take it trust both.
func (m *Module) Authority(ctx context.Context) (string, error) {
	var ca, next string
	err := m.DB.QueryRow(ctx, `SELECT ca_certificate,next_ca_certificate FROM core_tls`).Scan(&ca, &next)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ca == "") {
		return "", errors.New("No certificate authority has been created yet")
	}
	return ca + next, err
}

// Rotate actions.
const (
	RotateStage    = "stage"
	RotateActivate = "activate"
	RotateCancel   = "cancel"
)

// Rotate replaces the local authority in two steps. stage creates a new
// authority, with name constraints for Core's names today, and trusts it
// next to the current one: Authority and AgentTrust include it, so agents
// pick it up within a day (and devices when the authority is downloaded
// again). activate then issues the served certificate from it and drops
// the old authority. cancel discards a staged authority.
func (m *Module) Rotate(ctx context.Context, action string, version int, actor string) (Status, error) {
	if m.Options.CertFile != "" {
		return Status{}, errFiles
	}
	var current int
	var source, nextPEM, sealedNext string
	var names []string
	err := m.DB.QueryRow(ctx, `SELECT version,source,next_ca_certificate,next_ca_key,hostnames FROM core_tls`).Scan(&current, &source, &nextPEM, &sealedNext, &names)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, errors.New("No certificate authority has been created yet")
	}
	if err != nil {
		return Status{}, err
	}
	if version != current {
		return Status{}, errVersion
	}
	switch action {
	case RotateStage:
		if nextPEM != "" {
			return Status{}, errors.New("A new authority is already staged; activate or cancel it first")
		}
		if len(names) == 0 {
			names = m.Options.Hostnames
		}
		dns, ips := m.constraints(names)
		_, _, caPEM, keyPEM, err := newAuthority(m.now(), dns, ips)
		if err != nil {
			return Status{}, err
		}
		_, err = m.DB.Exec(ctx, `UPDATE core_tls SET next_ca_certificate=$1,next_ca_key=$2,next_ca_at=now(),version=version+1,updated_at=now(),updated_by=$3`, caPEM, m.seal(nextKeyPurpose, keyPEM), actor)
		if err != nil {
			return Status{}, err
		}
	case RotateCancel:
		if _, err = m.DB.Exec(ctx, `UPDATE core_tls SET next_ca_certificate='',next_ca_key='',next_ca_at=NULL,version=version+1,updated_at=now(),updated_by=$1`, actor); err != nil {
			return Status{}, err
		}
	case RotateActivate:
		if nextPEM == "" {
			return Status{}, errors.New("Stage a new authority first")
		}
		keyPEM, err := m.open(nextKeyPurpose, sealedNext)
		if err != nil {
			return Status{}, err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE core_tls SET ca_certificate=$1,ca_key=$2,next_ca_certificate='',next_ca_key='',next_ca_at=NULL,version=version+1,updated_at=now(),updated_by=$3`,
			nextPEM, m.seal(caKeyPurpose, keyPEM), actor); err != nil {
			return Status{}, err
		}
		m.mu.Lock()
		m.extra, m.used, m.issuer = nil, nil, nil
		m.mu.Unlock()
		if source == "generated" {
			if len(names) == 0 {
				names = DefaultHostnames()
			}
			if _, err = m.generate(ctx, Generate{Hostnames: names, Days: 365}, "system"); err != nil {
				return Status{}, err
			}
		}
	default:
		return Status{}, errors.New("Choose stage, activate or cancel")
	}
	return m.Status(ctx)
}

// Upload stores a custom certificate and serves it.
func (m *Module) Upload(ctx context.Context, in Upload, actor string) (Status, error) {
	if m.Options.CertFile != "" {
		return Status{}, errFiles
	}
	pair, leaf, err := parsePair(strings.TrimSpace(in.Certificate)+"\n", strings.TrimSpace(in.Key)+"\n", m.now())
	if err != nil {
		return Status{}, err
	}
	if err = m.store(ctx, in.Version, "custom", strings.TrimSpace(in.Certificate)+"\n", strings.TrimSpace(in.Key)+"\n", "", "", nil, actor); err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	m.current, m.leaf, m.trusted, m.source, m.extra, m.issuer = &pair, leaf, publiclyTrusted(pair), "custom", nil, nil
	m.mu.Unlock()
	return m.Status(ctx)
}

// Hostnames checks names for a generated certificate: DNS names, optionally
// with a leading wildcard, and IP addresses.
func Hostnames(names []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || seen[n] {
			continue
		}
		if net.ParseIP(n) == nil && (len(n) > 253 || !hostname.MatchString(n)) {
			return nil, fmt.Errorf("%q is not a hostname or IP address", n)
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) == 0 || len(out) > 20 {
		return nil, errors.New("Give 1–20 hostnames or IP addresses")
	}
	return out, nil
}

// Generate issues a certificate from the local authority and serves it.
func (m *Module) Generate(ctx context.Context, in Generate, actor string) (Status, error) {
	if m.Options.CertFile != "" {
		return Status{}, errFiles
	}
	if _, err := m.generate(ctx, in, actor); err != nil {
		return Status{}, err
	}
	return m.Status(ctx)
}

func (m *Module) generate(ctx context.Context, in Generate, actor string) (*x509.Certificate, error) {
	names, err := Hostnames(in.Hostnames)
	if err != nil {
		return nil, err
	}
	if in.Days == 0 {
		in.Days = 365
	}
	// Browsers refuse longer server certificates.
	if in.Days < 1 || in.Days > 825 {
		return nil, errors.New("Validity must be 1–825 days")
	}
	caPEM, caKeyPEM := "", ""
	var sealedCA string
	err = m.DB.QueryRow(ctx, `SELECT ca_certificate,ca_key FROM core_tls`).Scan(&caPEM, &sealedCA)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var ca *x509.Certificate
	var caKey *ecdsa.PrivateKey
	if sealedCA != "" {
		if caKeyPEM, err = m.open(caKeyPurpose, sealedCA); err != nil {
			return nil, err
		}
		ca, caKey, err = parseAuthority(caPEM, caKeyPEM)
		if err != nil {
			return nil, err
		}
	}
	now := m.now()
	if ca == nil || now.Add(time.Duration(in.Days)*24*time.Hour).After(ca.NotAfter) {
		dns, ips := m.constraints(names)
		if ca, caKey, caPEM, caKeyPEM, err = newAuthority(now, dns, ips); err != nil {
			return nil, err
		}
	}
	// A constrained authority cannot sign names outside its constraints;
	// rotate it (RotateAuthority) to include new ones.
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil && len(ca.PermittedIPRanges) > 0 && !slices.ContainsFunc(ca.PermittedIPRanges, func(r *net.IPNet) bool { return r.Contains(ip) }) ||
			ip == nil && !permittedBy(ca, strings.TrimPrefix(n, "*.")) {
			return nil, fmt.Errorf("The local authority is limited to other names than %s; rotate it under Settings → HTTPS to include new names", n)
		}
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: names[0], Organization: []string{"WeManageIt"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Duration(in.Days) * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			t.IPAddresses = append(t.IPAddresses, ip)
		} else {
			t.DNSNames = append(t.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	leafDER, _ := x509.MarshalECPrivateKey(leafKey)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + caPEM
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafDER}))
	pair, leaf, err := parsePair(certPEM, keyPEM, time.Time{})
	if err != nil {
		return nil, err
	}
	if err = m.store(ctx, in.Version, "generated", certPEM, keyPEM, caPEM, caKeyPEM, names, actor); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.current, m.leaf, m.trusted, m.source, m.extra, m.issuer = &pair, leaf, publiclyTrusted(pair), "generated", nil, nil
	m.mu.Unlock()
	return leaf, nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n
}

// authorityYears is how long a new local authority is valid; rotate it
// before then (RotateAuthority).
const authorityYears = 5

// newAuthority makes a local authority limited by name constraints to dns
// (and names below them) and ips, so its key can sign nothing else that
// clients would accept, even for devices that trust it.
func newAuthority(now time.Time, dns []string, ips []*net.IPNet) (*x509.Certificate, *ecdsa.PrivateKey, string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, "", "", err
	}
	id := make([]byte, 4)
	_, _ = rand.Read(id)
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: authorityName + " " + hex.EncodeToString(id), Organization: []string{"WeManageIt"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(authorityYears, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, PermittedDNSDomains: dns, PermittedIPRanges: ips}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, nil, "", "", err
	}
	ca, _ := x509.ParseCertificate(der)
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return ca, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})), nil
}

func parseAuthority(certPEM, keyPEM string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, _ := pem.Decode([]byte(certPEM))
	kb, _ := pem.Decode([]byte(keyPEM))
	if cb == nil || kb == nil {
		return nil, nil, errors.New("stored certificate authority is unreadable")
	}
	ca, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	return ca, key, err
}

// store saves a certificate under optimistic concurrency. An empty caPEM
// keeps the stored authority, so uploading a custom certificate and later
// generating one again reuses the authority devices already trust.
func (m *Module) store(ctx context.Context, version int, source, certPEM, keyPEM, caPEM, caKeyPEM string, names []string, actor string) error {
	if names == nil {
		names = []string{}
	}
	sealedCA := ""
	if caKeyPEM != "" {
		sealedCA = m.seal(caKeyPurpose, caKeyPEM)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var current int
	err = tx.QueryRow(ctx, `SELECT version FROM core_tls FOR UPDATE`).Scan(&current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(ctx, `INSERT INTO core_tls(source,certificate,key,ca_certificate,ca_key,hostnames,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			source, certPEM, m.seal(keyPurpose, keyPEM), caPEM, sealedCA, names, actor)
	case err != nil:
	case actor != "system" && version != current:
		return errVersion
	default:
		_, err = tx.Exec(ctx, `UPDATE core_tls SET source=$1,certificate=$2,key=$3,
 ca_certificate=CASE WHEN $4='' THEN ca_certificate ELSE $4 END, ca_key=CASE WHEN $5='' THEN ca_key ELSE $5 END,
 hostnames=CASE WHEN $1='generated' THEN $6 ELSE hostnames END, version=version+1, updated_at=now(), updated_by=$7`,
			source, certPEM, m.seal(keyPurpose, keyPEM), caPEM, sealedCA, names, actor)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Run renews a generated certificate that expires within 30 days, keeping
// its hostnames and authority, hourly, and asks the ACME authority for
// names that are due every minute, until ctx ends.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for i := 0; ; i++ {
		if i%60 == 0 {
			m.Renew(ctx)
		}
		m.RenewACME(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Renew renews a generated certificate that expires within 30 days.
func (m *Module) Renew(ctx context.Context) {
	if m.Options.CertFile != "" {
		return
	}
	var source string
	var names []string
	var notAfter time.Time
	if m.DB.QueryRow(ctx, `SELECT source,hostnames FROM core_tls`).Scan(&source, &names) != nil || source != "generated" {
		return
	}
	m.mu.RLock()
	if m.leaf != nil {
		notAfter = m.leaf.NotAfter
	}
	m.mu.RUnlock()
	if notAfter.Sub(m.now()) > 30*24*time.Hour {
		return
	}
	_, _ = m.generate(ctx, Generate{Hostnames: names, Days: 365}, "system")
}

// AgentTrust is the authority (PEM) agents should trust for Core, or ""
// when Core does not serve HTTPS itself or public roots already trust its
// certificate. With the local authority it is that authority (also when
// Let's Encrypt covers some names, since agents may use another); with an
// uploaded or file certificate from a private authority, the chain's
// self-signed top.
func (m *Module) AgentTrust(ctx context.Context) string {
	if !m.Options.Enabled {
		return ""
	}
	m.mu.RLock()
	source, trusted, current := m.source, m.trusted, m.current
	m.mu.RUnlock()
	if m.Options.CertFile == "" && source == "generated" {
		ca, err := m.Authority(ctx)
		if err != nil {
			return ""
		}
		return ca
	}
	if trusted || current == nil || len(current.Certificate) < 2 {
		return ""
	}
	top, err := x509.ParseCertificate(current.Certificate[len(current.Certificate)-1])
	if err != nil || !top.IsCA || top.CheckSignatureFrom(top) != nil {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: top.Raw}))
}

// AuthorityFingerprint is the SHA-256 fingerprint (lower-case hex, as
// agents take it with -ca-fingerprint) of AgentTrust's authority, or "".
func (m *Module) AuthorityFingerprint(ctx context.Context) string {
	b, _ := pem.Decode([]byte(m.AgentTrust(ctx)))
	if b == nil {
		return ""
	}
	sum := sha256.Sum256(b.Bytes)
	return hex.EncodeToString(sum[:])
}
