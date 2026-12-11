// Package databases watches PostgreSQL and Valkey (or Redis) servers live:
// Core's own, those discovered in managed servers' containers, and those
// an administrator adds by address (docs/DATABASES.md). It only reads:
// nothing here can change a database.
//
// Each monitored instance has one sampler, shared by every viewer. While
// someone watches, it samples every 1 to 5 seconds; otherwise the active
// Core samples it at a background interval (15 seconds by default) so the
// latest state stays known. Samples reach browsers over a server-sent
// event stream.
package databases

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/telemetry/ingest"
)

// Tables (tenant-owned): database_instances and database_settings.
const schema = `CREATE TABLE IF NOT EXISTS database_instances(id uuid PRIMARY KEY,name text NOT NULL,
 engine text NOT NULL CHECK(engine IN ('postgres','valkey','redis')),source text NOT NULL CHECK(source IN ('core','discovered','manual')),
 environment_id text NOT NULL DEFAULT '',container text NOT NULL DEFAULT '',image text NOT NULL DEFAULT '',stack_id text NOT NULL DEFAULT '',
 host text NOT NULL DEFAULT '',port integer NOT NULL DEFAULT 0,through_agent boolean NOT NULL DEFAULT false,allow_private boolean NOT NULL DEFAULT false,
 tls_mode text NOT NULL DEFAULT 'require',dbname text NOT NULL DEFAULT '',username text NOT NULL DEFAULT '',password text NOT NULL DEFAULT '',
 background_seconds integer CHECK(background_seconds IS NULL OR background_seconds BETWEEN 5 AND 300),
 version text NOT NULL DEFAULT '',role text NOT NULL DEFAULT '',last_sample_at timestamptz,last_error text NOT NULL DEFAULT '',
 gone boolean NOT NULL DEFAULT false,seen_at timestamptz,revision integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS database_instances_container ON database_instances(environment_id,container) WHERE source='discovered';
CREATE TABLE IF NOT EXISTS database_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 background_seconds integer NOT NULL DEFAULT 15 CHECK(background_seconds BETWEEN 5 AND 300),revision integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE database_settings ADD COLUMN IF NOT EXISTS long_query_seconds integer NOT NULL DEFAULT 60 CHECK(long_query_seconds BETWEEN 1 AND 86400);
ALTER TABLE database_settings ADD COLUMN IF NOT EXISTS idle_transaction_seconds integer NOT NULL DEFAULT 60 CHECK(idle_transaction_seconds BETWEEN 1 AND 86400);
ALTER TABLE database_settings ADD COLUMN IF NOT EXISTS alert_rules jsonb NOT NULL DEFAULT '{}';
INSERT INTO database_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;`

// Core's own instances have fixed IDs.
const (
	CorePostgresID = "00000000-0000-4000-8000-0000000000d1"
	CoreValkeyID   = "00000000-0000-4000-8000-0000000000d2"
)

// SensitiveRight lets someone who is not an administrator see query text
// and client addresses unmasked.
const SensitiveRight = "databases.sensitive"

// MonitorName is the name the sampler's connections carry: Postgres's
// application_name, and Valkey's client name (which allows no spaces).
const (
	MonitorName       = "WeManageIt Monitor"
	monitorClientName = "wmi-monitor"
)

