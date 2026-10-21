// Package servicelogs keeps the service logs of Core and its workers, for
// reading and searching them in the UI.
package servicelogs

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE service_logs(id bigserial PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),source text NOT NULL,level text NOT NULL,message text NOT NULL);
CREATE INDEX service_logs_at ON service_logs(at);
CREATE INDEX service_logs_source ON service_logs(source,id DESC);
INSERT INTO settings(key,value) VALUES('service_logs','{"retentionDays":7}') ON CONFLICT DO NOTHING;
INSERT INTO module_migrations VALUES('servicelogs',1);`

// Line is one log line.
type Line struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Source  string    `json:"source"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

type Module struct {
	DB *pgxpool.Pool
	// Export, when set, also receives every line, as it is added (for
	// OpenTelemetry log export).
	Export func(Line)
	mu     sync.Mutex
	// pending lines wait for the next batch insert.
	pending []Line
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.servicelogs.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='servicelogs' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

// Level guesses a line's level from its words.
func Level(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "panic") || strings.Contains(lower, "fatal"):
		return "error"
	case strings.Contains(lower, "failed") || strings.Contains(lower, "error") || strings.Contains(lower, "could not"):
		return "error"
	case strings.Contains(lower, "warn") || strings.Contains(lower, "retry"):
		return "warn"
	}
	return "info"
}

// Add queues lines for the next batch.
func (m *Module) Add(lines ...Line) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range lines {
		l.Message = strings.TrimRight(l.Message, "\r\n")
		if l.Message == "" {
			continue
		}
		if len(l.Message) > 8000 {
			l.Message = l.Message[:8000]
		}
		if l.At.IsZero() {
			l.At = time.Now()
		}
		if l.Level == "" {
			l.Level = Level(l.Message)
		}
		if m.Export != nil {
			m.Export(l)
		}
		// A runaway source cannot fill memory between batches.
		if len(m.pending) < 20000 {
			m.pending = append(m.pending, l)
		}
	}
}

// Writer is an io.Writer for log output from a source, a line at a time.
func (m *Module) Writer(source string) io.Writer { return &writer{m: m, source: source} }

type writer struct {
	m      *Module
	source string
	mu     sync.Mutex
	buf    []byte
}

func (w *writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := string(w.buf[:i])
		w.buf = w.buf[i+1:]
		// The log package prefixes the date and time; the row keeps its own.
		if len(line) > 20 && line[4] == '/' && line[7] == '/' && line[10] == ' ' {
			line = line[20:]
		}
		w.m.Add(Line{Source: w.source, Message: line})
	}
	return len(p), nil
}

// Run writes queued lines every second and prunes old ones hourly, until
// ctx ends.
func (m *Module) Run(ctx context.Context) {
	flush := time.NewTicker(time.Second)
	prune := time.NewTicker(time.Hour)
	defer flush.Stop()
	defer prune.Stop()
	m.prune(ctx)
	for {
		select {
		case <-ctx.Done():
			m.flush(context.Background())
			return
		case <-flush.C:
			m.flush(ctx)
		case <-prune.C:
			m.prune(ctx)
		}
	}
}

func (m *Module) flush(ctx context.Context) {
	m.mu.Lock()
	lines := m.pending
	m.pending = nil
	m.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	at := make([]time.Time, len(lines))
	src, lvl, msg := make([]string, len(lines)), make([]string, len(lines)), make([]string, len(lines))
	for i, l := range lines {
		at[i], src[i], lvl[i], msg[i] = l.At, l.Source, l.Level, l.Message
	}
	_, _ = m.DB.Exec(c, `INSERT INTO service_logs(at,source,level,message) SELECT * FROM unnest($1::timestamptz[],$2::text[],$3::text[],$4::text[])`, at, src, lvl, msg)
}

// Settings are how long service logs are kept.
type Settings struct {
	RetentionDays int `json:"retentionDays"`
}

func (m *Module) settings(ctx context.Context) Settings {
	s := Settings{RetentionDays: 7}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='service_logs'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func (m *Module) prune(ctx context.Context) {
	s := m.settings(ctx)
	if s.RetentionDays > 0 {
		_, _ = m.DB.Exec(ctx, `DELETE FROM service_logs WHERE at<now()-make_interval(days=>$1)`, s.RetentionDays)
	}
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/service-logs", m.list)
	mux.HandleFunc("GET /api/service-logs/sources", m.sources)
	mux.HandleFunc("GET /api/service-logs/settings", m.settingsHTTP)
	mux.HandleFunc("PUT /api/service-logs/settings", m.settingsHTTP)
}

// list returns service log lines, newest first: source, level (error,
// warn), q (text, case-insensitive), from and to (RFC 3339), and before
// (an ID, for the next page).
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	var from, to *time.Time
	for _, p := range []struct {
		name string
		at   **time.Time
	}{{"from", &from}, {"to", &to}} {
		if raw := q.Get(p.name); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				platform.Error(w, 400, "Dates are RFC 3339")
				return
			}
			*p.at = &t
		}
	}
	m.flush(r.Context())
	rows, err := m.DB.Query(r.Context(), `SELECT id,at,source,level,message FROM service_logs WHERE ($1='' OR source=$1) AND ($2='' OR level=$2 OR ($2='warn' AND level='error'))
 AND ($3='' OR message ILIKE '%'||$3||'%') AND ($4::bigint=0 OR id<$4) AND ($5::timestamptz IS NULL OR at>=$5) AND ($6::timestamptz IS NULL OR at<$6)
 ORDER BY id DESC LIMIT 200`, q.Get("source"), q.Get("level"), strings.NewReplacer(`%`, `\%`, `_`, `\_`).Replace(q.Get("q")), before, from, to)
	if err != nil {
		platform.Error(w, 500, "Could not load service logs")
		return
	}
	defer rows.Close()
	out := []Line{}
	for rows.Next() {
		var l Line
		if rows.Scan(&l.ID, &l.At, &l.Source, &l.Level, &l.Message) == nil {
			out = append(out, l)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) sources(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT DISTINCT source FROM service_logs ORDER BY source`)
	if err != nil {
		platform.Error(w, 500, "Could not load sources")
		return
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) settingsHTTP(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if r.Method == "PUT" {
		var s Settings
		if !platform.Decode(w, r, &s) {
			return
		}
		if s.RetentionDays < 1 || s.RetentionDays > 365 {
			platform.Error(w, 400, "Keep service logs for 1–365 days")
			return
		}
		raw, _ := json.Marshal(s)
		if _, err := m.DB.Exec(r.Context(), `UPDATE settings SET value=$1 WHERE key='service_logs'`, raw); err != nil {
			platform.Error(w, 500, "Could not save the settings")
			return
		}
		platform.Audit(m.DB, r, "service_logs.settings", "service_logs", "success")
	}
	platform.JSON(w, 200, m.settings(r.Context()))
}
