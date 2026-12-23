// Package webanalytics is Web Analytics (docs/WEB-ANALYTICS.md): how many
// people visit a website, what they read and where they come from, without
// cookies and without keeping anything that says who they are.
//
// A visit arrives from the site's script, from its server or from a proxy's
// access log. Its address and user agent are used once, to work out a hash
// with the day's random salt, a country and the families of browser, system
// and device, and are never stored or logged.
//
// Every row belongs to a tenant. The module is open inside tenants
// (internal/tenancy/open.go), so every query names the tenant it reads.
package webanalytics

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

const schema = `CREATE TABLE IF NOT EXISTS web_analytics_sites(id uuid PRIMARY KEY,name text NOT NULL,domains text[] NOT NULL,key text NOT NULL UNIQUE,secret text NOT NULL,
 enabled boolean NOT NULL DEFAULT true,settings jsonb NOT NULL DEFAULT '{}',log_server uuid,log_path text NOT NULL DEFAULT '',reported_at timestamptz,
 revision integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS web_analytics_salts(site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,day date NOT NULL,salt text NOT NULL,PRIMARY KEY(site_id,day));
CREATE TABLE IF NOT EXISTS web_analytics_visits(id uuid PRIMARY KEY,site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,visitor bytea NOT NULL,
 started_at timestamptz NOT NULL,last_at timestamptz NOT NULL,views integer NOT NULL DEFAULT 0,events integer NOT NULL DEFAULT 0,entry text NOT NULL DEFAULT '',exit text NOT NULL DEFAULT '',
 referrer text NOT NULL DEFAULT '',source text NOT NULL DEFAULT '',medium text NOT NULL DEFAULT '',campaign text NOT NULL DEFAULT '',
 country text NOT NULL DEFAULT '',device text NOT NULL DEFAULT '',browser text NOT NULL DEFAULT '',os text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS web_analytics_visits_started ON web_analytics_visits(site_id,started_at);
CREATE INDEX IF NOT EXISTS web_analytics_visits_last ON web_analytics_visits(site_id,last_at);
CREATE INDEX IF NOT EXISTS web_analytics_visits_visitor ON web_analytics_visits(site_id,visitor,last_at);
CREATE TABLE IF NOT EXISTS web_analytics_events(id uuid PRIMARY KEY,site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,
 visit_id uuid NOT NULL REFERENCES web_analytics_visits(id) ON DELETE CASCADE,at timestamptz NOT NULL,kind text NOT NULL CHECK(kind IN ('view','event','outbound','download')),
 path text NOT NULL DEFAULT '',name text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS web_analytics_events_at ON web_analytics_events(site_id,at);
CREATE INDEX IF NOT EXISTS web_analytics_events_visit ON web_analytics_events(visit_id);
CREATE TABLE IF NOT EXISTS web_analytics_usage(site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,month date NOT NULL,events bigint NOT NULL DEFAULT 0,refused bigint NOT NULL DEFAULT 0,PRIMARY KEY(site_id,month));
CREATE TABLE IF NOT EXISTS web_analytics_imported(site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,day date NOT NULL,dimension text NOT NULL,value text NOT NULL,
 visitors bigint NOT NULL DEFAULT 0,visits bigint NOT NULL DEFAULT 0,views bigint NOT NULL DEFAULT 0,PRIMARY KEY(site_id,day,dimension,value));
CREATE TABLE IF NOT EXISTS web_analytics_shares(id uuid PRIMARY KEY,site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,name text NOT NULL,digest text NOT NULL UNIQUE,
 expires_at timestamptz NOT NULL,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS web_analytics_views(id uuid PRIMARY KEY,site_id uuid NOT NULL REFERENCES web_analytics_sites(id) ON DELETE CASCADE,name text NOT NULL,query text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS web_analytics_logs(server_id uuid NOT NULL,path text NOT NULL,cursor text NOT NULL DEFAULT '',state text NOT NULL DEFAULT '',message text NOT NULL DEFAULT '',checked_at timestamptz,PRIMARY KEY(server_id,path));`

// Tables are the module's tables, all tenant-owned.
var Tables = []string{"web_analytics_sites", "web_analytics_salts", "web_analytics_visits", "web_analytics_events", "web_analytics_usage",
	"web_analytics_imported", "web_analytics_shares", "web_analytics_views", "web_analytics_logs"}

