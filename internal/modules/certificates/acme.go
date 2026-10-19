package certificates

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// Certificates from Let's Encrypt (or another ACME authority). Core asks for
// them in the background, answers the authority's tls-alpn-01 challenge on
// its HTTPS port and http-01 on plain HTTP, and keeps serving its
// configured certificate until one arrives, so a name the authority cannot
// reach never breaks access. Failures back off from an hour to a day, to
// stay well inside the authority's rate limits.

const acmeALPN = acme.ALPNProto

const acmeSchema = `CREATE TABLE IF NOT EXISTS core_acme(
 id boolean PRIMARY KEY DEFAULT true CHECK(id),
 enabled boolean NOT NULL DEFAULT false, domains text[] NOT NULL DEFAULT '{}', email text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS core_acme_cache(key text PRIMARY KEY, data text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())`

// ACMEStatus is what Settings shows about automatic certificates.
type ACMEStatus struct {
	// Available is false when Core does not serve HTTPS itself.
	Available bool `json:"available"`
	Enabled   bool `json:"enabled"`
	// Source is "environment" when TLS_ACME_DOMAINS sets it (Settings then
	// cannot change it), else "settings".
	Source    string     `json:"source"`
	Domains   []string   `json:"domains"`
	Email     string     `json:"email"`
	Directory string     `json:"directory"`
	Names     []ACMEName `json:"names"`
	// Suggested is the host of Core's public URL, when it is a public name.
	Suggested string     `json:"suggested,omitempty"`
	Version   int        `json:"version"`
	UpdatedAt *time.Time `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
}

// ACMEName is one name's certificate from the authority.
type ACMEName struct {
	Domain string `json:"domain"`
	// State is waiting, valid or failed.
	State       string     `json:"state"`
	Error       string     `json:"error,omitempty"`
	NotAfter    *time.Time `json:"notAfter,omitempty"`
	NextAttempt *time.Time `json:"nextAttempt,omitempty"`
	// Source names another module's name (status-pages); Core's own
	// names have none.
	Source string `json:"source,omitempty"`
}

// ACMEInput turns automatic certificates on or off in Settings.
type ACMEInput struct {
	Enabled     bool     `json:"enabled"`
	Domains     []string `json:"domains"`
	Email       string   `json:"email"`
	AcceptTerms bool     `json:"acceptTerms"`
	Version     int      `json:"version"`
}

type acmeState struct {
	mu        sync.RWMutex
	manager   *autocert.Manager
	http01    http.Handler
	source    string
	domains   []string
	email     string
	directory string
	names     map[string]*acmeName
	// extra are other modules' names by source; allowed is every name
	// the authority may issue for (Core's and the extra acme ones).
	extra   map[string][]Name
	allowed map[string]bool
}

type acmeName struct {
	cert     *tls.Certificate
	state    string
	err      string
	next     time.Time
	failures int
}

var errACMEEnvironment = errors.New("TLS_ACME_DOMAINS sets Core's automatic certificates; change that variable instead")

// PublicName reports whether name can get a certificate from a public
// authority: a DNS name with a dot, not an IP address or a local-only name.
func PublicName(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if net.ParseIP(name) != nil || !strings.Contains(name, ".") || !hostname.MatchString(name) || strings.HasPrefix(name, "*.") {
		return false
	}
	for _, local := range []string{".local", ".lan", ".home", ".internal", ".localhost", ".test", ".example", ".invalid", ".home.arpa", ".corp", ".intranet"} {
		if strings.HasSuffix(name, local) {
			return false
		}
	}
	return true
}

func acmeDomains(names []string) ([]string, error) {
	out := []string{}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || slices.Contains(out, n) {
			continue
		}
		if !PublicName(n) {
			return nil, errors.New(n + " is not a public DNS name; Let's Encrypt only issues certificates for names it can reach")
		}
		out = append(out, n)
	}
	if len(out) == 0 || len(out) > 10 {
		return nil, errors.New("Give 1–10 public DNS names")
	}
	return out, nil
}

// configureACME loads the ACME settings (the environment wins) and replaces
// the manager when they changed. Certificates already obtained for a name
// that stays are kept.
func (m *Module) configureACME(ctx context.Context) error {
	source, domains, email := "", []string(nil), ""
	if len(m.Options.ACMEDomains) > 0 {
		source, domains, email = "environment", m.Options.ACMEDomains, m.Options.ACMEEmail
	} else {
		var enabled bool
		err := m.DB.QueryRow(ctx, `SELECT enabled,domains,email FROM core_acme`).Scan(&enabled, &domains, &email)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if enabled {
			source = "settings"
		}
	}
	directory := m.Options.ACMEDirectory
	if directory == "" {
		directory = acme.LetsEncryptURL
	}
	a := &m.acme
	a.mu.Lock()
	defer a.mu.Unlock()
	// Other modules' names (status pages' custom domains) use the same
	// authority and account, even when Core's own names do not.
	extra := a.extraACME()
	if !m.Options.Enabled || (source == "" && len(extra) == 0) {
		a.manager, a.http01, a.source, a.domains, a.email, a.directory, a.names, a.allowed = nil, nil, source, domains, email, directory, nil, nil
		return nil
	}
	if source == "" {
		domains = nil
	}
	all := slices.Clone(domains)
	for _, h := range extra {
		if !slices.Contains(all, h) {
			all = append(all, h)
		}
	}
	if a.manager == nil || a.email != email || a.directory != directory {
		// The host policy reads the allowed names on each request, so
		// names can change without a new manager.
		mgr := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: m.acmePolicy, Cache: acmeCache{m},
			Email: email, Client: &acme.Client{DirectoryURL: directory}, RenewBefore: 30 * 24 * time.Hour}
		a.manager, a.http01 = mgr, mgr.HTTPHandler(nil)
	}
	names, allowed := map[string]*acmeName{}, map[string]bool{}
	for _, d := range all {
		allowed[d] = true
		if old := a.names[d]; old != nil && a.directory == directory {
			names[d] = old
		} else {
			names[d] = &acmeName{state: "waiting"}
		}
	}
	a.source, a.domains, a.email, a.directory, a.names, a.allowed = source, domains, email, directory, names, allowed
	return nil
}

// acmePolicy lets the authority issue only for configured names.
func (m *Module) acmePolicy(_ context.Context, host string) error {
	m.acme.mu.RLock()
	defer m.acme.mu.RUnlock()
	if !m.acme.allowed[strings.ToLower(host)] {
		return errors.New("acme: " + host + " is not one of Core's names")
	}
	return nil
}

// acmeCertificate is the authority's certificate for name, when Core has
// a valid one.
func (m *Module) acmeCertificate(name string) *tls.Certificate {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "" {
		return nil
	}
	m.acme.mu.RLock()
	defer m.acme.mu.RUnlock()
	n := m.acme.names[name]
	if n == nil || n.cert == nil || n.cert.Leaf == nil || m.now().After(n.cert.Leaf.NotAfter) {
		return nil
	}
	return n.cert
}

// acmeChallenge answers a tls-alpn-01 validation.
func (m *Module) acmeChallenge(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	m.acme.mu.RLock()
	mgr := m.acme.manager
	m.acme.mu.RUnlock()
	if mgr == nil {
		return nil, errors.New("no ACME challenge pending")
	}
	return mgr.GetCertificate(hello)
}

// ACMEHTTP answers http-01 validations on plain HTTP and passes every other
// request to next.
func (m *Module) ACMEHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/") {
			m.acme.mu.RLock()
			h := m.acme.http01
			m.acme.mu.RUnlock()
			if h != nil {
				h.ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RenewACME asks the authority for every name that is due: new names, names
// whose certificate expires within 30 days, and failed names whose backoff
// has passed. It returns when the attempts finish.
func (m *Module) RenewACME(ctx context.Context) {
	m.acme.mu.RLock()
	mgr := m.acme.manager
	due := []string{}
	now := m.now()
	for d, n := range m.acme.names {
		if !n.next.After(now) {
			due = append(due, d)
		}
	}
	m.acme.mu.RUnlock()
	if mgr == nil {
		return
	}
	slices.Sort(due)
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		// A modern client's hello, so the authority issues an ECDSA certificate.
		cert, err := mgr.GetCertificate(&tls.ClientHelloInfo{ServerName: d, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
			SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256}, SupportedCurves: []tls.CurveID{tls.CurveP256}})
		m.acme.mu.Lock()
		n := m.acme.names[d]
		if n == nil || m.acme.manager != mgr {
			m.acme.mu.Unlock()
			continue
		}
		now := m.now()
		if err == nil && cert != nil && cert.Leaf != nil {
			n.cert, n.state, n.err, n.failures = cert, "valid", "", 0
			// autocert renews within RenewBefore; look again twice a day.
			n.next = now.Add(12 * time.Hour)
		} else {
			if err == nil {
				err = errors.New("the authority returned no certificate")
			}
			n.failures++
			wait := time.Hour << min(n.failures-1, 5)
			n.next, n.err = now.Add(min(wait, 24*time.Hour)), err.Error()
			if n.cert == nil || now.After(n.cert.Leaf.NotAfter) {
				n.state = "failed"
			}
		}
		m.acme.mu.Unlock()
	}
}

// ACMEStatus describes automatic certificates.
func (m *Module) ACMEStatus(ctx context.Context) ACMEStatus {
	s := ACMEStatus{Available: m.Options.Enabled, Domains: []string{}, Names: []ACMEName{}}
	var at time.Time
	var domains []string
	if m.DB.QueryRow(ctx, `SELECT enabled,domains,email,version,updated_at,updated_by FROM core_acme`).Scan(&s.Enabled, &domains, &s.Email, &s.Version, &at, &s.UpdatedBy) == nil {
		s.UpdatedAt, s.Domains = &at, domains
	}
	m.acme.mu.RLock()
	if m.acme.source == "environment" {
		s.Enabled, s.Source, s.Domains, s.Email = true, "environment", m.acme.domains, m.acme.email
	} else {
		s.Source = "settings"
	}
	s.Directory = m.acme.directory
	listed := slices.Clone(m.acme.domains)
	for _, d := range m.acme.extraACME() {
		if !slices.Contains(listed, d) {
			listed = append(listed, d)
		}
	}
	for _, d := range listed {
		n := m.acme.names[d]
		if n == nil {
			continue
		}
		out := ACMEName{Domain: d, State: n.state, Error: n.err}
		if !slices.Contains(m.acme.domains, d) {
			out.Source = "status-pages"
		}
		if n.cert != nil && n.cert.Leaf != nil {
			t := n.cert.Leaf.NotAfter
			out.NotAfter = &t
		}
		if !n.next.IsZero() {
			t := n.next
			out.NextAttempt = &t
		}
		s.Names = append(s.Names, out)
	}
	m.acme.mu.RUnlock()
	if s.Directory == "" {
		s.Directory = m.Options.ACMEDirectory
		if s.Directory == "" {
			s.Directory = acme.LetsEncryptURL
		}
	}
	if m.PublicURL != nil {
		if u, err := url.Parse(m.PublicURL(ctx)); err == nil && PublicName(u.Hostname()) {
			s.Suggested = strings.ToLower(u.Hostname())
		}
	}
	return s
}

// SetACME turns automatic certificates on or off from Settings and asks for
// them at once.
func (m *Module) SetACME(ctx context.Context, in ACMEInput, actor string) (ACMEStatus, error) {
	if len(m.Options.ACMEDomains) > 0 {
		return ACMEStatus{}, errACMEEnvironment
	}
	if !m.Options.Enabled {
		return ACMEStatus{}, errors.New("Core is not serving HTTPS itself; the certificate belongs to the reverse proxy in front of it")
	}
	domains := []string{}
	if in.Enabled {
		var err error
		if domains, err = acmeDomains(in.Domains); err != nil {
			return ACMEStatus{}, err
		}
		if !in.AcceptTerms {
			return ACMEStatus{}, errors.New("Accept the certificate authority's terms of service to use it")
		}
	}
	in.Email = strings.TrimSpace(in.Email)
	if in.Email != "" && (len(in.Email) > 254 || !strings.Contains(in.Email, "@") || strings.ContainsAny(in.Email, " \t\r\n<>")) {
		return ACMEStatus{}, errors.New("Enter a valid email address, or leave it empty")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return ACMEStatus{}, err
	}
	defer tx.Rollback(ctx)
	var current int
	err = tx.QueryRow(ctx, `SELECT version FROM core_acme FOR UPDATE`).Scan(&current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(ctx, `INSERT INTO core_acme(enabled,domains,email,updated_by) VALUES($1,$2,$3,$4)`, in.Enabled, domains, in.Email, actor)
	case err != nil:
	case in.Version != current:
		return ACMEStatus{}, errVersion
	default:
		_, err = tx.Exec(ctx, `UPDATE core_acme SET enabled=$1,domains=$2,email=$3,version=version+1,updated_at=now(),updated_by=$4`, in.Enabled, domains, in.Email, actor)
	}
	if err != nil {
		return ACMEStatus{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ACMEStatus{}, err
	}
	if err = m.configureACME(ctx); err != nil {
		return ACMEStatus{}, err
	}
	// Ask now, in the background: issuance can take a minute.
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		m.RenewACME(ctx)
	}()
	return m.ACMEStatus(ctx), nil
}

// acmeCache keeps the authority's account key and certificates in
// PostgreSQL, sealed with the vault.
type acmeCache struct{ m *Module }

func (c acmeCache) Get(ctx context.Context, key string) ([]byte, error) {
	var sealed string
	err := c.m.DB.QueryRow(ctx, `SELECT data FROM core_acme_cache WHERE key=$1`, key).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, autocert.ErrCacheMiss
	}
	if err != nil {
		return nil, err
	}
	data, err := c.m.Vault.Open(sealed)
	return []byte(data), err
}

func (c acmeCache) Put(ctx context.Context, key string, data []byte) error {
	_, err := c.m.DB.Exec(ctx, `INSERT INTO core_acme_cache(key,data) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET data=EXCLUDED.data, updated_at=now()`, key, c.m.Vault.Seal(string(data)))
	return err
}

func (c acmeCache) Delete(ctx context.Context, key string) error {
	_, err := c.m.DB.Exec(ctx, `DELETE FROM core_acme_cache WHERE key=$1`, key)
	return err
}
