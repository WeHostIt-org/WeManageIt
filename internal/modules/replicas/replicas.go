// Package replicas lets several Cores share one database: each registers
// itself, one is active (see platform.Lead) and the standbys forward the
// requests they receive to it, so a load balancer may send traffic to any
// of them.
package replicas

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/version"
)

var migrations = []string{`
CREATE TABLE IF NOT EXISTS core_replicas(
 id text PRIMARY KEY, url text NOT NULL, role text NOT NULL, version text NOT NULL,
 started_at timestamptz NOT NULL, seen_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS core_key_check(
 id boolean PRIMARY KEY DEFAULT true CHECK(id), fingerprint text NOT NULL, created_at timestamptz NOT NULL DEFAULT now())`}

const (
	// beat is how often each Core records that it is alive.
	beat = 5 * time.Second
	// stale is how long a Core may go unseen before it is listed as gone.
	stale = 20 * time.Second
	// forwardedHeader carries a standby's signature for a forwarded request.
	forwardedHeader = "X-WMI-Replica"
)

// Replica is one Core sharing the database.
type Replica struct {
	ID      string    `json:"id"`
	URL     string    `json:"url"`
	Role    string    `json:"role"`
	Version string    `json:"version"`
	Started time.Time `json:"startedAt"`
	Seen    time.Time `json:"seenAt"`
	// Current marks the Core answering this request.
	Current bool `json:"current"`
	// Stale is set when the Core has not been seen for 20 seconds.
	Stale bool `json:"stale"`
}

// List is every Core sharing the database.
type List struct {
	Replicas []Replica `json:"replicas"`
	// Current is the ID of the Core that answered.
	Current string `json:"current"`
	// HighAvailability is set when Core runs with WMI_HA=on.
	HighAvailability bool `json:"highAvailability"`
}

// Module registers this Core and forwards a standby's requests.
type Module struct {
	DB *pgxpool.Pool
	// ID names this Core; URL is where the other Cores reach it.
	ID, URL string
	// Trust reports whether a certificate the active Core presents is
	// Core's own, read from the database (all Cores serve the same one).
	Trust func(ctx context.Context, der []byte) bool

	started time.Time
	// key signs in tests; Core signs with a key derived from the vault.
	key   []byte
	vault *platform.Vault
	proxy *httputil.ReverseProxy

	role atomic.Value
	// written serializes recording the role, so a heartbeat that read the
	// role before a change cannot record it after the change.
	written sync.Mutex

	mu     sync.Mutex
	active string
	looked time.Time
}

// New migrates the replicas tables and checks that this Core's master key
// is the one that sealed the database's secrets: Cores sharing a
// database need the same DATA_DIR/master.key. A different key is an error
// when strict, and only logged otherwise.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, strict bool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.replicas.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='replicas' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('replicas',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	mine := Fingerprint(vault)
	var stored string
	err = tx.QueryRow(ctx, `SELECT fingerprint FROM core_key_check`).Scan(&stored)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(ctx, `INSERT INTO core_key_check(fingerprint) VALUES($1)`, mine)
	case err == nil && stored != mine:
		msg := fmt.Sprintf("This Core's master key (fingerprint %s) is not the one that sealed this database's secrets (fingerprint %s). Every Core sharing a database needs the same DATA_DIR/master.key; copy it from the first Core", mine, stored)
		if strict {
			return nil, errors.New(msg)
		}
		slog.ErrorContext(ctx, "This Core's master key is not the one that sealed this database's secrets. Every Core sharing a database needs the same DATA_DIR/master.key; copy it from the first Core", "fingerprint", mine, "database_fingerprint", stored)
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, ID: platform.ID(), started: time.Now(), vault: vault}
	m.proxy = &httputil.ReverseProxy{
		Rewrite:       m.rewrite,
		FlushInterval: -1,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         netguard.Guard(&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
			// The active Core serves the certificate stored in the
			// database, the same one this Core serves; its address is
			// rarely a name the certificate covers.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, VerifyConnection: m.verify},
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.ErrorContext(r.Context(), "Forwarding to the active Core failed", "method", r.Method, "path", r.URL.Path, "request_id", platform.RequestID(r.Context()), "error", err)
			m.forget()
			unavailable(w)
		},
	}
	return m, nil
}

