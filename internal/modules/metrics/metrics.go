// Package metrics serves Core's Prometheus metrics at /metrics and the
// settings that control who may scrape them: off until an administrator
// turns them on, and then only with a scrape token, optionally from this
// machine without one, and optionally only from listed networks.
package metrics

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/metrics"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// Settings decide whether /metrics answers and to whom.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Loopback lets scrapes from this machine (127.0.0.1 or ::1, without
	// forwarding headers) in without the token.
	Loopback bool `json:"loopback"`
	// Networks, when not empty, limit scrapes to these CIDR ranges, with or
	// without the token.
	Networks []string `json:"networks"`
	// HasToken reports that a scrape token was issued; it is shown once.
	HasToken bool       `json:"hasToken"`
	IssuedAt *time.Time `json:"issuedAt"`
	// LastScrape is when this Core last answered a scrape, and from where.
	LastScrape     *time.Time `json:"lastScrape"`
	LastScrapeFrom string     `json:"lastScrapeFrom"`
	Version        int        `json:"version"`
}

// SettingsInput changes the settings; version must be the current one.
type SettingsInput struct {
	Enabled  bool     `json:"enabled"`
	Loopback bool     `json:"loopback"`
	Networks []string `json:"networks"`
	Version  int      `json:"version"`
}

// Token is a new scrape token, shown once.
type Token struct {
	Token    string   `json:"token"`
	Settings Settings `json:"settings"`
}

// stored is the settings row: the token only as its SHA-256 digest.
type stored struct {
	Enabled   bool       `json:"enabled"`
	Loopback  bool       `json:"loopback"`
	Networks  []string   `json:"networks"`
	TokenHash string     `json:"tokenHash"`
	IssuedAt  *time.Time `json:"issuedAt"`
	Version   int        `json:"version"`
}

// Module owns the registry and the metrics Core records as it works.
type Module struct {
	DB       *pgxpool.Pool
	Registry *metrics.Registry

	requests  *metrics.Counter
	durations *metrics.Histogram
	active    int64
	activeMu  sync.Mutex
	finished  *metrics.Counter
	runtimes  *metrics.Histogram
	backups   *metrics.Counter
	scrapes   *metrics.Counter

	mu       sync.Mutex
	cache    *stored
	cachedAt time.Time
	last     time.Time
	lastFrom string
}

// New registers Core's metrics and the settings row.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	if _, err := db.Exec(ctx, `INSERT INTO settings(key,value) VALUES('metrics','{"enabled":false,"loopback":false,"networks":[],"tokenHash":"","version":1}') ON CONFLICT DO NOTHING`); err != nil {
		return nil, err
	}
	r := metrics.New()
	m := &Module{DB: db, Registry: r,
		requests:  r.Counter("wmi_http_requests_total", "HTTP requests Core answered, by route pattern and status code.", "route", "code"),
		durations: r.Histogram("wmi_http_request_duration_seconds", "Time Core took to answer HTTP requests, by route pattern.", metrics.DurationBuckets, "route"),
		finished:  r.Counter("wmi_executions_finished_total", "Executions that ended, by kind, final state and where they ran (core or worker).", "kind", "state", "where"),
		runtimes:  r.Histogram("wmi_execution_duration_seconds", "How long executions ran, by kind and where they ran.", metrics.DurationBuckets, "kind", "where"),
		backups:   r.Counter("wmi_backup_runs_total", "Backup policy runs that ended, by outcome (succeeded, partial, failed or cancelled).", "outcome"),
		scrapes:   r.Counter("wmi_metrics_scrapes_total", "Scrapes of /metrics, by result (ok, denied).", "result"),
	}
	r.Collect(metrics.Runtime)
	r.Collect(func(context.Context) []metrics.Sample {
		m.activeMu.Lock()
		n := m.active
		m.activeMu.Unlock()
		return []metrics.Sample{
			{Name: "wmi_build_info", Help: "The running WeManageIt version.", Labels: []string{"version", version.Version}, Value: 1},
			{Name: "wmi_http_requests_in_flight", Help: "HTTP requests Core is answering now.", Value: float64(n)},
		}
	})
	r.Collect(m.pool)
	r.Collect(m.executions)
	r.Collect(m.agents)
	r.Collect(m.workers)
	r.Collect(m.backupPolicies)
	r.Collect(m.flows)
	return m, nil
}

