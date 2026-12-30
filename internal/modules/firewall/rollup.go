package firewall

// FW8 downsampling: hourly event counts per Server, source and action in
// sec_event_hours, kept SummaryDays (365 by default) while the events
// themselves go after EventDays. The counts hold no addresses, so long
// reports and trends cost nothing in privacy.
//
// The last rollupWindow hours are recomputed from the events each time,
// so they are exact. Events stored late with an older time (an agent
// catching up) are added once through a cursor on the event ID.

import (
	"context"
	"time"
)

// rollupWindow is how many recent hours are recomputed each time.
const rollupWindow = 3 * time.Hour

// schemaLoad: the traffic of an address is found without reading every
// record (TestFirewallLoad).
const schemaLoad = `
CREATE INDEX sec_flows_hourly_remote ON sec_flows_hourly(remote);
INSERT INTO module_migrations VALUES('firewall',22);`

// rollup brings sec_event_hours up to date.
func (m *Module) rollup(ctx context.Context) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// One Core at a time.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('firewall.rollup'))`); err != nil {
		return err
	}
	var cursor int64
	_ = tx.QueryRow(ctx, `SELECT (value#>>'{}')::bigint FROM settings WHERE key='firewall.rollup'`).Scan(&cursor)
	var top int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM sec_events`).Scan(&top); err != nil {
		return err
	}
	start := m.now().UTC().Truncate(time.Hour).Add(-rollupWindow)
	// Older events not yet counted: added to their hours.
	if top > cursor {
		if _, err := tx.Exec(ctx, `INSERT INTO sec_event_hours(hour,environment_id,source,action,events)
 SELECT date_trunc('hour',at),environment_id,source,action,sum(weight) FROM sec_events WHERE id > $1 AND id <= $2 AND at < $3 GROUP BY 1,2,3,4
 ON CONFLICT (hour, COALESCE(environment_id,'00000000-0000-0000-0000-000000000000'::uuid), source, action) DO UPDATE SET events=sec_event_hours.events+EXCLUDED.events`,
			cursor, top, start); err != nil {
			return err
		}
	}
	// Recent hours: recomputed.
	if _, err := tx.Exec(ctx, `DELETE FROM sec_event_hours WHERE hour >= $1`, start); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sec_event_hours(hour,environment_id,source,action,events)
 SELECT date_trunc('hour',at),environment_id,source,action,sum(weight) FROM sec_events WHERE at >= $1 AND id <= $2 GROUP BY 1,2,3,4`, start, top); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('firewall.rollup',to_jsonb($1::bigint)) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, top); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// pruneSummaries removes hourly counts older than SummaryDays.
func (m *Module) pruneSummaries(ctx context.Context, s Settings) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM sec_event_hours WHERE hour < $1`, m.now().Add(-time.Duration(s.SummaryDays)*24*time.Hour))
	return err
}
