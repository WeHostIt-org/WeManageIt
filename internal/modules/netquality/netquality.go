// Package netquality is Network Quality (docs/NETWORK-QUALITY.md): agents
// started with -network-probes measure latency, loss and jitter to the
// other servers of their groups and to external targets. Core decides who
// measures whom, keeps the history and captures network paths, raises
// alerts, and never sends a probe itself.
//
// Every Core takes results; the leader builds and sends the plans, marks
// links nobody measures, captures paths, raises alerts and rolls history
// up.
package netquality

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
)

// Tables (tenant-owned): netmesh_settings, netmesh_groups, netmesh_hosts,
// netmesh_links, netmesh_minutes, netmesh_hours and netmesh_paths.
const schema = `CREATE TABLE IF NOT EXISTS netmesh_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 raw_days integer NOT NULL DEFAULT 7 CHECK(raw_days BETWEEN 1 AND 30),hour_days integer NOT NULL DEFAULT 90 CHECK(hour_days BETWEEN 7 AND 1100),
 packets_per_second integer NOT NULL DEFAULT 20 CHECK(packets_per_second BETWEEN 1 AND 100),
 path_minutes integer NOT NULL DEFAULT 1440 CHECK(path_minutes BETWEEN 15 AND 10080),
 revision integer NOT NULL DEFAULT 1,updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO netmesh_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS netmesh_groups(id uuid PRIMARY KEY,name text NOT NULL,description text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true,
 topology text NOT NULL CHECK(topology IN ('full','hub','custom')),members uuid[] NOT NULL DEFAULT '{}',tags text[] NOT NULL DEFAULT '{}',
 hubs uuid[] NOT NULL DEFAULT '{}',pairs jsonb NOT NULL DEFAULT '[]',targets jsonb NOT NULL DEFAULT '[]',
 method text NOT NULL CHECK(method IN ('icmp','tcp','udp')),port integer NOT NULL DEFAULT 0,interval_s integer NOT NULL,count integer NOT NULL,
 size integer NOT NULL,timeout_ms integer NOT NULL,prefer text NOT NULL DEFAULT 'private' CHECK(prefer IN ('private','public')),max_links integer NOT NULL,
 warn_rtt_ms double precision NOT NULL,warn_loss double precision NOT NULL,warn_jitter_ms double precision NOT NULL,
 breaches integer NOT NULL,recoveries integer NOT NULL,alerts boolean NOT NULL,capture_paths boolean NOT NULL,
 echo_key text NOT NULL,possible integer NOT NULL DEFAULT 0,revision integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS netmesh_hosts(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 addresses text[] NOT NULL DEFAULT '{}',address_override text NOT NULL DEFAULT '',echo_port integer NOT NULL DEFAULT 0,problem text NOT NULL DEFAULT '',
 plan_version integer NOT NULL DEFAULT 0,plan_digest text NOT NULL DEFAULT '',running_plan integer NOT NULL DEFAULT 0,plan_error text NOT NULL DEFAULT '',
 stretched boolean NOT NULL DEFAULT false,packets_per_second double precision NOT NULL DEFAULT 0,last_results timestamptz);
CREATE TABLE IF NOT EXISTS netmesh_links(id uuid PRIMARY KEY,group_id uuid NOT NULL REFERENCES netmesh_groups(id) ON DELETE CASCADE,
 source uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,target uuid REFERENCES environments(id) ON DELETE CASCADE,target_name text NOT NULL DEFAULT '',
 address text NOT NULL DEFAULT '',method text NOT NULL,port integer NOT NULL DEFAULT 0,interval_s integer NOT NULL,count integer NOT NULL,
 active boolean NOT NULL DEFAULT true,state text NOT NULL DEFAULT 'unknown' CHECK(state IN ('unknown','ok','degraded','down','unreachable')),
 since timestamptz NOT NULL DEFAULT now(),problem text NOT NULL DEFAULT '',error text NOT NULL DEFAULT '',answered boolean NOT NULL DEFAULT false,
 last_at timestamptz,recent jsonb NOT NULL DEFAULT '[]',bad integer NOT NULL DEFAULT 0,good integer NOT NULL DEFAULT 0,
 path_due text NOT NULL DEFAULT '',path_at timestamptz,baseline_at timestamptz,left_at timestamptz,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS netmesh_links_group ON netmesh_links(group_id);
CREATE INDEX IF NOT EXISTS netmesh_links_source ON netmesh_links(source);
CREATE INDEX IF NOT EXISTS netmesh_links_target ON netmesh_links(target);
CREATE TABLE IF NOT EXISTS netmesh_minutes(link_id uuid NOT NULL REFERENCES netmesh_links(id) ON DELETE CASCADE,at timestamptz NOT NULL,
 sent integer NOT NULL,received integer NOT NULL,min_us integer NOT NULL,avg_us integer NOT NULL,p50_us integer NOT NULL,p95_us integer NOT NULL,
 max_us integer NOT NULL,jitter_us integer NOT NULL,PRIMARY KEY(link_id,at));
CREATE INDEX IF NOT EXISTS netmesh_minutes_at ON netmesh_minutes(at);
CREATE TABLE IF NOT EXISTS netmesh_hours(link_id uuid NOT NULL REFERENCES netmesh_links(id) ON DELETE CASCADE,at timestamptz NOT NULL,
 sent integer NOT NULL,received integer NOT NULL,min_us integer NOT NULL,avg_us integer NOT NULL,p50_us integer NOT NULL,p95_us integer NOT NULL,
 max_us integer NOT NULL,jitter_us integer NOT NULL,PRIMARY KEY(link_id,at));
CREATE INDEX IF NOT EXISTS netmesh_hours_at ON netmesh_hours(at);
CREATE TABLE IF NOT EXISTS netmesh_paths(id uuid PRIMARY KEY,link_id uuid NOT NULL REFERENCES netmesh_links(id) ON DELETE CASCADE,at timestamptz NOT NULL,
 reason text NOT NULL CHECK(reason IN ('baseline','degraded','recovered','manual')),address text NOT NULL,reached boolean NOT NULL,hops jsonb NOT NULL,error text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS netmesh_paths_link ON netmesh_paths(link_id,at DESC);`