// Fingerprint identifies the installation's first master key without
// revealing it: it stays when the master key is replaced.
func Fingerprint(vault *platform.Vault) string {
	return hex.EncodeToString(vault.DeriveFirst("master-key-check"))[:16]
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/instance/replicas", m.list)
}

// Run records this Core in core_replicas every 5 seconds until ctx ends,
// then removes it.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(beat)
	defer t.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		m.written.Lock()
		role := m.Role()
		if role == "" {
			role = platform.RoleActive
		}
		_, err := m.DB.Exec(c, `INSERT INTO core_replicas(id,url,role,version,started_at,seen_at) VALUES($1,$2,$3,$4,$5,now())
 ON CONFLICT(id) DO UPDATE SET url=EXCLUDED.url, role=EXCLUDED.role, version=EXCLUDED.version, seen_at=now()`, m.ID, m.URL, role, version.Version, m.started)
		m.written.Unlock()
		if err == nil {
			// A Core that restarted at the same address replaces its old entry.
			_, _ = m.DB.Exec(c, `DELETE FROM core_replicas WHERE seen_at<now()-interval '1 hour' OR (url=$1 AND id<>$2 AND seen_at<now()-$3::interval)`, m.URL, m.ID, stale.String())
		}
		cancel()
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, _ = m.DB.Exec(c, `DELETE FROM core_replicas WHERE id=$1`, m.ID)
			cancel()
			return
		case <-t.C:
		}
	}
}

// Role is this Core's role: active, standby, or "" when it runs alone
// (without WMI_HA).
func (m *Module) Role() string {
	r, _ := m.role.Load().(string)
	return r
}

// SetRole records this Core's role (see platform.Lead), and at once in
// core_replicas: a heartbeat before the first role records an active Core.
func (m *Module) SetRole(r string) {
	m.written.Lock()
	defer m.written.Unlock()
	m.role.Store(r)
	if m.DB != nil && m.ID != "" {
		c, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		_, _ = m.DB.Exec(c, `UPDATE core_replicas SET role=$2 WHERE id=$1`, m.ID, r)
		cancel()
	}
}

