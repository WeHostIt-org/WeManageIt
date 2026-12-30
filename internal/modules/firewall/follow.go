package firewall

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/live"
)

// While someone looks at a Server's firewall, its agent sends what changes
// instead of being asked again and again: a changed ruleset at once, log
// lines within a second and counters every 4 seconds. One Core follows a
// Server; the others see what it keeps, and every browser is told. An agent
// that cannot do so is read as often as the page asks, as before.

const schemaFollow = `
ALTER TABLE fw_hosts ADD COLUMN wanted_until timestamptz, ADD COLUMN followed_until timestamptz;
INSERT INTO module_migrations VALUES('firewall',20);`

const (
	// wantedFor is how long a Server is followed after it was last looked at.
	wantedFor = 20 * time.Second
	// followLease is how long a Core has a Server to itself between frames,
	// which come every 4 seconds.
	followLease = 20 * time.Second
	// maxFollows bounds the Servers one Core follows; more are read as
	// their pages ask.
	maxFollows = 100
	// retryFollow is the wait after an agent could not be followed.
	retryFollow = 10 * time.Minute
)

// errUnwanted ends following a Server nobody looks at any more.
var errUnwanted = errors.New("nobody looks at it")

// follow has a Server's agent send its changes while the Server is looked
// at. It returns at once, and says whether the Server is followed (by this
// Core or another).
func (m *Module) follow(ctx context.Context, t target) bool {
	if m.WatchState == nil {
		return false
	}
	if at, ok := m.unfollowed.Load(t.ID); ok && m.now().Sub(at.(time.Time)) < retryFollow {
		return false
	}
	now := m.now().UTC()
	var followed bool
	var cursor string
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(followed_until>$2,false),log_cursor FROM fw_hosts WHERE environment_id::text=$1 AND state='ok'`, t.ID, now).Scan(&followed, &cursor); err != nil {
		return false // it was not read yet, or cannot be
	}
	// Written every few seconds at most, however many look.
	_, _ = m.DB.Exec(ctx, `UPDATE fw_hosts SET wanted_until=$2 WHERE environment_id::text=$1 AND (wanted_until IS NULL OR wanted_until<$3)`, t.ID, now.Add(wantedFor), now.Add(wantedFor/2))
	if followed {
		return true
	}
	// Not while it is read, whose log lines would be counted twice.
	if _, busy := m.reading.LoadOrStore(t.ID, true); busy {
		return false
	}
	defer m.reading.Delete(t.ID)
	if m.follows.Add(1) > maxFollows {
		m.follows.Add(-1)
		return false
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_hosts SET followed_until=$2 WHERE environment_id::text=$1 AND (followed_until IS NULL OR followed_until<=$3)`, t.ID, now.Add(followLease), now)
	if err != nil || tag.RowsAffected() == 0 {
		m.follows.Add(-1)
		return err == nil
	}
	go func() {
		defer m.follows.Add(-1)
		c, cancel := context.WithCancel(context.WithoutCancel(ctx))
		defer cancel()
		err := m.keepFollowing(c, t, cursor)
		if err != nil && !errors.Is(err, errUnwanted) {
			m.unfollowed.Store(t.ID, m.now())
		}
		_, _ = m.DB.Exec(c, `UPDATE fw_hosts SET followed_until=NULL WHERE environment_id::text=$1`, t.ID)
	}()
	return true
}

func (m *Module) keepFollowing(ctx context.Context, t target, cursor string) error {
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// An agent that went away says nothing.
	silent := time.AfterFunc(readTimeout, cancel)
	defer silent.Stop()
	var last agentprotocol.FirewallState
	frames := 0
	in := agentprotocol.FirewallWatchRequest{Seconds: agentprotocol.FirewallWatchSeconds}
	in.LogCursor, in.Logs = cursor, s.ReadLogs && s.SourceOn("host_fw")
	err = m.WatchState(ctx, t.Agent, in, func(f agentprotocol.FirewallFrame) error {
		silent.Reset(max(readTimeout, 3*time.Duration(f.Every)*time.Second))
		now := m.now().UTC()
		var wanted bool
		if err := m.DB.QueryRow(ctx, `UPDATE fw_hosts SET followed_until=$2 WHERE environment_id::text=$1 RETURNING COALESCE(wanted_until>$3,false)`,
			t.ID, now.Add(max(followLease, 3*time.Duration(f.Every)*time.Second)), now).Scan(&wanted); err != nil {
			return err
		}
		if s, err = m.Settings(ctx); err != nil {
			return err
		}
		if f.State != nil {
			last = *f.State
		} else if frames == 0 {
			return errors.New("The agent sent no state")
		}
		frames++
		last.Rules = slices.Clone(last.Rules)
		for _, c := range f.Counters {
			if c.Rule >= 0 && c.Rule < len(last.Rules) {
				last.Rules[c.Rule].Packets, last.Rules[c.Rule].Bytes = c.Packets, c.Bytes
			}
		}
		last.Events, last.LogCursor, last.Dropped, last.CheckedAt, last.TookMillis = f.Events, f.LogCursor, f.Dropped, f.At, f.Took
		if f.LogSource != "" {
			last.LogSource = f.LogSource
		}
		if err := m.apply(ctx, t, s, last); err != nil {
			return err
		}
		if len(f.Counters) > 0 && f.State == nil && len(f.Events) == 0 {
			// apply tells of rules and events; these are counters alone.
			if err := live.Publish(ctx, m.DB, "/environments/"+t.ID+"/firewall"); err != nil {
				return err
			}
		}
		if !wanted || !s.Live {
			return errUnwanted
		}
		return nil
	})
	if err != nil && ctx.Err() != nil && !errors.Is(err, errUnwanted) {
		return errors.New("the agent went silent")
	}
	if err != nil && strings.Contains(err.Error(), "being watched already") {
		return errUnwanted // by the watch of a Core that just stopped
	}
	return err
}

// followed reports whether a Server's changes come from its agent now.
func (m *Module) followed(ctx context.Context, env string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(followed_until>$2,false) FROM fw_hosts WHERE environment_id::text=$1`, env, m.now().UTC()).Scan(&ok)
	return ok
}
