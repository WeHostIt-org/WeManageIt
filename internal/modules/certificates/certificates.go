// Package certificates serves Core over HTTPS. The certificate is one of:
// files on disk (re-read when they change, for certbot or cert-manager), a
// certificate and key uploaded in Settings, or a certificate generated from
// a local certificate authority that WeManageIt keeps. Changes apply to new
// connections without a restart.
package certificates

import (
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
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	Hostnames []string     `json:"hostnames"`
	Warnings  []string     `json:"warnings"`
	// Error is the last failure to read the certificate files; the previous
	// certificate is still served.
	Error     string     `json:"error,omitempty"`
	Version   int        `json:"version"`
	UpdatedAt *time.Time `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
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

	mu      sync.RWMutex
	current *tls.Certificate
	leaf    *x509.Certificate
	stamp   string
	checked time.Time
	err     string
}

const schema = `CREATE TABLE IF NOT EXISTS core_tls(
 id boolean PRIMARY KEY DEFAULT true CHECK(id),
 source text NOT NULL CHECK(source IN ('custom','generated')),
 certificate text NOT NULL, key text NOT NULL,
 ca_certificate text NOT NULL DEFAULT '', ca_key text NOT NULL DEFAULT '',
 hostnames text[] NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL)`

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
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Options: o}, nil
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
// certificate, it generates one for Options.Hostnames.
func (m *Module) Start(ctx context.Context) error {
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
	_, err := m.generate(ctx, Generate{Hostnames: names, Days: 365}, "system")
	return err
}

// TLSConfig is Core's server configuration. Certificates are looked up for
// each handshake, so a new one applies without a restart.
func (m *Module) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		if m.Options.CertFile != "" {
			_ = m.loadFiles(false)
		}
		m.mu.RLock()
		defer m.mu.RUnlock()
		if m.current == nil {
			return nil, errors.New("no certificate")
		}
		return m.current, nil
	}}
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
	m.current, m.leaf, m.stamp, m.err = &pair, leaf, stamp, ""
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
	var certPEM, sealed string
	err := m.DB.QueryRow(ctx, `SELECT certificate,key FROM core_tls`).Scan(&certPEM, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	key, err := m.Vault.Open(sealed)
	if err != nil {
		return err
	}
	pair, leaf, err := parsePair(certPEM, key, time.Time{})
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.current, m.leaf = &pair, leaf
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
	var source, caPEM string
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT source,ca_certificate,hostnames,version,updated_at,updated_by FROM core_tls`).Scan(&source, &caPEM, &s.Hostnames, &s.Version, &at, &s.UpdatedBy)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	if err == nil {
		s.Source, s.UpdatedAt = source, &at
		if b, _ := pem.Decode([]byte(caPEM)); b != nil {
			if ca, err := x509.ParseCertificate(b.Bytes); err == nil {
				s.Authority = describe(ca, 1)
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
		if c.SelfSigned {
			s.Warnings = append(s.Warnings, "Browsers warn about this certificate until its authority is trusted on each device")
		}
	}
	if !m.Options.Enabled {
		s.Warnings = append(s.Warnings, "Core is serving plain HTTP; start it with TLS=on to use this certificate")
	}
	return s, nil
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

// Authority is the local certificate authority's PEM certificate.
func (m *Module) Authority(ctx context.Context) (string, error) {
	var ca string
	err := m.DB.QueryRow(ctx, `SELECT ca_certificate FROM core_tls`).Scan(&ca)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ca == "") {
		return "", errors.New("No certificate authority has been created yet")
	}
	return ca, err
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
	m.current, m.leaf = &pair, leaf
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
		if caKeyPEM, err = m.Vault.Open(sealedCA); err != nil {
			return nil, err
		}
		ca, caKey, err = parseAuthority(caPEM, caKeyPEM)
		if err != nil {
			return nil, err
		}
	}
	now := m.now()
	if ca == nil || now.Add(time.Duration(in.Days)*24*time.Hour).After(ca.NotAfter) {
		if ca, caKey, caPEM, caKeyPEM, err = newAuthority(now); err != nil {
			return nil, err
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
	m.current, m.leaf = &pair, leaf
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

func newAuthority(now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, "", "", err
	}
	id := make([]byte, 4)
	_, _ = rand.Read(id)
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: authorityName + " " + hex.EncodeToString(id), Organization: []string{"WeManageIt"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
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
		sealedCA = m.Vault.Seal(caKeyPEM)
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
			source, certPEM, m.Vault.Seal(keyPEM), caPEM, sealedCA, names, actor)
	case err != nil:
	case actor != "system" && version != current:
		return errVersion
	default:
		_, err = tx.Exec(ctx, `UPDATE core_tls SET source=$1,certificate=$2,key=$3,
 ca_certificate=CASE WHEN $4='' THEN ca_certificate ELSE $4 END, ca_key=CASE WHEN $5='' THEN ca_key ELSE $5 END,
 hostnames=CASE WHEN $1='generated' THEN $6 ELSE hostnames END, version=version+1, updated_at=now(), updated_by=$7`,
			source, certPEM, m.Vault.Seal(keyPEM), caPEM, sealedCA, names, actor)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Run renews a generated certificate that expires within 30 days, keeping
// its hostnames and authority. It checks hourly until ctx ends.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		m.Renew(ctx)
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