// Module is the Databases page's server side.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// CoreValkey is Core's own Valkey, nil when Core runs without one.
	CoreValkey *valkey.Options
	// Containers lists a server's containers for discovery; nil leaves
	// discovery off (editions without containers).
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Tunnel opens a connection to a loopback port of a server through
	// its agent (-tunnel), for instances reached "through this server's
	// agent".
	Tunnel func(ctx context.Context, environmentID string, port int) (net.Conn, error)
	// HasRight reports whether a person holds a right.
	HasRight func(ctx context.Context, userID, right string) bool
	// Sockets re-checks live streams' access; platform.Live by default.
	Sockets *platform.Registry
	// Traffic reads a container's network bytes in and out per second from
	// Observe's container metrics; ok is false when there are none. Nil
	// leaves traffic not available.
	Traffic func(ctx context.Context, environmentID, container string) (in, out float64, ok bool, err error)
	// History writes samples to Observe's metrics store (wmi_postgres_*
	// and wmi_valkey_*); nil keeps no history.
	History func(ctx context.Context, environmentID string, b ingest.Batch) error
	// Raise and Resolve open and close database alerts; OpenAlerts lists
	// the keys of open alerts with a prefix. Nil raises none.
	Raise      func(ctx context.Context, e alerts.Event) error
	Resolve    func(ctx context.Context, key, message string) error
	OpenAlerts func(ctx context.Context, prefix string) ([]string, error)
	// MaxFast caps the instances sampled fast at once on this Core.
	MaxFast int
	hub     *hub
	limits  atomic.Pointer[Thresholds]
	rules   atomic.Pointer[AlertRules]
	alerts  alerter
}

// Default thresholds, in seconds.
const (
	defaultLongQuery = 60
	defaultIdleTx    = 60
)

