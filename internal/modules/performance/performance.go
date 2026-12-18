// Package performance owns the settings of Core's performance layer on
// Valkey (internal/platform/perfcache, docs/PERFORMANCE.md), shows what
// the layer does, and writes what it batches to PostgreSQL.
package performance

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Connection is how Core reaches its Valkey, as the settings page shows it:
// nothing about it is secret.
type Connection struct {
	// Configured is false when Core runs without Valkey (only tests and
	// tools do): every setting then has no effect.
	Configured bool `json:"configured"`
	// Password and TLS report whether Core signs in to Valkey and whether
	// the connection is encrypted.
	Password bool `json:"password"`
	TLS      bool `json:"tls"`
	// Separate reports that cached answers and live state are kept in
	// their own Valkey instance (VALKEY_CACHE_URL).
	Separate bool `json:"separate"`
	// CachePassword and CacheTLS are the same for that instance.
	CachePassword bool `json:"cachePassword"`
	CacheTLS      bool `json:"cacheTLS"`
}

// View is the settings with their version.
type View struct {
	perfcache.Settings
	Version int `json:"version"`
}

// Input changes the settings; Version must be the current one.
type Input struct {
	perfcache.Settings
	Version int `json:"version"`
}

// Status is what the layer does now.
type Status struct {
	Connection Connection        `json:"connection"`
	Memory     *perfcache.Memory `json:"memory"`
	Stats      perfcache.Stats   `json:"stats"`
	// Batching reports whether last-seen times and samples are batched
	// right now (on, and Valkey answers).
	SeenBatching   bool `json:"seenBatching"`
	SampleBatching bool `json:"sampleBatching"`
	LiveState      bool `json:"liveState"`
	// LastFlush is when this Core last wrote batched data.
	LastFlush *time.Time `json:"lastFlush"`
}

// Module is the performance settings and the flush of batched writes.
type Module struct {
	DB *pgxpool.Pool
	// Layer is the performance layer; nil when Core runs without Valkey.
	Layer      *perfcache.Layer
	Connection Connection
	// WriteSeen and WriteSamples write a batch to PostgreSQL (the agents
	// and monitoring modules).
	WriteSeen, WriteSamples func(ctx context.Context, p perfcache.Pending) error
	// Changed is told after the settings changed (the live channel).
	Changed func(ctx context.Context)

	mu        sync.Mutex
	cached    *View
	cachedAt  time.Time
	lastFlush time.Time
}

// settingsKey is the row in the settings table.
const settingsKey = "performance"

// New stores the default settings on first start.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	raw, _ := json.Marshal(View{Settings: perfcache.Defaults(), Version: 1})
	if _, err := db.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT DO NOTHING`, settingsKey, raw); err != nil {
		return nil, err
	}
	return &Module{DB: db}, nil
}

// Register adds the settings API.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/performance/settings", m.getSettings)
	mux.HandleFunc("PUT /api/performance/settings", m.putSettings)
	mux.HandleFunc("GET /api/performance/status", m.status)
}

func (m *Module) load(ctx context.Context) (View, error) {
	var raw []byte
	var v View
	if err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, settingsKey).Scan(&raw); err != nil {
		return v, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, err
	}
	v.Settings = v.Settings.Normalize()
	return v, nil
}

// Settings are the current settings, read from the database at most every
// few seconds; the layer calls it on every use. When the database does not
// answer, the last known settings stay (the defaults before any).
func (m *Module) Settings() perfcache.Settings {
	m.mu.Lock()
	if m.cached != nil && time.Since(m.cachedAt) < 5*time.Second {
		s := m.cached.Settings
		m.mu.Unlock()
		return s
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	v, err := m.load(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.cachedAt = time.Now()
		if m.cached == nil {
			d := View{Settings: perfcache.Defaults()}
			m.cached = &d
		}
		return m.cached.Settings
	}
	m.cached, m.cachedAt = &v, time.Now()
	return v.Settings
}

func (m *Module) forget() {
	m.mu.Lock()
	m.cached = nil
	m.mu.Unlock()
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	v, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the performance settings")
		return
	}
	platform.JSON(w, 200, v)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Lifetimes == nil {
		platform.Error(w, 400, "Give a lifetime for each kind of answer")
		return
	}
	s := in.Settings.Normalize()
	if err := in.Settings.Validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(View{Settings: s, Version: in.Version + 1})
	tag, err := m.DB.Exec(r.Context(), `UPDATE settings SET value=$1 WHERE key=$2 AND (value->>'version')::int=$3`, raw, settingsKey, in.Version)
	m.forget()
	if err != nil {
		platform.Error(w, 500, "Could not save the performance settings")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "performance.settings", settingsKey, "success", map[string]any{
		"enabled": s.Enabled, "lifetimes": s.Lifetimes, "seenBatchSeconds": s.SeenBatchSeconds, "sampleBatchSeconds": s.SampleBatchSeconds,
		"liveState": s.LiveState, "cacheMemoryPercent": s.CacheMemoryPercent}))
	if m.Changed != nil {
		m.Changed(r.Context())
	}
	platform.JSON(w, 200, View{Settings: s, Version: in.Version + 1})
}

func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := Status{Connection: m.Connection, Stats: m.Layer.Stats(), SeenBatching: m.Layer.SeenBatching(), SampleBatching: m.Layer.SampleBatching(), LiveState: m.Layer.LiveEnabled()}
	if mem, ok := m.Layer.MemoryNow(r.Context()); ok {
		out.Memory = &mem
	}
	m.mu.Lock()
	if !m.lastFlush.IsZero() {
		t := m.lastFlush
		out.LastFlush = &t
	}
	m.mu.Unlock()
	platform.JSON(w, 200, out)
}

// Run writes batched last-seen times and samples on their intervals, and
// once more as Core stops. Every Core runs it: writes are idempotent.
func (m *Module) Run(ctx context.Context) {
	if m.Layer == nil {
		return
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var seenAt, samplesAt time.Time
	for {
		select {
		case <-ctx.Done():
			// What is kept is written before Core goes.
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			m.Flush(final)
			cancel()
			return
		case <-tick.C:
		}
		m.Layer.RetryBumps(ctx)
		s := m.Layer.Current()
		now := time.Now()
		if now.Sub(seenAt) >= time.Duration(max(s.SeenBatchSeconds, 1))*time.Second {
			seenAt = now
			m.flushSeen(ctx)
		}
		if now.Sub(samplesAt) >= time.Duration(max(s.SampleBatchSeconds, 1))*time.Second {
			samplesAt = now
			m.flushSamples(ctx)
		}
	}
}

// Flush writes everything kept now (tests, and Core stopping).
func (m *Module) Flush(ctx context.Context) {
	m.flushSeen(ctx)
	m.flushSamples(ctx)
}

func (m *Module) flushSeen(ctx context.Context) {
	if m.WriteSeen == nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := m.Layer.FlushSeen(c, m.WriteSeen); err != nil && !errors.Is(err, context.Canceled) {
		slog.Warn("Performance: writing last-seen times failed; they are kept for the next try", "error", err)
		return
	}
	m.flushed()
}

func (m *Module) flushSamples(ctx context.Context) {
	if m.WriteSamples == nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := m.Layer.FlushSamples(c, m.WriteSamples); err != nil && !errors.Is(err, context.Canceled) {
		slog.Warn("Performance: writing usage samples failed; they are kept for the next try", "error", err)
		return
	}
	m.flushed()
}

func (m *Module) flushed() {
	m.mu.Lock()
	m.lastFlush = time.Now()
	m.mu.Unlock()
}
