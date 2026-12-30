package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/live"
)

// target is a Server the firewall is read on.
type target struct {
	ID, Name, Agent string
}

// eligible are agent-managed Servers with host management on.
const eligible = `SELECT e.id::text,e.name,substr(e.endpoint,9) FROM environments e
 JOIN host_management h ON h.environment_id=e.id AND h.enabled
 WHERE e.endpoint LIKE 'agent://%'`

// Run reads due Servers in the background, pulls event sources, keeps the
// GeoIP databases current and applies retention, until ctx ends. Only the
// leading Core runs it.
func (m *Module) Run(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	// Traffic is sampled every 5 to 60 seconds, so it has its own loop.
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			m.readTrafficDue(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	var daily, minute, paths time.Time
	// A slow feed must not hold up the rest, so feeds sync beside this loop,
	// one round at a time.
	var syncing, devices atomic.Bool
	for {
		m.readDue(ctx)
		m.readProxyDue(ctx)
		m.readCloudflareDue(ctx)
		m.pullSources(ctx)
		m.readExposureDue(ctx)
		m.reopenExpired(ctx)
		m.failStaleScans(ctx)
		m.settleChanges(ctx)
		m.readIDSDue(ctx)
		m.settleIDSChanges(ctx)
		if syncing.CompareAndSwap(false, true) {
			go func() {
				defer syncing.Store(false)
				m.syncFeedsDue(ctx)
			}()
		}
		// So must a firewall that does not answer.
		if devices.CompareAndSwap(false, true) {
			go func() {
				defer devices.Store(false)
				m.settleDevices(ctx)
				m.readDevicesDue(ctx)
			}()
		}
		m.matchThreats(ctx)
		m.runResponses(ctx, false)
		m.expireCloudflare(ctx)
		m.syncCloudflare(ctx, false)
		if m.now().Sub(minute) >= time.Minute {
			if err := m.syncGroups(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Firewall: following the groups of rule sets failed", "error", err)
			}
			m.resolveThreats(ctx)
			m.resolveIDS(ctx)
			if err := m.rollup(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Firewall: summarising events by hour failed", "error", err)
			}
			m.runDueSchedules(ctx)
			minute = m.now()
		}
		if m.now().Sub(paths) >= 10*time.Minute {
			// Network Paths reads its plugins and the traffic tables in the
			// background (paths_layers.go), never on a page view.
			m.kickPaths()
			paths = m.now()
		}
		if m.now().Sub(daily) > time.Hour {
			if s, err := m.Settings(ctx); err == nil {
				if n, err := m.truncateOld(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: truncating old addresses failed", "error", err)
				} else if n > 0 {
					slog.InfoContext(ctx, "Firewall: truncated addresses older than the full-address period", "events", n)
				}
				// Counted before they go.
				if err := m.rollup(ctx); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: summarising events by hour failed", "error", err)
				}
				if err := m.prune(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning events failed", "error", err)
				}
				if err := m.pruneCounts(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning proxy counts failed", "error", err)
				}
				if n, err := m.truncateTraffic(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: truncating old flow addresses failed", "error", err)
				} else if n > 0 {
					slog.InfoContext(ctx, "Firewall: truncated flow addresses older than the full-address period", "records", n)
				}
				if err := m.pruneTraffic(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning flow records failed", "error", err)
				}
				if err := m.pruneThreats(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning threat intel matches failed", "error", err)
				}
				if err := m.pruneResponses(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning active responses failed", "error", err)
				}
				if _, err := m.truncateIDS(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: truncating old intrusion detection addresses failed", "error", err)
				}
				if err := m.pruneIDS(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning intrusion detection records failed", "error", err)
				}
				if err := m.pruneCloudflareRules(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning Cloudflare change records failed", "error", err)
				}
				if err := m.pruneSummaries(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: pruning hourly summaries failed", "error", err)
				}
				if err := m.truncateNotes(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: truncating addresses in notes failed", "error", err)
				}
				if err := m.truncateReportRuns(ctx, s); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Firewall: truncating addresses in kept reports failed", "error", err)
				}
				if s.GeoIP && m.geoDue(ctx) {
					if err := m.refreshGeo(ctx, false); err != nil && ctx.Err() == nil {
						slog.WarnContext(ctx, "Firewall: GeoIP update failed", "error", err)
					}
				}
			}
			daily = m.now()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// readDue reads the Servers whose last read is older than the background
// interval.
func (m *Module) readDue(ctx context.Context) {
	if m.State == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+eligible+`) t(id,name,agent)
 LEFT JOIN fw_hosts f ON f.environment_id::text=t.id
 WHERE f.checked_at IS NULL OR f.checked_at < $1 ORDER BY f.checked_at NULLS FIRST LIMIT 200`, m.now().Add(-time.Duration(s.BackgroundSeconds)*time.Second+5*time.Second))
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "Firewall: listing Servers failed", "error", err)
		}
		return
	}
	var due []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ID, &t.Name, &t.Agent) == nil {
			due = append(due, t)
		}
	}
	rows.Close()
	done := make(chan struct{}, len(due))
	for _, t := range due {
		go func(t target) {
			defer func() { done <- struct{}{} }()
			if err := m.read(ctx, t); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Firewall: reading Server failed", "server_id", t.ID, "server", t.Name, "error", err)
			}
		}(t)
	}
	for range due {
		<-done
	}
}