// ReadRight lets someone who may not read everything see the analytics of
// every site; ManageRight lets them add and change sites as well.
const (
	ReadRight   = "webanalytics.read"
	ManageRight = "webanalytics.manage"
)

// Module is Web Analytics' server side.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// HoldsRight reports whether the person making r holds a right, with
	// their role inside a tenant.
	HoldsRight func(r *http.Request, right string) bool
	// Country is the country code of an address, or empty.
	Country func(a netip.Addr) string
	// TenantOpen says whether a tenant's work runs (it is not suspended or
	// archived), and Limit how many events a month it may collect; nil is
	// no limit.
	TenantOpen func(ctx context.Context, id tenant.ID) bool
	Limit      func(ctx context.Context, id tenant.ID) *int64
	// ProxyLog reads a server's proxy access log through its agent.
	ProxyLog func(ctx context.Context, server string, in agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error)
	// ServerVisible says whether the person making r may read a server.
	ServerVisible func(r *http.Request, id string) bool
	// Notify sends a site's report to the Alerters.
	Notify func(ctx context.Context, key, title, message string) error

	now   func() time.Time
	rate  limiter
	salts sync.Map // site+day -> []byte
	limit sync.Map // tenant -> allowance
}

// New prepares the tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.webanalytics.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	for _, t := range Tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, `CREATE INDEX IF NOT EXISTS web_analytics_sites_tenant ON web_analytics_sites(tenant_id)`); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, now: time.Now, rate: limiter{hits: map[string]*window{}}}, nil
}

// Register adds the routes for signed-in people.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/web-analytics/sites", m.listSites)
	mux.HandleFunc("POST /api/web-analytics/sites", m.createSite)
	mux.HandleFunc("PUT /api/web-analytics/sites/{id}", m.updateSite)
	mux.HandleFunc("DELETE /api/web-analytics/sites/{id}", m.deleteSite)
	mux.HandleFunc("POST /api/web-analytics/sites/{id}/rotate", m.rotateSite)
	mux.HandleFunc("GET /api/web-analytics/sites/{id}/report", m.siteReport)
	mux.HandleFunc("GET /api/web-analytics/sites/{id}/breakdown", m.siteBreakdown)
	mux.HandleFunc("GET /api/web-analytics/sites/{id}/live", m.siteLive)
	mux.HandleFunc("GET /api/web-analytics/sites/{id}/export", m.siteExport)
	mux.HandleFunc("POST /api/web-analytics/sites/{id}/import", m.importCSV)
	mux.HandleFunc("GET /api/web-analytics/sites/{id}/shares", m.listShares)
	mux.HandleFunc("POST /api/web-analytics/sites/{id}/shares", m.createShare)
	mux.HandleFunc("DELETE /api/web-analytics/sites/{id}/shares/{share}", m.deleteShare)
	mux.HandleFunc("GET /api/web-analytics/sites/{id}/views", m.listViews)
	mux.HandleFunc("POST /api/web-analytics/sites/{id}/views", m.createView)
	mux.HandleFunc("DELETE /api/web-analytics/sites/{id}/views/{view}", m.deleteView)
}

// RegisterPublic adds what visitors' browsers, sites' servers and holders
// of a share link use. It is outside /api, whose browser protection
// refuses requests from other sites, which is what these are.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /hooks/web-analytics/script.js", script)
	mux.HandleFunc("POST /hooks/web-analytics/collect", m.collect)
	mux.HandleFunc("OPTIONS /hooks/web-analytics/collect", preflight)
	mux.HandleFunc("POST /hooks/web-analytics/events", m.serverEvent)
	mux.HandleFunc("GET /hooks/web-analytics/shared/{token}", m.sharedReport)
}