// ManageRight lets someone who is not an administrator set groups,
// addresses and settings, and capture paths.
const ManageRight = "netmesh.manage"

// MaxLinks is the most links (directions) a group may have.
const MaxLinks = 2000

// AgentLink connects the module to the agents module.
type AgentLink struct {
	Online func(ctx context.Context, id string) bool
	Call   func(ctx context.Context, id, kind string, body []byte) ([]byte, error)
	// Peers are the addresses agents connected to Core from directly.
	Peers func(ctx context.Context) map[string]string
}

// Module is the Network Quality page's server side.
type Module struct {
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Agents AgentLink
	// HasRight reports whether a person holds a right.
	HasRight func(ctx context.Context, userID, right string) bool
	// History writes rounds to Observe's metrics store (wmi_netmesh_*);
	// nil keeps them only here.
	History func(ctx context.Context, environmentID string, b ingest.Batch) error
	// Raise and Resolve open and close alerts; OpenAlerts lists the keys
	// of open alerts with a prefix. Nil raises none.
	Raise      func(ctx context.Context, e alerts.Event) error
	Resolve    func(ctx context.Context, key, message string) error
	OpenAlerts func(ctx context.Context, prefix string) ([]string, error)

	now       func() time.Time
	limiter   limiter
	sent      map[string]time.Time
	sending   sync.Map
	capturing atomic.Bool
	purged    time.Time
	wake      chan struct{}
	// jobs are the plans and path captures under way; tests wait for them.
	jobs sync.WaitGroup
}

