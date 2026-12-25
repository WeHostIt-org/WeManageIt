// Package search is WeManageIt's search: one index of every entity (servers,
// containers, stacks, workspace items, websites, monitors, people, plugins
// and what plugins and other modules register), full-text search over
// records (the audit trail, alerts, incidents), sealed text (execution
// output) and logs, saved searches, the command palette's commands and a
// live tail. See docs/design/search.md and docs/SEARCH.md.
//
// Every query runs as the caller and applies their scope in SQL, before
// ranking, counting and paging, so nothing they cannot open leaves a trace
// in a result, a count, a facet or a suggestion.
package search

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Containers lists a Docker server's containers (for the index).
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Services lists the services each saved stack declares.
	Services func(ctx context.Context) ([]stacks.StackServices, error)
	// Logs is the log store's query layer (Observability's, when it is
	// there); nil uses Core's service logs.
	Logs LogSource
	// ContainerLogs reads a container's recent log lines live.
	ContainerLogs func(ctx context.Context, environmentID, container string, tail int) ([]string, error)
	// Legacy answers the palette the old way while the index is empty
	// (first start, or just after a restore).
	Legacy http.HandlerFunc
	// RunPlugin calls a plugin's read handler, for live search types.
	RunPlugin PluginRun
	// RunPluginOn runs a read handler on one named connection, and
	// PluginConnections lists a plugin's instance connections, for live
	// types searched per connection (plugin API 17).
	RunPluginOn       func(ctx context.Context, plugin, connection, handler string, args map[string]any) (json.RawMessage, error)
	PluginConnections func(ctx context.Context, plugin string) []PluginConnection
	plugins           pluginTypes
	annotators        []Annotator
	flags             map[string]bool
	resting           map[string]time.Time
	// Explain logs entity search plans, for benchmarks.
	Explain bool
	// Unlimited turns the per-person rate limit off, for tests.
	Unlimited bool
	// Live re-checks a person during a stream (auth's LivePermits).
	Live func(ctx context.Context, userID, grant string) bool
	// CanRun reports whether a command's operation is open to the caller
	// (see commands.go); nil offers only navigation.
	CanRun func(r *http.Request, method, path string) bool

	// read runs searches (see New).
	read      *pgxpool.Pool
	types     registry
	trgm      string
	liveTypes map[string]bool
	// sqlTables are the query-backed types and the table each needs.
	sqlTables map[string]string
	// tenantCols remembers the tables that have the tenancy column.
	tenantCols sync.Map
	sources    []textSource
	wake       chan struct{}
	mu         sync.Mutex
	gen        int
	// indexing lets one writer at a time load and write the index: a full
	// load that read its type before another writer added a document
	// would otherwise delete that document as gone.
	indexing   sync.Mutex
	limits     limiter
	tails      tailCounter
	mismatches atomic.Int64
	disabled   atomic.Pointer[[]string]
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	m := &Module{DB: db, Vault: vault, wake: make(chan struct{}, 1), liveTypes: map[string]bool{}, sqlTables: map[string]string{}, resting: map[string]time.Time{}}
	// Searches read through their own small pool: statements stop at the
	// time budget, and parallel workers (whose start costs more than these
	// small queries) are off.
	cfg := db.Config().Copy()
	cfg.MaxConns, cfg.MinConns = 8, 0
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "3500"
	cfg.ConnConfig.RuntimeParams["max_parallel_workers_per_gather"] = "0"
	read, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	m.read = read
	m.trgm = trigram(ctx, db)
	if err := migrate(ctx, db); err != nil {
		return nil, err
	}
	empty := []string{}
	m.disabled.Store(&empty)
	m.sources = m.defaultSources()
	return m, nil
}

// Start registers Core's types; call it once the Containers and Services
// hooks are set.
func (m *Module) Start() { m.coreTypes() }

// Register adds a type, for other modules and plugins (see §10).
func (m *Module) Register(t *Type) {
	m.types.add(t)
	m.Touch(context.Background(), nil, t.Name, "")
}

// Unregister removes a type and its documents.
func (m *Module) Unregister(ctx context.Context, name string) {
	m.types.remove(name)
	_, _ = m.DB.Exec(ctx, `DELETE FROM search_docs WHERE type=$1`, name)
}

// Disable hides the documents of sources (plugin:<id>) without deleting
// them, for disabled plugins.
func (m *Module) Disable(sources []string) {
	list := append([]string{}, sources...)
	m.disabled.Store(&list)
}

func (m *Module) disabledSources() []string { return *m.disabled.Load() }

// Trigram reports the schema holding pg_trgm, or "" when search runs
// without it.
func (m *Module) Trigram() string { return m.trgm }

