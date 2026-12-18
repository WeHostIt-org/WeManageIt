// Package live tells open pages and dialogs when what they show has
// changed, so they refresh themselves instead of waiting to be closed and
// opened again (docs/LIVE-UPDATES.md).
//
// Changes are published with Postgres NOTIFY: by triggers on the tables
// background work writes (executions, remediation plans and runs, findings)
// and by Watch after every successful API write. Every Core sharing the
// database listens, so a change made by any Core, worker or agent reaches
// every browser. Events say only what changed (a kind and an id), never
// the data: a page refetches through the API, with its usual permission
// checks.
package live

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/puddle/v2"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/tenant"
)

// Limits.
const (
	streamsPerUser = 4
	streamsTotal   = 512
	// streamsPerTenant bounds the streams opened inside one tenant other than
	// the platform, so one tenant's members cannot take every stream.
	streamsPerTenant = streamsTotal / 4
	// coalesce gathers the changes of a burst into one delivery.
	coalesce       = 250 * time.Millisecond
	streamLifetime = 30 * time.Minute
	heartbeat      = 15 * time.Second
	// pendingLimit is how many changes a slow stream may hold before it is
	// told to refetch everything instead.
	pendingLimit = 256
	// verdictTTL is how long a stream trusts what its person may read.
	verdictTTL = 30 * time.Second
)

// Event is one change: Kind "api" with ID the API path that changed
// (without /api), Kind "state" with ID the API path whose data a Server's
// cached state feeds and Resource the kind of state (docs/CACHE.md), or
// Kind "job" with ID an execution whose state changed and Resource what it
// works on.
type Event struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Resource string `json:"resource,omitempty"`
	// actor is the id of the person who started a job.
	actor string
	// tenant is the tenant the change belongs to: the tenant of the request
	// that made it, or the tenant_id of the row a trigger saw; 0 is the
	// platform. A stream inside a tenant hears only its own tenant's
	// changes; the platform's streams hear every change, as the platform
	// reads every row.
	tenant int64
}

// Change is a change Changed hears: the API path (without /api) and the
// tenant it belongs to (0: the platform).
type Change struct {
	Tenant int64
	Path   string
}

// payload is what triggers and Publish send with NOTIFY.
type payload struct {
	K string `json:"k"`
	I string `json:"i"`
	R string `json:"r,omitempty"`
	A string `json:"a,omitempty"`
	// T is the tenant (Event.tenant), omitted for the platform.
	T int64 `json:"t,omitempty"`
}

// tenantOf is ctx's tenant as events carry it: 0 for the platform.
func tenantOf(ctx context.Context) int64 {
	if t := tenant.Of(ctx); t != tenant.Platform {
		return int64(t)
	}
	return 0
}

// Module listens for changes and streams them to browsers.
type Module struct {
	DB *pgxpool.Pool
	// CanReadPath reports whether r's person may read an API path (auth's
	// CanReadPath); nil allows administrators only.
	CanReadPath func(r *http.Request, path string) bool
	// Sockets re-checks open streams with the other live sockets, closing
	// them when their person loses access; platform.Live when nil.
	Sockets *platform.Registry
	// Readable reports whether a request inside a tenant could open an API
	// path at all (tenancy.Readable: an opened route, not withheld, within
	// the person's tenant role). A stream inside a tenant hears an event
	// only when it says yes as well as CanReadPath; nil hears nothing there.
	Readable func(ctx context.Context, path string) bool
	// Recheck, for a stream opened inside a tenant, is the check its socket
	// re-runs with the other live sockets (tenancy's StreamCheck): it fails
	// once the person could no longer open the stream there as they did
	// (removed, support access ended, role or sections changed), which
	// closes it. A stream inside a tenant is refused while it is nil.
	Recheck func(r *http.Request) func(context.Context) error
	// Changed, when set, hears each burst of changes (their paths) before
	// the streams do, and resync when events were missed: the performance
	// layer replaces the generations of what they show. It runs on the
	// Core that serves the streams.
	Changed func(changes []Change, resync bool)

	channel string
	in      chan Event
	// overflow is set when changes were dropped, so streams must refetch.
	overflow atomic.Bool
	// pid is the listening connection's backend, for tests.
	pid atomic.Uint32

	mu     sync.Mutex
	subs   map[*subscriber]struct{}
	byUser map[string]int
}