// New prepares the tables and Core's own instances.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.databases.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	host, port := "", 0
	if cc := db.Config().ConnConfig; cc != nil {
		host, port = cc.Host, int(cc.Port)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO database_instances(id,name,engine,source,host,port) VALUES($1,'Core PostgreSQL','postgres','core',$2,$3)
 ON CONFLICT(id) DO UPDATE SET host=EXCLUDED.host,port=EXCLUDED.port`, CorePostgresID, host, port); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, MaxFast: 20, alerts: alerter{raised: map[string]bool{}}}
	m.hub = newHub(m)
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m.loadThresholds(ctx)
	return m, nil
}

// UseCoreValkey records Core's own Valkey (server.go calls it once it
// knows), listing it as an instance; nil marks it gone.
func (m *Module) UseCoreValkey(ctx context.Context, opts *valkey.Options) error {
	m.CoreValkey = opts
	if opts == nil {
		_, err := m.DB.Exec(ctx, `UPDATE database_instances SET gone=true WHERE id=$1`, CoreValkeyID)
		return err
	}
	host, p, _ := net.SplitHostPort(opts.Address)
	port, _ := strconv.Atoi(p)
	_, err := m.DB.Exec(ctx, `INSERT INTO database_instances(id,name,engine,source,host,port) VALUES($1,'Core Valkey','valkey','core',$2,$3)
 ON CONFLICT(id) DO UPDATE SET host=EXCLUDED.host,port=EXCLUDED.port,gone=false`, CoreValkeyID, host, port)
	return err
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/databases", m.list)
	mux.HandleFunc("POST /api/databases", m.create)
	mux.HandleFunc("GET /api/databases/settings", m.getSettings)
	mux.HandleFunc("PUT /api/databases/settings", m.saveSettings)
	mux.HandleFunc("GET /api/databases/{id}", m.get)
	mux.HandleFunc("PUT /api/databases/{id}", m.update)
	mux.HandleFunc("DELETE /api/databases/{id}", m.remove)
	mux.HandleFunc("GET /api/databases/{id}/sample", m.sample)
	mux.HandleFunc("GET /api/databases/{id}/live", m.live)
}

// The monitoring password is write-only: never in the audit trail.
var (
	_ = platform.AuditSecrets("POST /api/databases", "password")
	_ = platform.AuditSecrets("PUT /api/databases/{id}", "password")
)

// Instance is a database server WeManageIt knows. The login's password
// is never returned; hasLogin says whether one is saved.
type Instance struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Engine string `json:"engine"`
	// Source is core (Core's own), discovered (from a container) or manual
	// (added by address).
	Source string `json:"source"`
	// Status is core, monitored, found (discovered, no login yet) or gone
	// (its container is no longer there).
	Status          string     `json:"status"`
	EnvironmentID   string     `json:"environmentId"`
	EnvironmentName string     `json:"environmentName"`
	Container       string     `json:"container"`
	Image           string     `json:"image"`
	StackID         string     `json:"stackId"`
	StackName       string     `json:"stackName"`
	Host            string     `json:"host"`
	Port            int        `json:"port"`
	ThroughAgent    bool       `json:"throughAgent"`
	AllowPrivate    bool       `json:"allowPrivate"`
	TLSMode         string     `json:"tlsMode"`
	Database        string     `json:"database"`
	Username        string     `json:"username"`
	HasLogin        bool       `json:"hasLogin"`
	Background      *int       `json:"backgroundSeconds"`
	BackgroundUsed  int        `json:"backgroundSecondsUsed"`
	Version         string     `json:"version"`
	Role            string     `json:"role"`
	LastSampleAt    *time.Time `json:"lastSampleAt"`
	LastError       string     `json:"lastError"`
	Revision        int        `json:"revision"`
	// Setup is the copy-ready setup for a monitoring login (detail only).
	Setup *Setup `json:"setup,omitempty"`
	// password is the sealed login password, for the sampler.
	password string
}

// Setup is how to make a monitoring login on the database.
type Setup struct {
	Commands []string `json:"commands"`
	Note     string   `json:"note"`
}

const instanceColumns = `SELECT d.id::text,d.name,d.engine,d.source,d.environment_id,COALESCE(e.name,''),d.container,d.image,d.stack_id,COALESCE(s.name,''),
 d.host,d.port,d.through_agent,d.allow_private,d.tls_mode,d.dbname,d.username,d.password,d.background_seconds,st.background_seconds,
 d.version,d.role,d.last_sample_at,d.last_error,d.gone,d.revision
 FROM database_instances d CROSS JOIN database_settings st
 LEFT JOIN environments e ON e.id::text=d.environment_id LEFT JOIN stacks s ON s.id::text=d.stack_id `

func scanInstance(row pgx.Row) (Instance, error) {
	var i Instance
	var gone bool
	err := row.Scan(&i.ID, &i.Name, &i.Engine, &i.Source, &i.EnvironmentID, &i.EnvironmentName, &i.Container, &i.Image, &i.StackID, &i.StackName,
		&i.Host, &i.Port, &i.ThroughAgent, &i.AllowPrivate, &i.TLSMode, &i.Database, &i.Username, &i.password, &i.Background, &i.BackgroundUsed,
		&i.Version, &i.Role, &i.LastSampleAt, &i.LastError, &gone, &i.Revision)
	if err != nil {
		return i, err
	}
	if i.Background != nil {
		i.BackgroundUsed = *i.Background
	}
	// A Valkey without passwords is monitored once a user name (such as
	// default) is saved.
	i.HasLogin = i.password != "" || (i.Engine != "postgres" && i.Username != "")
	switch {
	case i.Source == "core":
		i.Status = "core"
	case gone:
		i.Status = "gone"
	case i.HasLogin:
		i.Status = "monitored"
	default:
		i.Status = "found"
	}
	return i, nil
}

// instances lists every instance, Core's own first.
func (m *Module) instances(ctx context.Context, where string, args ...any) ([]Instance, error) {
	rows, err := m.DB.Query(ctx, instanceColumns+where+` ORDER BY d.source<>'core',lower(d.name),d.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Instance{}
	for rows.Next() {
		i, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (m *Module) instance(ctx context.Context, id string) (Instance, error) {
	if !uuidText.MatchString(id) {
		return Instance{}, pgx.ErrNoRows
	}
	return scanInstance(m.DB.QueryRow(ctx, instanceColumns+`WHERE d.id::text=$1`, id))
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// realAdmin reports whether the request is an administrator's own, not
// one a permission raised.
func realAdmin(r *http.Request) bool {
	_, raised := platform.DelegationFrom(r.Context())
	return platform.CurrentUser(r).Role == "admin" && !raised
}

// sees reports whether the request may read an instance: Core's own are
// for administrators only; the rest pass when authorization let the
// request through (an administrator, or a read permission on it).
func sees(r *http.Request, i Instance) bool {
	return i.Source != "core" || realAdmin(r)
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.instances(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load databases")
		return
	}
	out := []Instance{}
	for _, i := range list {
		if sees(r, i) {
			out = append(out, i)
		}
	}
	fillLists(&out)
	platform.JSON(w, 200, out)
}

// readable loads the request's instance, answering 404 when it is not
// there or the person may not see it.
func (m *Module) readable(w http.ResponseWriter, r *http.Request) (Instance, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return Instance{}, false
	}
	i, err := m.instance(r.Context(), r.PathValue("id"))
	if err != nil || !sees(r, i) {
		platform.Error(w, 404, "Database not found")
		return Instance{}, false
	}
	return i, true
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	i, ok := m.readable(w, r)
	if !ok {
		return
	}
	if realAdmin(r) {
		i.Setup = m.setup(r.Context(), i)
	}
	fillLists(&i)
	platform.JSON(w, 200, i)
}

// Input adds or changes an instance. An empty password keeps the saved
// one; clearLogin removes the login. Core's own instances take only name
// and backgroundSeconds.
type Input struct {
	Name          string `json:"name"`
	Engine        string `json:"engine"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	ThroughAgent  bool   `json:"throughAgent"`
	EnvironmentID string `json:"environmentId"`
	AllowPrivate  bool   `json:"allowPrivate"`
	TLSMode       string `json:"tlsMode"`
	Database      string `json:"database"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearLogin    bool   `json:"clearLogin"`
	// BackgroundSeconds is the background interval (5 to 300); null uses
	// the default in Databases settings.
	BackgroundSeconds *int `json:"backgroundSeconds"`
	Revision          int  `json:"revision"`
}

var (
	pgTLSModes     = []string{"disable", "require", "verify-ca", "verify-full"}
	valkeyTLSModes = []string{"disable", "require", "verify-full"}
	hostPattern    = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,253}$`)
)

func defaultPort(engine string) int {
	if engine == "postgres" {
		return 5432
	}
	return 6379
}

// check validates an input for an instance of engine from source.
func check(in *Input, engine, source string) string {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	in.Username = strings.TrimSpace(in.Username)
	in.Database = strings.TrimSpace(in.Database)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		return "Use a name up to 80 characters"
	case in.BackgroundSeconds != nil && (*in.BackgroundSeconds < 5 || *in.BackgroundSeconds > 300):
		return "Use a background interval from 5 seconds to 5 minutes"
	}
	if source == "core" {
		return ""
	}
	modes := pgTLSModes
	if engine != "postgres" {
		modes = valkeyTLSModes
	}
	if in.TLSMode == "" {
		in.TLSMode = "require"
	}
	if in.Port == 0 {
		in.Port = defaultPort(engine)
	}
	switch {
	case in.ThroughAgent && in.EnvironmentID == "":
		return "Choose the server whose agent connects"
	case !in.ThroughAgent && !hostPattern.MatchString(in.Host):
		return "Enter the host as one name or address"
	case in.Port < 1 || in.Port > 65535:
		return "Enter a port from 1 to 65535"
	case !contains(modes, in.TLSMode):
		return "Choose a TLS mode: " + strings.Join(modes, ", ")
	case len(in.Username) > 128 || strings.ContainsAny(in.Username, "\x00\r\n"):
		return "Use a user name up to 128 characters"
	case len(in.Database) > 128 || strings.ContainsAny(in.Database, "\x00\r\n"):
		return "Use a database name up to 128 characters"
	case len(in.Password) > 512 || strings.ContainsAny(in.Password, "\x00\r\n"):
		return "Use a password up to 512 characters on one line"
	case engine == "postgres" && in.Password != "" && in.Username == "":
		return "Enter the user name of the monitoring login"
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// changeAllowed refuses changes that a permission raised: an instance's
// address and login decide where Core connects, so only administrators
// change them.
func changeAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") {
		return false
	}
	if !realAdmin(r) {
		platform.Error(w, 403, "Changing a database's address, login or settings needs an administrator")
		return false
	}
	return true
}

// agentServer checks that a server exists and has an agent.
func (m *Module) agentServer(ctx context.Context, id string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments e LEFT JOIN agents a ON a.id=e.id WHERE e.id::text=$1 AND (a.id IS NOT NULL OR e.endpoint LIKE 'agent://%'))`, id).Scan(&ok)
	return ok
}

