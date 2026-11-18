// Package fileshare is File Sharing (docs/design/file-sharing.md). This
// version holds its first phase: the streaming file channel to agents
// (package filechannel) with a pool of open channels, and resumable
// uploads through it (file_upload_parts), which the Files tab uses.
package fileshare

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
)

// migrations are the module's schema versions, applied in order and
// recorded in module_migrations as ('fileshare', n).
var migrations = []string{
	// 1: uploads in progress through the file channel. A part file
	// (part_name, beside path) is kept on the server for 24 hours so an
	// interrupted upload resumes; sha256_state is the digest of the bytes
	// received so far, checked against the agent's before the commit.
	// share_id, connection_id and link_id are for later phases.
	`CREATE TABLE file_upload_parts(
 id uuid PRIMARY KEY,
 share_id uuid,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, connection_id uuid,
 user_id uuid, link_id uuid, path text NOT NULL, part_name text NOT NULL,
 size bigint, received bigint NOT NULL DEFAULT 0, sha256_state bytea,
 options jsonb NOT NULL DEFAULT '{}',
 started_at timestamptz NOT NULL DEFAULT now(), touched_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX file_upload_parts_one ON file_upload_parts(coalesce(share_id, environment_id, connection_id), path, coalesce(user_id, link_id));
CREATE INDEX file_upload_parts_touched ON file_upload_parts(touched_at);`,
}

// Module keeps file channels to agents and the uploads through them.
type Module struct {
	DB *pgxpool.Pool
	// Open opens a file channel to an agent (agents.Module.Files); nil
	// means Core has no channels and callers use the host task path.
	Open func(ctx context.Context, agent string, readOnly bool) (*filechannel.Client, error)

	mu          sync.Mutex
	channels    map[channelKey]*channel
	opening     map[channelKey]chan struct{}
	unsupported map[string]time.Time
	uploading   map[string]bool
}

// New applies the module's schema.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fileshare.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	for i, ddl := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='fileshare' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, ddl); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('fileshare',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

type channelKey struct {
	agent    string
	readOnly bool
}

type channel struct {
	c     *filechannel.Client
	users int
	last  time.Time
}

const (
	// idleChannel closes a pooled channel nobody used for that long (the
	// agent closes its end after two minutes).
	idleChannel = 90 * time.Second
	// recheck is how long an agent that predates file channels is not
	// asked again.
	recheck = time.Minute
)

// Channel returns an open file channel to an agent, shared with other
// requests; release hands it back. A read-only channel serves downloads,
// a writable one changes. It returns filechannel.ErrUnsupported for agents
// that predate channels (and when Core has none), and callers fall back
// to the host task path.
func (m *Module) Channel(ctx context.Context, agent string, readOnly bool) (*filechannel.Client, func(), error) {
	if m.Open == nil {
		return nil, nil, filechannel.ErrUnsupported
	}
	key := channelKey{agent, readOnly}
	m.mu.Lock()
	if m.channels == nil {
		m.channels, m.opening, m.unsupported, m.uploading = map[channelKey]*channel{}, map[channelKey]chan struct{}{}, map[string]time.Time{}, map[string]bool{}
	}
	if at, ok := m.unsupported[agent]; ok && time.Since(at) < recheck {
		m.mu.Unlock()
		return nil, nil, filechannel.ErrUnsupported
	}
	lock := m.opening[key]
	if lock == nil {
		lock = make(chan struct{}, 1)
		m.opening[key] = lock
	}
	m.mu.Unlock()
	// One request opens a channel while the others wait for it, each only
	// as long as its own context allows.
	select {
	case lock <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, &hostinfo.Error{Status: 502, Message: "The server's agent did not open a file channel in time"}
	}
	defer func() { <-lock }()
	m.mu.Lock()
	if ch := m.channels[key]; ch != nil && alive(ch.c) {
		ch.users++
		m.mu.Unlock()
		return ch.c, m.release(ch), nil
	}
	m.mu.Unlock()
	c, err := m.Open(ctx, agent, readOnly)
	if err != nil {
		if errors.Is(err, filechannel.ErrUnsupported) {
			m.mu.Lock()
			m.unsupported[agent] = time.Now()
			m.mu.Unlock()
		}
		return nil, nil, err
	}
	ch := &channel{c: c, users: 1, last: time.Now()}
	m.mu.Lock()
	if old := m.channels[key]; old != nil && old.users == 0 {
		old.c.Close()
	}
	m.channels[key] = ch
	m.mu.Unlock()
	return c, m.release(ch), nil
}

func alive(c *filechannel.Client) bool {
	select {
	case <-c.Done():
		return false
	default:
		return true
	}
}

func (m *Module) release(ch *channel) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			ch.users--
			ch.last = time.Now()
			m.mu.Unlock()
		})
	}
}

// prune closes channels that ended or sat unused.
func (m *Module) prune(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, ch := range m.channels {
		if !alive(ch.c) || (ch.users == 0 && now.Sub(ch.last) > idleChannel) {
			if ch.users == 0 {
				ch.c.Close()
			}
			delete(m.channels, key)
		}
	}
}

// Close ends every open channel.
func (m *Module) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, ch := range m.channels {
		ch.c.Close()
		delete(m.channels, key)
	}
}

// Start prunes idle channels and, every hour, removes upload parts left
// for more than a day. Channels live on the active Core, so it runs in
// leader work.
func (m *Module) Start(ctx context.Context) {
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		sweep := time.Now()
		var sweeping atomic.Bool
		for {
			select {
			case <-ctx.Done():
				m.Close()
				return
			case now := <-tick.C:
				m.prune(now)
				// The sweep runs on its own, so a slow server never holds
				// up pruning, and never twice at once.
				if now.Sub(sweep) >= time.Hour && sweeping.CompareAndSwap(false, true) {
					sweep = now
					go func() {
						defer sweeping.Store(false)
						if err := m.Sweep(ctx); err != nil && ctx.Err() == nil {
							log.Printf("File upload sweep: %v", err)
						}
					}()
				}
			}
		}
	}()
}