// New installs the triggers that publish changes. Call it after the
// modules whose tables it watches have migrated; tables that do not exist
// are skipped.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	m := &Module{DB: db, in: make(chan Event, 1024), subs: map[*subscriber]struct{}{}, byUser: map[string]int{}}
	if err := db.QueryRow(ctx, `SELECT current_schema()`).Scan(&m.channel); err != nil {
		return nil, err
	}
	m.channel = channelPrefix + m.channel
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.live.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	for _, t := range tracked {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, t.table).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		if _, err = tx.Exec(ctx, `DROP TRIGGER IF EXISTS `+t.table+`_live ON `+t.table+`; `+t.trigger); err != nil {
			return nil, err
		}
	}
	return m, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/events", m.events)
}

// Publish tells open views that what path shows (an API path without
// /api, such as /vulnerabilities/plans/<id>) has changed. q may be the
// caller's transaction, so the change is published only if it commits.
func Publish(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, path string) error {
	raw, _ := json.Marshal(payload{K: "api", I: clip(path), T: tenantOf(ctx)})
	_, err := q.Exec(ctx, `SELECT pg_notify($1 || current_schema(), $2)`, channelPrefix, string(raw))
	return err
}

// Watch publishes the path of every successful API write once it has been
// served, so whoever has it open refetches. Standbys forward writes to the
// active Core, so each write is published once.
func (m *Module) Watch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || !strings.HasPrefix(r.URL.Path, "/api/") || quiet(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status >= 400 {
			return
		}
		// The event names the tenant the gate put the request in, so only
		// that tenant's streams (and the platform's) hear it. It is sent as
		// the platform: NOTIFY is not tenant data.
		raw, _ := json.Marshal(payload{K: "api", I: clip(strings.TrimPrefix(r.URL.Path, "/api")), T: tenantOf(r.Context())})
		ctx := tenant.AsPlatform(context.WithoutCancel(r.Context()))
		// With the Valkey add-on in use, API writes fan out through it and
		// spare Postgres; triggers keep using NOTIFY, which is transactional.
		if shared.Publish(ctx, shared.TopicLive, string(raw)) {
			return
		}
		if _, err := m.DB.Exec(ctx, `SELECT pg_notify($1, $2)`, m.channel, string(raw)); err != nil {
			slog.ErrorContext(r.Context(), "Live updates: could not publish", "path", r.URL.Path, "request_id", platform.RequestID(r.Context()), "error", err)
		}
	})
}

// StateChanged tells open views that a Server's last known state of kind
// (containers, images, volumes, networks or host) changed: the event's ID
// is path, the API path (without /api) that shows it, and its Resource the
// kind. It goes through Valkey, or Postgres NOTIFY when Valkey is not in
// use.
func (m *Module) StateChanged(ctx context.Context, path, kind string) {
	raw, _ := json.Marshal(payload{K: "state", I: clip(path), R: kind})
	if shared.Publish(ctx, shared.TopicLive, string(raw)) {
		return
	}
	if _, err := m.DB.Exec(ctx, `SELECT pg_notify($1, $2)`, m.channel, string(raw)); err != nil {
		slog.WarnContext(ctx, "Live updates: could not publish a state change", "path", path, "error", err)
	}
}