// targetOf is an eligible Server by ID.
func (m *Module) targetOf(ctx context.Context, env string) (target, error) {
	var t target
	err := m.DB.QueryRow(ctx, `SELECT * FROM (`+eligible+`) t(id,name,agent) WHERE id=$1`, env).Scan(&t.ID, &t.Name, &t.Agent)
	return t, err
}

// readIfStale reads a Server when its last read is older than max, without
// waiting when another read of it is under way (on this Core or, by its
// checked_at, another).
func (m *Module) readIfStale(ctx context.Context, t target, max time.Duration) {
	var checked *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT checked_at FROM fw_hosts WHERE environment_id::text=$1`, t.ID).Scan(&checked)
	if checked != nil && m.now().Sub(*checked) < max {
		return
	}
	_ = m.read(ctx, t)
}

// read reads one Server's firewall and keeps it; concurrent reads of the
// same Server skip, and one Core reads at most `parallel` at once.
func (m *Module) read(ctx context.Context, t target) error {
	if _, busy := m.reading.LoadOrStore(t.ID, true); busy {
		return nil
	}
	defer m.reading.Delete(t.ID)
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	var cursor string
	_ = m.DB.QueryRow(ctx, `SELECT log_cursor FROM fw_hosts WHERE environment_id::text=$1`, t.ID).Scan(&cursor)
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	// While the Server is followed its log lines come that way.
	logs := s.ReadLogs && s.SourceOn("host_fw") && !m.followed(ctx, t.ID)
	st, err := m.State(ctx, t.Agent, agentprotocol.FirewallStateRequest{LogCursor: cursor, Logs: logs, MaxEvents: 500})
	if err != nil {
		st = agentprotocol.FirewallState{State: agentprotocol.FirewallError, Message: err.Error(), CheckedAt: m.now()}
		if strings.Contains(err.Error(), "predates") || strings.Contains(err.Error(), "Unknown agent operation") {
			st.State, st.Message = agentprotocol.FirewallUnavailable, "This Server's agent predates firewall reads; upgrade it"
		}
	}
	return m.apply(ctx, t, s, st)
}

// apply keeps a Server's new state and writes its log lines and a ruleset
// change as events. A failed read keeps the last rules, marked with the
// failure, so the page shows how old they are.
func (m *Module) apply(ctx context.Context, t target, s Settings, st agentprotocol.FirewallState) error {
	now := m.now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var prevDigest, prevState string
	_ = tx.QueryRow(ctx, `SELECT digest,state FROM fw_hosts WHERE environment_id::text=$1 FOR UPDATE`, t.ID).Scan(&prevDigest, &prevState)
	// Browsers are told only about news: a changed state or ruleset, or
	// new events. Their own polling keeps the freshness shown current.
	news := prevState != st.State
	if st.State == agentprotocol.FirewallOK {
		engines, _ := json.Marshal(nonNil(st.Engines))
		rules, _ := json.Marshal(nonNil(st.Rules))
		conflicts, _ := json.Marshal(nonNil(st.Conflicts))
		published, _ := json.Marshal(nonNil(st.Published))
		changed := prevDigest != "" && prevDigest != st.Digest
		if _, err = tx.Exec(ctx, `INSERT INTO fw_hosts(environment_id,state,message,controlling,engines,rules,conflicts,published,truncated,digest,log_cursor,log_source,dropped_events,took_ms,checked_at,ok_at,changed_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$15,CASE WHEN $16 THEN $15::timestamptz END)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,message=EXCLUDED.message,controlling=EXCLUDED.controlling,engines=EXCLUDED.engines,rules=EXCLUDED.rules,
 conflicts=EXCLUDED.conflicts,published=EXCLUDED.published,truncated=EXCLUDED.truncated,digest=EXCLUDED.digest,
 log_cursor=CASE WHEN EXCLUDED.log_cursor<>'' THEN EXCLUDED.log_cursor ELSE fw_hosts.log_cursor END,log_source=EXCLUDED.log_source,
 dropped_events=fw_hosts.dropped_events+EXCLUDED.dropped_events,took_ms=EXCLUDED.took_ms,checked_at=EXCLUDED.checked_at,ok_at=EXCLUDED.ok_at,
 changed_at=COALESCE(EXCLUDED.changed_at,fw_hosts.changed_at)`,
			t.ID, st.State, clip(st.Message, 500), st.Controlling, engines, rules, conflicts, published, st.Truncated, st.Digest, st.LogCursor, st.LogSource, st.Dropped, st.TookMillis, now, changed); err != nil {
			return err
		}
		var events []Event
		for _, e := range st.Events {
			events = append(events, Event{At: e.At, Action: e.Action, SrcIP: e.Source, DstIP: e.Destination, Port: e.Port, Proto: e.Proto, Rule: e.Rule, EnvironmentID: t.ID, Weight: 1})
		}
		// The agent sampled what it read; each kept line stands for its share.
		if st.Dropped > 0 && len(events) > 0 {
			w := (st.Dropped + len(events) + len(events) - 1) / len(events)
			for i := range events {
				events[i].Weight = w
			}
		}
		if changed {
			events = append(events, Event{At: now, Action: "ruleset_changed", Rule: st.Controlling, EnvironmentID: t.ID, Weight: 1})
		}
		if len(events) > 0 && s.SourceOn("host_fw") {
			if _, err = m.write(ctx, tx, s, "host_fw", events); err != nil {
				return err
			}
		}
		news = news || changed || len(events) > 0
	} else {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_hosts(environment_id,state,message,checked_at) VALUES($1,$2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,message=EXCLUDED.message,checked_at=EXCLUDED.checked_at`,
			t.ID, st.State, clip(st.Message, 500), now); err != nil {
			return err
		}
	}
	// FW5: WeManageIt's own table, bounded and checked before it is kept;
	// NULL from an agent that answers without it (it predates rule
	// changes). A failed read keeps what was last known, like the rules.
	if mg := cleanManaged(st.Managed); mg != nil || st.State == agentprotocol.FirewallOK {
		var managed any
		if mg != nil {
			managed, _ = json.Marshal(mg)
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_hosts SET managed=$2 WHERE environment_id::text=$1`, t.ID, managed); err != nil {
			return err
		}
	}
	if news {
		if err = live.Publish(ctx, tx, "/environments/"+t.ID+"/firewall"); err != nil {
			return err
		}
		if err = live.Publish(ctx, tx, "/firewall"); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.evaluateDrift(ctx, t.ID)
	return nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

var errNoServer = errors.New("Turn on host management for this Server to read its firewall")
