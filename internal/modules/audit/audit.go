// Package audit owns the audit trail: write-ahead records of every API
// operation, failed sign-ins and refused requests, a keyed hash chain that
// makes changes to recorded history evident, filtering and export, and
// forwarding to syslog and SIEM collectors.
//
// Modules keep writing their own entries (platform.Audit, platform.AuditTx
// or plain INSERTs); this module seals every entry, whoever wrote it.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE audit_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),retention_days integer NOT NULL DEFAULT 0 CHECK(retention_days BETWEEN 0 AND 3650),
 record_reads boolean NOT NULL DEFAULT true,anchor_seq bigint NOT NULL DEFAULT 0,anchor_digest text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
INSERT INTO audit_settings(singleton) VALUES(true);
CREATE TABLE audit_destinations(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL CHECK(kind IN ('syslog','http')),address text NOT NULL,
 transport text NOT NULL DEFAULT '',format text NOT NULL,ca text NOT NULL DEFAULT '',header_name text NOT NULL DEFAULT '',header_value text NOT NULL DEFAULT '',
 categories text[] NOT NULL DEFAULT '{}',sources text[] NOT NULL DEFAULT '{audit}',enabled boolean NOT NULL DEFAULT true,
 audit_cursor bigint NOT NULL DEFAULT 0,log_cursor bigint NOT NULL DEFAULT 0,last_success timestamptz,last_error text NOT NULL DEFAULT '',failures integer NOT NULL DEFAULT 0,
 retry_at timestamptz,version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX audit_destinations_name ON audit_destinations(lower(name));
INSERT INTO module_migrations VALUES('audit',1);`

// schemaV2 keys the anchor and tracks which redaction rules stored entries
// have been through.
const schemaV2 = `
ALTER TABLE audit_settings ADD COLUMN anchor_mac text NOT NULL DEFAULT '',ADD COLUMN redaction_version integer NOT NULL DEFAULT 0;
INSERT INTO module_migrations VALUES('audit',2);`

// Operation is an API operation, to name what a request called.
type Operation struct{ Method, Path, Title string }

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Operations lists the API catalog, to record each request's operation.
	Operations func() []Operation
	// QueryFilter rewrites a request's recorded query parameters (search
	// redacts the text people search for, or leaves it out).
	QueryFilter func(ctx context.Context, path string, query map[string]any)
	started     time.Time
	wake        chan struct{}
	ops         func() []Operation
	limits      limiter
	// dial is replaced in tests.
	client *http.Client
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.audit.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='audit' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='audit' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaV2); err != nil {
			return nil, err
		}
		// The anchor in place now is trusted once; from here on only the
		// master key can move it.
		var seq int64
		var digest string
		if err = tx.QueryRow(ctx, `SELECT anchor_seq,anchor_digest FROM audit_settings`).Scan(&seq, &digest); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `UPDATE audit_settings SET anchor_mac=$1`, anchorMAC(vault.Derive(chainPurpose), seq, digest)); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='audit' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, segmentSchema); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, started: time.Now(), wake: make(chan struct{}, 1), client: &http.Client{Timeout: 15 * time.Second}}
	m.ops = sync.OnceValue(func() []Operation {
		if m.Operations == nil {
			return nil
		}
		return m.Operations()
	})
	return m, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/audit", m.list)
	mux.HandleFunc("GET /api/audit/facets", m.facets)
	mux.HandleFunc("GET /api/audit/export", m.export)
	mux.HandleFunc("GET /api/audit/verify", m.verifyHTTP)
	mux.HandleFunc("GET /api/audit/settings", m.getSettings)
	mux.HandleFunc("PUT /api/audit/settings", m.saveSettings)
	mux.HandleFunc("GET /api/audit/destinations", m.destinations)
	mux.HandleFunc("POST /api/audit/destinations", m.saveDestination)
	mux.HandleFunc("PUT /api/audit/destinations/{id}", m.saveDestination)
	mux.HandleFunc("DELETE /api/audit/destinations/{id}", m.removeDestination)
	mux.HandleFunc("POST /api/audit/destinations/{id}/test", m.testDestination)
}

// TakeOver sets the time before which requests still marked started
// were cut off: when a standby becomes the active Core, the moment it
// took over. Call it before Run.
func (m *Module) TakeOver(at time.Time) { m.started = at }

// Run marks requests cut off by a restart, brings stored entries up to the
// current redaction rules, then seals new entries, forwards them, exports
// signed chain heads and applies retention until ctx ends.
func (m *Module) Run(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `UPDATE audit SET outcome='interrupted' WHERE outcome='started' AND created_at<$1`, m.started)
	if _, err := m.Reredact(ctx); err != nil {
		slog.ErrorContext(ctx, "Audit: stored entries were not re-redacted", "error", err)
	}
	seal := time.NewTicker(2 * time.Second)
	defer seal.Stop()
	forward := time.NewTicker(5 * time.Second)
	defer forward.Stop()
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			_, _ = m.Seal(ctx)
		case <-seal.C:
			_, _ = m.Seal(ctx)
		case <-forward.C:
			m.Forward(ctx)
		case <-hourly.C:
			_, _ = m.Prune(ctx)
			_, _ = m.Interrupt(ctx)
			if _, err := m.Checkpoint(ctx); err != nil {
				slog.ErrorContext(ctx, "Audit: the chain head was not exported", "error", err)
			}
		}
	}
}

func (m *Module) nudge() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Event is an audit entry.
type Event struct {
	ID       int64           `json:"id"`
	Seq      *int64          `json:"seq"`
	Actor    string          `json:"actor"`
	ActorID  string          `json:"actorId"`
	Action   string          `json:"action"`
	Resource string          `json:"resource"`
	Outcome  string          `json:"outcome"`
	Category string          `json:"category"`
	Address  string          `json:"address"`
	Details  json.RawMessage `json:"details"`
	At       time.Time       `json:"at"`
	Digest   string          `json:"digest"`
}

// Category values. Entries written without one get it from their action.
var Categories = []string{"change", "identity", "execution", "request", "access", "authentication", "authorization"}

const categoryExpr = `(CASE WHEN category<>'' THEN category WHEN action LIKE 'auth.%' OR action LIKE 'user.%' OR action LIKE 'iam.%' THEN 'identity' WHEN action LIKE 'job.%' OR action LIKE 'execution.%' THEN 'execution' ELSE 'change' END)`

const eventColumns = `id,seq,actor,actor_id,action,resource,outcome,` + categoryExpr + `,address,COALESCE(details::text,'null'),created_at,COALESCE(digest,'')`

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var e Event
	var details string
	err := row.Scan(&e.ID, &e.Seq, &e.Actor, &e.ActorID, &e.Action, &e.Resource, &e.Outcome, &e.Category, &e.Address, &details, &e.At, &e.Digest)
	e.Details = json.RawMessage(details)
	return e, err
}

// Filter narrows the audit trail. Empty fields match everything.
type Filter struct {
	Actor, Action, Resource, Outcome, Category, Query string
	From, To                                          time.Time
	Before                                            int64
	Limit                                             int
}

// parseFilter reads a filter from query parameters: actor (exact), action
// (exact, or a prefix ending in . or *), resource (substring), outcome
// (exact, or "failure" for anything but success), category, q (text in
// any field or the details), from/to (RFC 3339 or YYYY-MM-DD), before (an
// entry ID) and limit.
func parseFilter(r *http.Request, maxLimit int) (Filter, error) {
	q := r.URL.Query()
	f := Filter{Actor: strings.TrimSpace(q.Get("actor")), Action: strings.TrimSpace(q.Get("action")), Resource: strings.TrimSpace(q.Get("resource")),
		Outcome: strings.TrimSpace(q.Get("outcome")), Category: q.Get("category"), Query: strings.TrimSpace(q.Get("q")), Limit: 200}
	for _, s := range []string{f.Actor, f.Action, f.Resource, f.Outcome, f.Query} {
		if len(s) > 200 {
			return f, errors.New("Filters are limited to 200 characters")
		}
	}
	if f.Category != "" && !contains(Categories, f.Category) {
		return f, errors.New("Unknown category")
	}
	var err error
	if f.From, err = parseTime(q.Get("from"), false); err != nil {
		return f, errors.New("from must be an RFC 3339 time or a date")
	}
	if f.To, err = parseTime(q.Get("to"), true); err != nil {
		return f, errors.New("to must be an RFC 3339 time or a date")
	}
	if raw := q.Get("before"); raw != "" {
		if f.Before, err = strconv.ParseInt(raw, 10, 64); err != nil || f.Before < 1 {
			return f, errors.New("before must be an audit entry ID")
		}
	}
	if raw := q.Get("limit"); raw != "" {
		if f.Limit, err = strconv.Atoi(raw); err != nil || f.Limit < 1 || f.Limit > maxLimit {
			return f, errors.New("limit must be 1–" + strconv.Itoa(maxLimit))
		}
	}
	return f, nil
}

func parseTime(raw string, end bool) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	t, err := time.Parse("2006-01-02", raw)
	if err == nil && end {
		t = t.Add(24*time.Hour - time.Microsecond)
	}
	return t, err
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// where renders the filter as SQL conditions and arguments.
func (f Filter) where() (string, []any) {
	conds, args := []string{"true"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.Actor != "" {
		add("lower(actor)=lower(?)", f.Actor)
	}
	switch {
	case f.Action == "":
	case strings.HasSuffix(f.Action, "*"):
		add("action LIKE ? ESCAPE '\\'", likeEscape(strings.TrimSuffix(f.Action, "*"))+"%")
	case strings.HasSuffix(f.Action, "."):
		add("action LIKE ? ESCAPE '\\'", likeEscape(f.Action)+"%")
	default:
		add("action=?", f.Action)
	}
	if f.Resource != "" {
		add("resource ILIKE ? ESCAPE '\\'", "%"+likeEscape(f.Resource)+"%")
	}
	switch f.Outcome {
	case "":
	case "failure":
		conds = append(conds, "outcome<>'success' AND outcome<>'accepted' AND outcome<>'started'")
	default:
		// An outcome matches exactly or with its detail ("denied: …").
		args = append(args, f.Outcome, likeEscape(f.Outcome)+":%")
		conds = append(conds, fmt.Sprintf(`(outcome=$%d OR outcome LIKE $%d ESCAPE '\')`, len(args)-1, len(args)))
	}
	if f.Category != "" {
		add(categoryExpr+"=?", f.Category)
	}
	if f.Query != "" {
		// Every field shares one argument.
		add("(actor ILIKE ? ESCAPE '\\' OR action ILIKE ? ESCAPE '\\' OR resource ILIKE ? ESCAPE '\\' OR outcome ILIKE ? ESCAPE '\\' OR address ILIKE ? ESCAPE '\\' OR COALESCE(details::text,'') ILIKE ? ESCAPE '\\')", "%"+likeEscape(f.Query)+"%")
	}
	if !f.From.IsZero() {
		add("created_at>=?", f.From)
	}
	if !f.To.IsZero() {
		add("created_at<=?", f.To)
	}
	if f.Before > 0 {
		add("id<?", f.Before)
	}
	return strings.Join(conds, " AND "), args
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Query reads entries newest first.
func (m *Module) Query(ctx context.Context, f Filter) ([]Event, error) {
	where, args := f.where()
	args = append(args, f.Limit)
	rows, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM audit WHERE `+where+` ORDER BY id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, err := parseFilter(r, 500)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out, err := m.Query(r.Context(), f)
	if err != nil {
		platform.Error(w, 500, "Could not load audit history")
		return
	}
	platform.JSON(w, 200, out)
}

// Facets are the values the filters offer.
type Facets struct {
	Actors     []string `json:"actors"`
	Actions    []string `json:"actions"`
	Categories []string `json:"categories"`
}

func (m *Module) facets(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := Facets{Actors: []string{}, Actions: []string{}, Categories: Categories}
	for _, q := range []struct {
		sql string
		to  *[]string
	}{{`SELECT actor FROM (SELECT DISTINCT actor FROM audit WHERE actor<>'') a ORDER BY lower(actor) LIMIT 500`, &out.Actors}, {`SELECT DISTINCT action FROM audit ORDER BY action LIMIT 1000`, &out.Actions}} {
		rows, err := m.DB.Query(r.Context(), q.sql)
		if err != nil {
			platform.Error(w, 500, "Could not load audit filters")
			return
		}
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				*q.to = append(*q.to, s)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, out)
}

// Settings control retention and read recording.
type Settings struct {
	// RetentionDays deletes sealed entries older than this, once every
	// enabled destination has forwarded them; 0 keeps everything.
	RetentionDays int `json:"retentionDays"`
	// RecordReads records reads of sensitive data (logs, inspections,
	// terminals, file contents, exports) as access entries.
	RecordReads bool `json:"recordReads"`
	Version     int  `json:"version"`
	// AnchorSeq is the last pruned entry; the chain continues from its
	// digest.
	AnchorSeq int64 `json:"anchorSeq"`
}

func (m *Module) settings(ctx context.Context) (s Settings, err error) {
	err = m.DB.QueryRow(ctx, `SELECT retention_days,record_reads,version,anchor_seq FROM audit_settings`).Scan(&s.RetentionDays, &s.RecordReads, &s.Version, &s.AnchorSeq)
	return
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load audit settings")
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
	if in.RetentionDays < 0 || in.RetentionDays > 3650 || (in.RetentionDays > 0 && in.RetentionDays < 30) {
		platform.Error(w, 400, "Keep entries for 30–3650 days, or 0 to keep them all")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save audit settings")
		return
	}
	defer tx.Rollback(r.Context())
	var before Settings
	if err = tx.QueryRow(r.Context(), `SELECT retention_days,record_reads,version,anchor_seq FROM audit_settings FOR UPDATE`).Scan(&before.RetentionDays, &before.RecordReads, &before.Version, &before.AnchorSeq); err != nil {
		platform.Error(w, 500, "Could not save audit settings")
		return
	}
	if in.Version != before.Version {
		platform.Error(w, 409, "Audit settings changed; reload and try again")
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE audit_settings SET retention_days=$1,record_reads=$2,version=version+1`, in.RetentionDays, in.RecordReads); err != nil {
		platform.Error(w, 500, "Could not save audit settings")
		return
	}
	if err = platform.AuditTx(r.Context(), tx, r, "audit.settings", "audit", "success", map[string]any{"retentionDays": before.RetentionDays, "recordReads": before.RecordReads}, map[string]any{"retentionDays": in.RetentionDays, "recordReads": in.RecordReads}); err != nil {
		platform.Error(w, 500, "Could not save audit settings")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save audit settings")
		return
	}
	in.Version, in.AnchorSeq = before.Version+1, before.AnchorSeq
	platform.JSON(w, 200, in)
}