// New prepares the tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.netquality.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, now: time.Now, sent: map[string]time.Time{}, wake: make(chan struct{}, 1)}, nil
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/network-quality", m.overview)
	mux.HandleFunc("GET /api/network-quality/groups", m.listGroups)
	mux.HandleFunc("POST /api/network-quality/groups", m.createGroup)
	mux.HandleFunc("POST /api/network-quality/preview", m.previewGroup)
	mux.HandleFunc("PUT /api/network-quality/groups/{id}", m.updateGroup)
	mux.HandleFunc("DELETE /api/network-quality/groups/{id}", m.deleteGroup)
	mux.HandleFunc("GET /api/network-quality/links", m.listLinks)
	mux.HandleFunc("GET /api/network-quality/links/{id}", m.getLink)
	mux.HandleFunc("GET /api/network-quality/links/{id}/history", m.linkHistory)
	mux.HandleFunc("GET /api/network-quality/links/{id}/paths", m.linkPaths)
	mux.HandleFunc("POST /api/network-quality/links/{id}/trace", m.traceLink)
	mux.HandleFunc("GET /api/network-quality/matrix", m.matrix)
	mux.HandleFunc("GET /api/network-quality/hosts", m.listHosts)
	mux.HandleFunc("PUT /api/network-quality/hosts/{id}", m.updateHost)
	mux.HandleFunc("GET /api/network-quality/settings", m.getSettings)
	mux.HandleFunc("PUT /api/network-quality/settings", m.saveSettings)
}

// tick is how often the leader brings plans, alerts and paths up to date.
const tick = 15 * time.Second

// Start runs the leader's work until ctx ends.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			if err := m.step(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Network Quality: could not bring plans and alerts up to date", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-m.wake:
			}
		}
	}()
}

// changed asks the leader (when it is this Core) to work now.
func (m *Module) changed() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Module) step(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	plans, err := m.buildPlans(ctx)
	if err != nil {
		return err
	}
	m.sendPlans(ctx, plans)
	if err := m.markSilent(ctx); err != nil {
		return err
	}
	if err := m.reconcileAlerts(ctx); err != nil {
		return err
	}
	m.capturePaths(ctx)
	return m.rollUp(ctx)
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// querier is a pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Settings are the page's settings.
type Settings struct {
	// RawDays keeps each minute (1 to 30, default 7), HourDays each hour
	// (7 to 1100, default 90) and captured paths.
	RawDays  int `json:"rawDays"`
	HourDays int `json:"hourDays"`
	// PacketsPerSecond bounds what each server sends (1 to 100, default
	// 20): past it, its links are measured less often.
	PacketsPerSecond int `json:"packetsPerSecond"`
	// PathMinutes is how often the path of a healthy link is taken again,
	// to compare with (15 to 10080, default 1440).
	PathMinutes int       `json:"pathMinutes"`
	Revision    int       `json:"revision"`
	UpdatedBy   string    `json:"updatedBy"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (m *Module) settings(ctx context.Context, q querier) (Settings, error) {
	var s Settings
	err := q.QueryRow(ctx, `SELECT raw_days,hour_days,packets_per_second,path_minutes,revision,updated_by,updated_at FROM netmesh_settings`).
		Scan(&s.RawDays, &s.HourDays, &s.PacketsPerSecond, &s.PathMinutes, &s.Revision, &s.UpdatedBy, &s.UpdatedAt)
	return s, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	switch {
	case in.RawDays < 1 || in.RawDays > 30:
		platform.Error(w, 400, "Keep each minute for 1 to 30 days")
		return
	case in.HourDays < 7 || in.HourDays > 1100:
		platform.Error(w, 400, "Keep each hour for 7 to 1100 days")
		return
	case in.PacketsPerSecond < 1 || in.PacketsPerSecond > 100:
		platform.Error(w, 400, "Allow 1 to 100 packets a second from each server")
		return
	case in.PathMinutes < 15 || in.PathMinutes > 10080:
		platform.Error(w, 400, "Take paths again every 15 minutes to 7 days")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.settings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	tag, err := tx.Exec(ctx, `UPDATE netmesh_settings SET raw_days=$2,hour_days=$3,packets_per_second=$4,path_minutes=$5,updated_by=$6,revision=revision+1,updated_at=now() WHERE revision=$1`,
		in.Revision, in.RawDays, in.HourDays, in.PacketsPerSecond, in.PathMinutes, platform.CurrentUser(r).Username)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload them")
		return
	}
	after, err2 := m.settings(ctx, tx)
	if errors.Join(err, err2) != nil || platform.AuditTx(ctx, tx, r, "netmesh.settings", "network-quality", "success", before, after) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	m.changed()
	platform.JSON(w, 200, after)
}