// quiet paths change nothing another view shows, or are personal: signing
// in and out, step-up, search's own bookkeeping, and Observe's reads that
// are POSTs (panel queries and panel streams, which a refreshing dashboard
// sends every few seconds).
func quiet(path string) bool {
	for _, p := range []string{"/api/auth/", "/api/me/step-up", "/api/search", "/api/events", "/api/observe/query", "/api/observe/stream"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func clip(path string) string {
	if len(path) > 512 {
		return path[:512]
	}
	return path
}

// Run listens for changes until ctx ends, reconnecting with backoff. After
// a reconnect every stream is told to refetch, since NOTIFY does not replay
// what was missed.
func (m *Module) Run(ctx context.Context) {
	go m.fanout(ctx)
	// Changes published through the Valkey add-on (see Watch), and a
	// refetch whenever that subscription may have missed some.
	defer shared.Handle(shared.TopicLive, func(message string) { m.receive(message) })()
	defer shared.OnResync(func() { m.overflow.Store(true) })()
	backoff, connected := time.Second, false
	for ctx.Err() == nil {
		err := m.listen(ctx, func() {
			if connected {
				m.overflow.Store(true)
			}
			connected, backoff = true, time.Second
		})
		if ctx.Err() != nil || errors.Is(err, puddle.ErrClosedPool) {
			return
		}
		slog.WarnContext(ctx, "Live updates: listening stopped; retrying", "retry_in", backoff, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (m *Module) listen(ctx context.Context, ready func()) error {
	c, err := m.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	// The connection keeps listening, so it never goes back to the pool,
	// and closing the pool would not close it: stop when the pool closes.
	conn := c.Hijack()
	defer conn.Close(context.WithoutCancel(ctx))
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			actx, cancel := context.WithTimeout(ctx, time.Second)
			c, err := m.DB.Acquire(actx)
			cancel()
			if err == nil {
				c.Release()
			} else if errors.Is(err, puddle.ErrClosedPool) {
				stop(err)
				return
			}
		}
	}()
	if _, err = conn.Exec(ctx, "LISTEN "+pgx.Identifier{m.channel}.Sanitize()); err != nil {
		return err
	}
	m.pid.Store(conn.PgConn().PID())
	ready()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			if cause := context.Cause(ctx); cause != nil && cause != ctx.Err() {
				return cause
			}
			return err
		}
		m.receive(n.Payload)
	}
}

// receive queues one published change for the streams.
func (m *Module) receive(raw string) {
	var p payload
	if json.Unmarshal([]byte(raw), &p) != nil || p.I == "" {
		return
	}
	select {
	case m.in <- Event{Kind: p.K, ID: p.I, Resource: p.R, actor: p.A, tenant: max(p.T, 0)}:
	default:
		m.overflow.Store(true)
	}
}

// fanout hands each burst of changes, without duplicates, to every stream.
func (m *Module) fanout(ctx context.Context) {
	t := time.NewTicker(coalesce)
	defer t.Stop()
	pending := map[Event]struct{}{}
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-m.in:
			if len(pending) < pendingLimit {
				pending[e] = struct{}{}
			} else {
				m.overflow.Store(true)
			}
		case <-t.C:
			resync := m.overflow.Swap(false)
			if len(pending) == 0 && !resync {
				continue
			}
			batch := make([]Event, 0, len(pending))
			for e := range pending {
				batch = append(batch, e)
			}
			clear(pending)
			if m.Changed != nil {
				changes := make([]Change, len(batch))
				for i, e := range batch {
					changes[i] = Change{Tenant: e.tenant, Path: e.ID}
				}
				m.Changed(changes, resync)
			}
			m.mu.Lock()
			for s := range m.subs {
				s.deliver(batch, resync)
			}
			m.mu.Unlock()
		}
	}
}

// subscriber is one open stream.
type subscriber struct {
	user string
	// tenant is the tenant the stream was opened in, 0 for the platform.
	tenant int64
	wake   chan struct{}

	mu      sync.Mutex
	pending []Event
	resync  bool
}

func (s *subscriber) deliver(batch []Event, resync bool) {
	if s.tenant != 0 {
		// A tenant's stream gets its own tenant's changes only: never the
		// platform's or another tenant's, whatever their path.
		own := make([]Event, 0, len(batch))
		for _, e := range batch {
			if e.tenant == s.tenant {
				own = append(own, e)
			}
		}
		if len(own) == 0 && !resync {
			return
		}
		batch = own
	}
	s.mu.Lock()
	if resync || len(s.pending)+len(batch) > pendingLimit {
		s.resync, s.pending = true, nil
	} else {
		s.pending = append(s.pending, batch...)
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *subscriber) take() ([]Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, r := s.pending, s.resync
	s.pending, s.resync = nil, false
	return p, r
}

func (m *Module) subscribe(user string, tenantID int64) (*subscriber, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.subs) >= streamsTotal || m.byUser[user] >= streamsPerUser {
		return nil, false
	}
	if tenantID != 0 {
		n := 0
		for s := range m.subs {
			if s.tenant == tenantID {
				n++
			}
		}
		if n >= streamsPerTenant {
			return nil, false
		}
	}
	s := &subscriber{user: user, tenant: tenantID, wake: make(chan struct{}, 1)}
	m.subs[s] = struct{}{}
	m.byUser[user]++
	return s, true
}

func (m *Module) unsubscribe(s *subscriber) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.subs, s)
	if m.byUser[s.user]--; m.byUser[s.user] <= 0 {
		delete(m.byUser, s.user)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = 200
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