// auditView is what the audit trail records of an instance: never its
// password, only whether it has one.
func auditView(i Instance) map[string]any {
	return map[string]any{"name": i.Name, "engine": i.Engine, "source": i.Source, "host": i.Host, "port": i.Port, "throughAgent": i.ThroughAgent,
		"environmentId": i.EnvironmentID, "allowPrivate": i.AllowPrivate, "tlsMode": i.TLSMode, "database": i.Database, "username": i.Username,
		"hasLogin": i.HasLogin, "backgroundSeconds": i.Background}
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !changeAllowed(w, r) {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Engine != "postgres" && in.Engine != "valkey" && in.Engine != "redis" {
		platform.Error(w, 400, "Choose the engine: postgres, valkey or redis")
		return
	}
	if msg := check(&in, in.Engine, "manual"); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if in.ThroughAgent && !m.agentServer(r.Context(), in.EnvironmentID) {
		platform.Error(w, 400, "Choose a server with an agent")
		return
	}
	if !in.ThroughAgent {
		in.EnvironmentID = ""
	}
	ctx := r.Context()
	id := platform.ID()
	password := ""
	if in.Password != "" {
		password = m.Vault.SealFor(sealPurpose, id, in.Password)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not add the database")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO database_instances(id,name,engine,source,environment_id,host,port,through_agent,allow_private,tls_mode,dbname,username,password,background_seconds)
 VALUES($1,$2,$3,'manual',$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, in.Name, in.Engine, in.EnvironmentID, in.Host, in.Port, in.ThroughAgent, in.AllowPrivate,
		in.TLSMode, in.Database, in.Username, password, in.BackgroundSeconds); err != nil {
		platform.Error(w, 500, "Could not add the database")
		return
	}
	after, err := scanInstance(tx.QueryRow(ctx, instanceColumns+`WHERE d.id::text=$1`, id))
	if err != nil || platform.AuditTx(ctx, tx, r, "databases.add", id, "success", nil, auditView(after)) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not add the database")
		return
	}
	m.hub.changed(id)
	platform.JSON(w, 200, map[string]any{"id": id, "revision": 1})
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	if !changeAllowed(w, r) {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	before, err := m.instance(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Database not found")
		return
	}
	if before.Source == "discovered" {
		// A discovered instance stays on its container's server.
		in.EnvironmentID = before.EnvironmentID
	}
	if msg := check(&in, before.Engine, before.Source); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if before.Source != "core" && in.ThroughAgent && !m.agentServer(ctx, in.EnvironmentID) {
		platform.Error(w, 400, "Choose a server with an agent")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the database")
		return
	}
	defer tx.Rollback(ctx)
	var revision int
	if before.Source == "core" {
		err = tx.QueryRow(ctx, `UPDATE database_instances SET name=$3,background_seconds=$4,revision=revision+1,updated_at=now() WHERE id::text=$1 AND revision=$2 RETURNING revision`,
			before.ID, in.Revision, in.Name, in.BackgroundSeconds).Scan(&revision)
	} else {
		env := in.EnvironmentID
		if !in.ThroughAgent && before.Source == "manual" {
			env = ""
		}
		password := ""
		if in.Password != "" {
			password = m.Vault.SealFor(sealPurpose, before.ID, in.Password)
		}
		err = tx.QueryRow(ctx, `UPDATE database_instances SET name=$3,host=$4,port=$5,through_agent=$6,environment_id=$7,allow_private=$8,tls_mode=$9,dbname=$10,username=CASE WHEN $13 THEN '' ELSE $11 END,
 password=CASE WHEN $13 THEN '' WHEN $12='' THEN password ELSE $12 END,background_seconds=$14,revision=revision+1,updated_at=now(),last_error=CASE WHEN $13 THEN '' ELSE last_error END
 WHERE id::text=$1 AND revision=$2 RETURNING revision`, before.ID, in.Revision, in.Name, in.Host, in.Port, in.ThroughAgent, env, in.AllowPrivate, in.TLSMode,
			in.Database, in.Username, password, in.ClearLogin, in.BackgroundSeconds).Scan(&revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "This database changed since you opened it; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the database")
		return
	}
	after, err := scanInstance(tx.QueryRow(ctx, instanceColumns+`WHERE d.id::text=$1`, before.ID))
	if err != nil || platform.AuditTx(ctx, tx, r, "databases.update", before.ID, "success", auditView(before), auditView(after)) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the database")
		return
	}
	m.hub.changed(before.ID)
	platform.JSON(w, 200, map[string]any{"id": before.ID, "revision": revision})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !changeAllowed(w, r) {
		return
	}
	ctx := r.Context()
	before, err := m.instance(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Database not found")
		return
	}
	if before.Source == "core" || (before.Source == "discovered" && before.Status != "gone") {
		platform.Error(w, 409, "Only databases added by address, and discovered ones whose container is gone, can be removed; remove the login to stop monitoring this one")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the database")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM database_instances WHERE id::text=$1`, before.ID); err != nil ||
		platform.AuditTx(ctx, tx, r, "databases.remove", before.ID, "success", auditView(before), nil) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the database")
		return
	}
	m.hub.changed(before.ID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Settings are the defaults for every instance.
type Settings struct {
	// BackgroundSeconds is how often instances nobody watches are sampled
	// (5 to 300; 15 by default).
	BackgroundSeconds int `json:"backgroundSeconds"`
	// LongQuerySeconds marks active queries running at least this long,
	// IdleTransactionSeconds sessions idle in a transaction at least this
	// long (1 to 86400; 60 by default). 0 in a change keeps the value.
	LongQuerySeconds       int `json:"longQuerySeconds"`
	IdleTransactionSeconds int `json:"idleTransactionSeconds"`
	// AlertRules are the starter alert rules (docs/DATABASES.md#alerts);
	// left out of a change, they stay as they are.
	AlertRules *AlertRules `json:"alertRules,omitempty"`
	Revision   int         `json:"revision"`
	UpdatedBy  string      `json:"updatedBy"`
	UpdatedAt  *time.Time  `json:"updatedAt"`
}

func (m *Module) settings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (Settings, error) {
	var s Settings
	var raw []byte
	err := q.QueryRow(ctx, `SELECT background_seconds,long_query_seconds,idle_transaction_seconds,alert_rules,revision,updated_by,updated_at FROM database_settings`).Scan(&s.BackgroundSeconds, &s.LongQuerySeconds, &s.IdleTransactionSeconds, &raw, &s.Revision, &s.UpdatedBy, &s.UpdatedAt)
	rules := DefaultAlertRules()
	if err == nil {
		_ = json.Unmarshal(raw, &rules)
	}
	s.AlertRules = &rules
	return s, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !changeAllowed(w, r) {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.BackgroundSeconds < 5 || in.BackgroundSeconds > 300 {
		platform.Error(w, 400, "Use a background interval from 5 seconds to 5 minutes")
		return
	}
	if in.LongQuerySeconds < 0 || in.LongQuerySeconds > 86400 || in.IdleTransactionSeconds < 0 || in.IdleTransactionSeconds > 86400 {
		platform.Error(w, 400, "Use thresholds from 1 second to 1 day")
		return
	}
	var rules []byte
	if in.AlertRules != nil {
		if msg := in.AlertRules.check(); msg != "" {
			platform.Error(w, 400, msg)
			return
		}
		rules, _ = json.Marshal(in.AlertRules)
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
	tag, err := tx.Exec(ctx, `UPDATE database_settings SET background_seconds=$2,long_query_seconds=COALESCE(NULLIF($4,0),long_query_seconds),
 idle_transaction_seconds=COALESCE(NULLIF($5,0),idle_transaction_seconds),alert_rules=COALESCE($6::jsonb,alert_rules),revision=revision+1,updated_by=$3,updated_at=now() WHERE revision=$1`,
		in.Revision, in.BackgroundSeconds, platform.CurrentUser(r).Username, in.LongQuerySeconds, in.IdleTransactionSeconds, rules)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload them")
		return
	}
	after, err2 := m.settings(ctx, tx)
	if err != nil || err2 != nil || platform.AuditTx(ctx, tx, r, "databases.settings", "databases", "success",
		settingsAudit(before), settingsAudit(after)) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	m.limits.Store(&Thresholds{LongQuery: time.Duration(after.LongQuerySeconds) * time.Second, IdleInTxLimit: time.Duration(after.IdleTransactionSeconds) * time.Second})
	m.rules.Store(after.AlertRules)
	m.hub.changed("")
	platform.JSON(w, 200, after)
}

// setup is the copy-ready monitoring login setup for an instance.
func (m *Module) setup(ctx context.Context, i Instance) *Setup {
	switch {
	case i.Engine == "postgres" && i.Source == "core":
		var user string
		_ = m.DB.QueryRow(ctx, `SELECT current_user`).Scan(&user)
		return &Setup{Commands: []string{"GRANT pg_monitor TO " + quoteIdent(user) + ";"},
			Note: "Core reads its own database with its own connections. Run this as a superuser so Core can read every session's state; Core does not need to be a superuser."}
	case i.Engine == "postgres":
		return &Setup{Commands: []string{"CREATE ROLE wmi_monitor LOGIN PASSWORD '<password>';", "GRANT pg_monitor TO wmi_monitor;"},
			Note: "Run as a superuser, choosing your own password. pg_monitor lets the login read activity and statistics; it cannot change data."}
	case i.Source == "core":
		return &Setup{Commands: []string{}, Note: "Core reads its own Valkey with its own connection settings."}
	default:
		return &Setup{Commands: []string{"ACL SETUSER wmi_monitor on ><password> " + valkey.MonitorACL},
			Note: "Run with valkey-cli or redis-cli, choosing your own password, then ACL SAVE if the server keeps its users in an ACL file. The user may only run read commands and reaches no keys."}
	}
}

func quoteIdent(s string) string {
	if regexp.MustCompile(`^[a-z_][a-z0-9_]*$`).MatchString(s) {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// sealPurpose binds sealed login passwords to their instance row.
const sealPurpose = "databases.login"

func settingsAudit(s Settings) map[string]any {
	return map[string]any{"backgroundSeconds": s.BackgroundSeconds, "longQuerySeconds": s.LongQuerySeconds, "idleTransactionSeconds": s.IdleTransactionSeconds,
		"alertRules": s.AlertRules}
}

// loadThresholds reads the thresholds from the settings; another Core's
// change arrives with the next background sync.
func (m *Module) loadThresholds(ctx context.Context) {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return
	}
	m.limits.Store(&Thresholds{LongQuery: time.Duration(s.LongQuerySeconds) * time.Second, IdleInTxLimit: time.Duration(s.IdleTransactionSeconds) * time.Second})
	m.rules.Store(s.AlertRules)
}