func (m *Module) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/search", m.palette)
	mux.HandleFunc("GET /api/search/results", m.results)
	mux.HandleFunc("GET /api/search/text", m.text)
	mux.HandleFunc("GET /api/search/tail", m.tail)
	mux.HandleFunc("GET /api/search/types", m.typesHTTP)
	mux.HandleFunc("GET /api/search/suggest", m.suggestHTTP)
	mux.HandleFunc("GET /api/search/commands", m.commandsHTTP)
	mux.HandleFunc("GET /api/search/saved", m.listSaved)
	mux.HandleFunc("POST /api/search/saved", m.saveSearch)
	mux.HandleFunc("PUT /api/search/saved/{id}", m.saveSearch)
	mux.HandleFunc("DELETE /api/search/saved/{id}", m.deleteSaved)
	mux.HandleFunc("POST /api/search/recent", m.recent)
	mux.HandleFunc("GET /api/search/status", m.status)
	mux.HandleFunc("POST /api/search/rebuild", m.rebuild)
	mux.HandleFunc("GET /api/search/settings", m.settingsHTTP)
	mux.HandleFunc("PUT /api/search/settings", m.settingsHTTP)
	mux.HandleFunc("GET /api/me/search", m.prefsHTTP)
	mux.HandleFunc("PUT /api/me/search", m.prefsHTTP)
}

// Status describes the index, for administrators.
type Status struct {
	Generation     int        `json:"generation"`
	Rebuilding     bool       `json:"rebuilding"`
	RebuildStarted *time.Time `json:"rebuildStarted"`
	RebuildDone    *time.Time `json:"rebuildDone"`
	LastReconcile  *time.Time `json:"lastReconcile"`
	LastError      string     `json:"lastError"`
	// TypeErrors are the types the last full load could not read, by
	// name, with why; the other types are still indexed.
	TypeErrors map[string]string `json:"typeErrors"`
	// Labels name the registered types, for the type errors.
	Labels    map[string]string `json:"labels"`
	Documents int               `json:"documents"`
	Blind     int               `json:"blind"`
	Outbox    int               `json:"outbox"`
	// Lag is how long the oldest queued change has waited, in seconds.
	Lag        float64        `json:"lag"`
	Trigram    bool           `json:"trigram"`
	Warning    string         `json:"warning,omitempty"`
	Types      map[string]int `json:"types"`
	Mismatches int64          `json:"mismatches"`
	Indexes    []IndexState   `json:"indexes"`
}

// IndexState is an index search builds on other modules' tables.
type IndexState struct {
	Name  string `json:"name"`
	Table string `json:"table"`
	Ready bool   `json:"ready"`
}

func (m *Module) readStatus(ctx context.Context) (Status, error) {
	var s Status
	err := m.DB.QueryRow(ctx, `SELECT generation,rebuilding,rebuild_started,rebuild_done,last_reconcile,last_error,type_errors,
 (SELECT count(*) FROM search_docs),(SELECT count(*) FROM search_blind),(SELECT count(*) FROM search_outbox),
 COALESCE(extract(epoch FROM now()-(SELECT min(at) FROM search_outbox)),0) FROM search_state`).
		Scan(&s.Generation, &s.Rebuilding, &s.RebuildStarted, &s.RebuildDone, &s.LastReconcile, &s.LastError, &s.TypeErrors, &s.Documents, &s.Blind, &s.Outbox, &s.Lag)
	if err != nil {
		return s, err
	}
	s.Trigram = m.trgm != ""
	if !s.Trigram {
		s.Warning = "PostgreSQL's pg_trgm extension is not available, so names are matched by word and substring (tsvector and ILIKE) without typo tolerance. Ask your database administrator to allow CREATE EXTENSION pg_trgm."
	}
	if s.TypeErrors == nil {
		s.TypeErrors = map[string]string{}
	}
	s.Labels = map[string]string{}
	for _, t := range m.types.all() {
		s.Labels[t.Name] = t.Label
	}
	s.Types = map[string]int{}
	rows, err := m.DB.Query(ctx, `SELECT type,count(*) FROM search_docs GROUP BY type`)
	if err == nil {
		for rows.Next() {
			var t string
			var n int
			if rows.Scan(&t, &n) == nil {
				s.Types[t] = n
			}
		}
		rows.Close()
	}
	s.Mismatches = m.mismatches.Load()
	s.Indexes = m.indexStates(ctx)
	return s, nil
}