// Execution records an execution's end (jobs.Module.Observe).
func (m *Module) Execution(kind, state string, took time.Duration, remote bool) {
	where := "core"
	if remote {
		where = "worker"
	}
	m.finished.Inc(kind, state, where)
	if took >= 0 {
		m.runtimes.Observe(took.Seconds(), kind, where)
	}
}

// BackupRun records a backup run's outcome (backuppolicies.Module.RunEnded).
func (m *Module) BackupRun(status string) { m.backups.Inc(status) }

// Instrument counts and times every request next answers. route names a
// request's route pattern (such as "GET /api/jobs/{id}"), so labels stay
// bounded by the routes Core has, not by the paths people request.
func (m *Module) Instrument(next http.Handler, route func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		m.activeMu.Lock()
		m.active++
		m.activeMu.Unlock()
		rec := &recorder{ResponseWriter: w}
		defer func() {
			m.activeMu.Lock()
			m.active--
			m.activeMu.Unlock()
			p := route(r)
			if p == "" {
				p = "unmatched"
			}
			// A hijacked connection (a WebSocket) is counted once it ends,
			// but its lifetime is not a response time.
			if rec.hijacked {
				m.requests.Inc(p, "101")
				return
			}
			code := rec.status
			if code == 0 {
				code = 200
			}
			m.requests.Inc(p, strconv.Itoa(code))
			m.durations.Observe(time.Since(start).Seconds(), p)
		}()
		next.ServeHTTP(rec, r)
	})
}

// Register adds the settings API and /metrics.
func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/metrics/settings", m.getSettings)
	private.HandleFunc("PUT /api/metrics/settings", m.putSettings)
	private.HandleFunc("POST /api/metrics/token", m.issueToken)
	private.HandleFunc("DELETE /api/metrics/token", m.revokeToken)
	private.HandleFunc("GET /api/metrics/preview", m.preview)
	public.HandleFunc("GET /metrics", m.scrape)
}