// Start runs the leader's work until ctx ends.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := m.step(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Web Analytics: a round of work failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// step forgets salts and old visits, reads access logs and sends reports.
// It works for every tenant, as the platform.
func (m *Module) step(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(ctx), 5*time.Minute)
	defer cancel()
	now := m.now().UTC()
	m.rate.mu.Lock()
	m.rate.sweep(now)
	m.rate.mu.Unlock()
	// A salt outlives its day only for the deliveries still on their way.
	if _, err := m.DB.Exec(ctx, `DELETE FROM web_analytics_salts WHERE day < $1::date`, now.Add(-saltGrace).Format(time.DateOnly)); err != nil {
		return err
	}
	m.forgetSalts(now)
	return errors.Join(m.forget(ctx, now), m.readLogs(ctx), m.sendReports(ctx, now))
}

// forgetSalts drops the salts of past days from this Core's memory.
func (m *Module) forgetSalts(now time.Time) {
	oldest := now.UTC().Add(-saltGrace).Format(time.DateOnly)
	m.salts.Range(func(k, _ any) bool {
		if k.(saltKey).day < oldest {
			m.salts.Delete(k)
		}
		return true
	})
}

// forget deletes visits past each site's retention, a part at a time.
func (m *Module) forget(ctx context.Context, now time.Time) error {
	sites, err := m.sites(ctx, `true`)
	if err != nil {
		return err
	}
	for _, s := range sites {
		before := now.AddDate(0, -s.KeepMonths, 0)
		if _, err = m.DB.Exec(ctx, `DELETE FROM web_analytics_visits WHERE id IN (SELECT id FROM web_analytics_visits WHERE site_id=$1 AND started_at<$2 LIMIT 20000)`, s.ID, before); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `DELETE FROM web_analytics_imported WHERE site_id=$1 AND day<$2::date`, s.ID, before.Format(time.DateOnly)); err != nil {
			return err
		}
	}
	return nil
}

const saltGrace = 10 * time.Minute

type saltKey struct{ site, day string }

// salt is the random value a site's visitors of a day are hashed with. It
// is made with the day's first visit and sealed in the database, so every
// Core uses the same one.
func (m *Module) salt(ctx context.Context, site string, at time.Time) ([]byte, error) {
	key := saltKey{site, at.UTC().Format(time.DateOnly)}
	if v, ok := m.salts.Load(key); ok {
		return v.([]byte), nil
	}
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return nil, err
	}
	bound := site + ":" + key.day
	if _, err := m.DB.Exec(ctx, `INSERT INTO web_analytics_salts(site_id,day,salt) VALUES($1,$2::date,$3) ON CONFLICT DO NOTHING`, site, key.day, m.Vault.SealBytesFor("webanalytics.salt", bound, fresh)); err != nil {
		return nil, err
	}
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT salt FROM web_analytics_salts WHERE site_id=$1 AND day=$2::date`, site, key.day).Scan(&sealed); err != nil {
		return nil, err
	}
	salt, err := m.Vault.OpenBytesFor("webanalytics.salt", bound, sealed)
	if err != nil {
		return nil, err
	}
	// Every Core forgets older days here; the leader also does in step.
	m.forgetSalts(m.now())
	m.salts.Store(key, salt)
	return salt, nil
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// window counts what happened in a minute.
type window struct {
	from time.Time
	n    int
}

// limiter counts per key and minute, in memory only. Its keys hold
// visitors' addresses, so each is forgotten within two minutes.
type limiter struct {
	mu    sync.Mutex
	hits  map[string]*window
	swept time.Time
}

// network is what an address is limited by: itself, or for IPv6 the /64 a
// single connection gets, so one sender cannot fill the limiter.
func network(address string) string {
	a, err := netip.ParseAddr(address)
	if err != nil || a.Unmap().Is4() {
		return address
	}
	p, _ := a.WithZone("").Prefix(64)
	return p.String()
}

// sweep forgets what is over; the caller holds mu.
func (l *limiter) sweep(now time.Time) {
	if now.Sub(l.swept) < time.Minute {
		return
	}
	l.swept = now
	for k, w := range l.hits {
		if now.Sub(w.from) >= time.Minute {
			delete(l.hits, k)
		}
	}
}

func (l *limiter) allow(key string, most int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	if len(l.hits) > 50_000 {
		return false
	}
	w := l.hits[key]
	if w == nil || now.Sub(w.from) >= time.Minute {
		w = &window{from: now}
		l.hits[key] = w
	}
	w.n++
	return w.n <= most
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}