func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.readStatus(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the index status")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) rebuild(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var started *time.Time
	_ = m.DB.QueryRow(r.Context(), `SELECT rebuild_started FROM search_state`).Scan(&started)
	if started != nil && time.Since(*started) < time.Hour {
		platform.Error(w, 429, "The index was rebuilt less than an hour ago")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE search_state SET rebuilding=true,rebuild_started=now()`); err != nil {
		platform.Error(w, 500, "Could not start the rebuild")
		return
	}
	platform.Audit(m.DB, r, "search.rebuild", "search", "success")
	// The active Core's indexer picks the flag up (it may be another Core).
	m.Touch(r.Context(), nil, "*rebuild", "")
	s, _ := m.readStatus(r.Context())
	platform.JSON(w, 202, s)
}

// Settings are the search settings.
type Settings struct {
	// AuditQueryText records search queries in the audit trail, redacted.
	AuditQueryText bool `json:"auditQueryText"`
}

func (m *Module) Settings(ctx context.Context) Settings {
	s := Settings{AuditQueryText: true}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='search'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func (m *Module) settingsHTTP(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if r.Method == http.MethodPut {
		var s Settings
		if !platform.Decode(w, r, &s) {
			return
		}
		raw, _ := json.Marshal(s)
		if _, err := m.DB.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES('search',$1) ON CONFLICT(key) DO UPDATE SET value=$1`, raw); err != nil {
			platform.Error(w, 500, "Could not save the settings")
			return
		}
		platform.Audit(m.DB, r, "search.settings", "search", "success")
	}
	platform.JSON(w, 200, m.Settings(r.Context()))
}

// AuditQuery is how the audit trail records a search request's query
// parameters: q (and query) redacted, or left out when the setting is off.
func (m *Module) AuditQuery(ctx context.Context, path string, query map[string]any) {
	if !strings.HasPrefix(path, "/api/search") {
		return
	}
	record := m.Settings(ctx).AuditQueryText
	for _, k := range []string{"q", "query"} {
		v, ok := query[k].(string)
		if !ok {
			continue
		}
		if record {
			query[k] = RedactText(v)
		} else {
			query[k] = "(not recorded)"
		}
	}
}

// limiter is a per-user token bucket.
type limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

// allow applies the per-user rate limit: 10 a second (bursts of 20) for
// entity searches, 2 a second (bursts of 5) for text searches.
func (m *Module) allow(w http.ResponseWriter, r *http.Request, text bool) bool {
	if m.Unlimited {
		return true
	}
	u := workspaces.Caller(r.Context())
	rate, burst, key := 10.0, 20.0, "e:"+u.ID
	if text {
		rate, burst, key = 2, 5, "t:"+u.ID
	}
	m.limits.mu.Lock()
	defer m.limits.mu.Unlock()
	if m.limits.buckets == nil {
		m.limits.buckets = map[string]*bucket{}
	}
	now := time.Now()
	b := m.limits.buckets[key]
	if b == nil {
		b = &bucket{tokens: burst, at: now}
		m.limits.buckets[key] = b
	}
	b.tokens = min(burst, b.tokens+now.Sub(b.at).Seconds()*rate)
	b.at = now
	if b.tokens < 1 {
		w.Header().Set("Retry-After", "1")
		platform.Error(w, 429, "Too many searches; wait a moment")
		return false
	}
	b.tokens--
	if len(m.limits.buckets) > 10000 {
		for k, v := range m.limits.buckets {
			if now.Sub(v.at) > time.Minute {
				delete(m.limits.buckets, k)
			}
		}
	}
	return true
}

// cursor continues a paged search.
type cursor struct {
	Offset int       `json:"o,omitempty"`
	At     time.Time `json:"t,omitempty"`
	ID     string    `json:"i,omitempty"`
	// Sources carries per-source positions for text searches.
	Sources map[string]sourceCursor `json:"s,omitempty"`
}

type sourceCursor struct {
	At   time.Time `json:"t"`
	ID   string    `json:"i"`
	Done bool      `json:"d,omitempty"`
}

// cursorKey signs cursors; one made before the master key was replaced is
// refused, and the search starts at its first page.
func (m *Module) cursorKey() []byte {
	if m.Vault == nil {
		return []byte("search-cursor")
	}
	return m.Vault.Derive("search-cursor")
}

// sealCursor signs a cursor with the query it belongs to, so it cannot be
// replayed with another query.
func (m *Module) sealCursor(q string, c cursor) string {
	raw, _ := json.Marshal(c)
	mac := hmac.New(sha256.New, m.cursorKey())
	mac.Write([]byte(q))
	mac.Write([]byte{0})
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

func (m *Module) openCursor(s, q string, c *cursor) bool {
	body, sig, ok := strings.Cut(s, ".")
	if !ok {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return false
	}
	want, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, m.cursorKey())
	mac.Write([]byte(q))
	mac.Write([]byte{0})
	mac.Write(raw)
	if !hmac.Equal(mac.Sum(nil)[:16], want) {
		return false
	}
	return json.Unmarshal(raw, c) == nil && c.Offset >= 0 && c.Offset <= 10000
}