func (m *Module) load(ctx context.Context) (stored, error) {
	var raw []byte
	var s stored
	if err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='metrics'`).Scan(&raw); err != nil {
		return s, err
	}
	err := json.Unmarshal(raw, &s)
	if s.Networks == nil {
		s.Networks = []string{}
	}
	return s, err
}

// current is the settings for scrapes, read from the database at most
// every few seconds so a busy scraper does not take pool connections.
func (m *Module) current(ctx context.Context) (stored, error) {
	m.mu.Lock()
	if m.cache != nil && time.Since(m.cachedAt) < 5*time.Second {
		s := *m.cache
		m.mu.Unlock()
		return s, nil
	}
	m.mu.Unlock()
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	s, err := m.load(c)
	if err != nil {
		return s, err
	}
	m.mu.Lock()
	m.cache, m.cachedAt = &s, time.Now()
	m.mu.Unlock()
	return s, nil
}

func (m *Module) forget() {
	m.mu.Lock()
	m.cache = nil
	m.mu.Unlock()
}

func (m *Module) view(s stored) Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := Settings{Enabled: s.Enabled, Loopback: s.Loopback, Networks: s.Networks, HasToken: s.TokenHash != "", IssuedAt: s.IssuedAt, Version: s.Version, LastScrapeFrom: m.lastFrom}
	if !m.last.IsZero() {
		t := m.last
		out.LastScrape = &t
	}
	return out
}

// save replaces the settings when their version is still expected.
func (m *Module) save(ctx context.Context, s *stored, expected int) (bool, error) {
	s.Version = expected + 1
	raw, _ := json.Marshal(s)
	tag, err := m.DB.Exec(ctx, `UPDATE settings SET value=$1 WHERE key='metrics' AND (value->>'version')::int=$2`, raw, expected)
	m.forget()
	return err == nil && tag.RowsAffected() == 1, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the metrics settings")
		return
	}
	platform.JSON(w, 200, m.view(s))
}

// Networks checks CIDR ranges (a bare address is one host) and returns
// them in canonical form.
func Networks(in []string) ([]string, error) {
	out := []string{}
	if len(in) > 32 {
		return nil, errors.New("List at most 32 networks")
	}
	for _, n := range in {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !strings.Contains(n, "/") {
			ip := net.ParseIP(n)
			if ip == nil {
				return nil, errors.New(n + " is not an IP address or CIDR range")
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			n += "/" + strconv.Itoa(bits)
		}
		_, ipnet, err := net.ParseCIDR(n)
		if err != nil {
			return nil, errors.New(n + " is not an IP address or CIDR range")
		}
		out = append(out, ipnet.String())
	}
	return out, nil
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	networks, err := Networks(in.Networks)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the metrics settings")
		return
	}
	if in.Enabled && s.TokenHash == "" && !in.Loopback {
		platform.Error(w, 400, "Issue a scrape token, or allow scrapes from this machine, before turning metrics on")
		return
	}
	s.Enabled, s.Loopback, s.Networks = in.Enabled, in.Loopback, networks
	ok, err := m.save(r.Context(), &s, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the metrics settings")
		return
	}
	if !ok {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "metrics.settings", "metrics", "success")
	m.getSettings(w, r)
}

// newToken makes a scrape token and its digest.
func newToken() (string, string) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	t := "wmm_" + hex.EncodeToString(b)
	return t, digest(t)
}

func digest(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (m *Module) issueToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the metrics settings")
		return
	}
	token, hash := newToken()
	now := time.Now().UTC()
	s.TokenHash, s.IssuedAt = hash, &now
	if ok, err := m.save(r.Context(), &s, s.Version); err != nil || !ok {
		platform.Error(w, 409, "The settings changed; try again")
		return
	}
	platform.Audit(m.DB, r, "metrics.token.issue", "metrics", "success")
	platform.JSON(w, 200, Token{Token: token, Settings: m.view(s)})
}

func (m *Module) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the metrics settings")
		return
	}
	s.TokenHash, s.IssuedAt = "", nil
	// Without a token, only this machine can scrape; with that off too,
	// metrics stop.
	if !s.Loopback {
		s.Enabled = false
	}
	if ok, err := m.save(r.Context(), &s, s.Version); err != nil || !ok {
		platform.Error(w, 409, "The settings changed; try again")
		return
	}
	platform.Audit(m.DB, r, "metrics.token.revoke", "metrics", "success")
	m.getSettings(w, r)
}

// preview shows administrators exactly what a scrape returns.
func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.write(w, r)
}

func (m *Module) write(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", metrics.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	_ = m.Registry.Write(ctx, w)
}

// Allowed decides whether a scrape may read metrics: on, from an allowed
// network, and with the token or from this machine when that is allowed.
func Allowed(s stored, remote string, h http.Header) bool {
	if !s.Enabled {
		return false
	}
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if len(s.Networks) > 0 {
		in := false
		for _, n := range s.Networks {
			if _, ipnet, err := net.ParseCIDR(n); err == nil && ipnet.Contains(ip) {
				in = true
			}
		}
		if !in {
			return false
		}
	}
	if s.TokenHash != "" {
		if t, ok := strings.CutPrefix(h.Get("Authorization"), "Bearer "); ok &&
			subtle.ConstantTimeCompare([]byte(digest(strings.TrimSpace(t))), []byte(s.TokenHash)) == 1 {
			return true
		}
	}
	// A reverse proxy on this machine forwards requests from anywhere, so
	// forwarded requests never count as local.
	forwarded := h.Get("X-Forwarded-For") != "" || h.Get("Forwarded") != "" || h.Get("X-Real-Ip") != ""
	return s.Loopback && ip.IsLoopback() && !forwarded
}

func (m *Module) scrape(w http.ResponseWriter, r *http.Request) {
	s, err := m.current(r.Context())
	if err != nil {
		platform.Error(w, 503, "Could not read the metrics settings")
		return
	}
	if !s.Enabled {
		// Off looks like any unknown path.
		platform.Error(w, 404, "Route not found")
		return
	}
	if !Allowed(s, r.RemoteAddr, r.Header) {
		m.scrapes.Inc("denied")
		w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
		platform.Error(w, 401, "A valid scrape token is required")
		return
	}
	m.scrapes.Inc("ok")
	m.mu.Lock()
	m.last, m.lastFrom = time.Now().UTC(), r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		m.lastFrom = host
	}
	m.mu.Unlock()
	m.write(w, r)
}