// Beat records this Core's role now, so a takeover shows at once.
func (m *Module) Beat(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	m.written.Lock()
	_, _ = m.DB.Exec(c, `UPDATE core_replicas SET role=$2, seen_at=now() WHERE id=$1`, m.ID, m.Role())
	m.written.Unlock()
	m.forget()
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT id,url,role,version,started_at,seen_at,seen_at<now()-$1::interval FROM core_replicas ORDER BY seen_at<now()-$1::interval, role='active' DESC, started_at`, stale.String())
	if err != nil {
		platform.Error(w, 500, "Could not list Core's replicas")
		return
	}
	defer rows.Close()
	out := []Replica{}
	for rows.Next() {
		var p Replica
		if rows.Scan(&p.ID, &p.URL, &p.Role, &p.Version, &p.Started, &p.Seen, &p.Stale) == nil {
			p.Current = p.ID == m.ID
			out = append(out, p)
		}
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not list Core's replicas")
		return
	}
	platform.JSON(w, 200, List{Replicas: out, Current: m.ID, HighAvailability: m.Role() != ""})
}

// Active is the active Core's URL, looked up at most every 2 seconds;
// "" when no active Core was seen recently.
func (m *Module) Active(ctx context.Context) string {
	// A process-wide cache of platform settings: filled as the platform, so a
	// request confined to a tenant never fills it (docs/TENANCY.md, Caches).
	ctx = tenant.AsPlatform(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(m.looked) < 2*time.Second {
		return m.active
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var u string
	err := m.DB.QueryRow(c, `SELECT url FROM core_replicas WHERE role='active' AND id<>$1 AND seen_at>now()-$2::interval ORDER BY seen_at DESC LIMIT 1`, m.ID, stale.String()).Scan(&u)
	if err != nil {
		u = ""
	}
	m.active, m.looked = u, time.Now()
	return u
}

func (m *Module) forget() {
	m.mu.Lock()
	m.looked = time.Time{}
	m.mu.Unlock()
}

func (m *Module) verify(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("the active Core presented no certificate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if m.Trust == nil || !m.Trust(ctx, cs.PeerCertificates[0].Raw) {
		return errors.New("the active Core's certificate is not the one stored in the database")
	}
	return nil
}

// Probes are answered by every Core itself.
func probe(path string) bool {
	return path == "/livez" || path == "/readyz" || path == "/healthz"
}

// Forward sends a standby's requests to the active Core; the active Core
// (or a Core running alone) serves them with next. Requests a standby
// forwards are signed, and the active Core restores their client address
// from the signature (see Accept).
func (m *Module) Forward(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.Role() != platform.RoleStandby || probe(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if m.Active(r.Context()) == "" {
			unavailable(w)
			return
		}
		m.proxy.ServeHTTP(w, r)
	})
}

func (m *Module) rewrite(p *httputil.ProxyRequest) {
	target, err := url.Parse(m.Active(p.In.Context()))
	if err != nil {
		return
	}
	p.SetURL(target)
	p.Out.Host = p.In.Host
	p.Out.Header.Del(forwardedHeader)
	// The proxy drops these; the active Core judges them as this Core
	// would, from the client address in the signature.
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if v := p.In.Header.Values(h); len(v) > 0 {
			p.Out.Header[h] = v
		}
	}
	client := p.In.RemoteAddr
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	scheme := "http"
	if p.In.TLS != nil {
		scheme = "https"
	}
	p.Out.Header.Set(forwardedHeader, strings.Join([]string{m.ID, ts, client, scheme, m.sign(m.ID, ts, client, scheme, p.In.Method, p.In.URL.RequestURI())}, " "))
}

// keys are the ones other Cores may sign with, this Core's own first.
func (m *Module) keys() [][]byte {
	if m.vault == nil {
		return [][]byte{m.key}
	}
	return m.vault.DeriveAccepted("core-replicas")
}

func (m *Module) sign(parts ...string) string { return signWith(m.keys()[0], parts...) }

func signWith(key []byte, parts ...string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(h.Sum(nil))
}

// Accept restores the client address of a request a standby forwarded,
// after checking its signature, so audit entries, rate limits and
// loopback checks see the original client. A request with a bad or old
// signature is refused.
func (m *Module) Accept(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.Header.Get(forwardedHeader)
		if v == "" {
			next.ServeHTTP(w, r)
			return
		}
		f := strings.Split(v, " ")
		if len(f) != 5 {
			platform.Error(w, 400, "Invalid forwarded request")
			return
		}
		ts, err := strconv.ParseInt(f[1], 10, 64)
		age := time.Since(time.Unix(ts, 0))
		signed := false
		for _, key := range m.keys() {
			want := signWith(key, f[0], f[1], f[2], f[3], r.Method, r.URL.RequestURI())
			signed = signed || subtle.ConstantTimeCompare([]byte(want), []byte(f[4])) == 1
		}
		if err != nil || age > time.Minute || age < -time.Minute || !signed {
			platform.Error(w, 403, "The forwarded request's signature is not valid; Cores sharing a database need the same master key")
			return
		}
		r2 := r.Clone(r.Context())
		r2.Header.Del(forwardedHeader)
		r2.RemoteAddr = f[2]
		r2 = r2.WithContext(context.WithValue(r2.Context(), forwardedKey{}, true))
		// Only the scheme matters past the standby; its TLS state stays
		// with the connection the client made.
		if f[3] == "http" {
			r2.TLS = nil
		}
		next.ServeHTTP(w, r2)
	})
}

func unavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	platform.Error(w, 503, "No Core is active right now; a standby takes over within seconds. Try again shortly")
}

// AdvertiseURL is where other Cores reach this one: WMI_ADVERTISE_URL, or
// the listening address with this machine's first non-loopback address
// when it listens on every interface.
func AdvertiseURL(configured, listen string, tlsOn bool) (string, error) {
	if configured != "" {
		u, err := url.Parse(configured)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", errors.New("WMI_ADVERTISE_URL must be an http:// or https:// URL, such as https://10.0.0.5:9387")
		}
		return strings.TrimRight(configured, "/"), nil
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = ""
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() && n.IP.To4() != nil {
				host = n.IP.String()
				break
			}
		}
		if host == "" {
			return "", errors.New("set WMI_ADVERTISE_URL: this machine has no address other Cores can reach")
		}
	}
	scheme := "http"
	if tlsOn {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port), nil
}
