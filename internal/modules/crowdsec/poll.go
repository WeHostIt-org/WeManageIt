package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/live"
)

// target is a Server CrowdSec is read on.
type target struct {
	ID, Name, Agent string
}

// source is where decisions and alerts come from: a Server (Env) or a
// Local API connection (LAPI).
type source struct {
	Key, Env, LAPI, Name string
}

func serverSource(t target) source { return source{Key: "env:" + t.ID, Env: t.ID, Name: t.Name} }
func connSource(id, name string) source {
	return source{Key: "lapi:" + id, LAPI: id, Name: name}
}

// nullable is a UUID column value: nil when empty.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// eligible are the agent-managed Servers CrowdSec is read on: with host
// management on, in editions that run it.
func (m *Module) eligible() string {
	if !m.HostManagement {
		return `SELECT e.id::text,e.name,substr(e.endpoint,9) FROM environments e WHERE e.endpoint LIKE 'agent://%'`
	}
	return `SELECT e.id::text,e.name,substr(e.endpoint,9) FROM environments e
 JOIN host_management h ON h.environment_id=e.id AND h.enabled
 WHERE e.endpoint LIKE 'agent://%'`
}

// Run reads due Servers and Local APIs every minute, and prunes and
// truncates history daily, until ctx ends; scheduled backups run in a
// loop of their own. Only the leading Core runs it.
func (m *Module) Run(ctx context.Context) {
	go m.backupLoop(ctx)
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var pruned time.Time
	for {
		m.interrupted(ctx)
		m.pollDue(ctx)
		m.pollLAPIs(ctx, false)
		if m.now().Sub(pruned) > 24*time.Hour {
			if err := m.prune(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "CrowdSec: pruning history failed", "error", err)
			}
			pruned = m.now()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// interrupted fails requests whose Core stopped before they finished. A
// plan run is given its own, longer time; one Core lost is marked
// unsettled, so the Server's one-plan lock holds until the agent reports
// that no change runs there (readConfig).
func (m *Module) interrupted(ctx context.Context) {
	tag, err := m.DB.Exec(ctx, `UPDATE crowdsec_requests SET state='failed',finished_at=$1,
 message='Interrupted: WeManageIt stopped before it finished; check CrowdSec and ask again',
 params=CASE WHEN op='plan-apply' THEN params || '{"unsettled":true}'::jsonb ELSE params END
 WHERE state IN ('queued','running') AND COALESCE(started_at,created_at) < CASE WHEN op='plan-apply' THEN $3::timestamptz ELSE $2::timestamptz END`,
		m.now(), m.now().Add(-requestTimeout-time.Minute), m.now().Add(-planRunTimeout-time.Minute))
	if err == nil && tag.RowsAffected() > 0 {
		_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	}
}

// pollDue asks the Servers whose last answer is older than their interval.
func (m *Module) pollDue(ctx context.Context) {
	if m.Status == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	every := time.Duration(s.PollMinutes)*time.Minute - 30*time.Second
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+m.eligible()+`) t(id,name,agent)
 LEFT JOIN crowdsec_servers s ON s.environment_id::text=t.id
 WHERE s.checked_at IS NULL OR s.checked_at < $1::timestamptz - CASE WHEN s.state IN ('not_installed','unavailable') THEN $3::interval ELSE $2::interval END
 ORDER BY s.checked_at NULLS FIRST LIMIT 200`, m.now(), every, absentEvery)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "CrowdSec: listing Servers failed", "error", err)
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
	sem := make(chan struct{}, parallel)
	done := make(chan struct{})
	for _, t := range due {
		sem <- struct{}{}
		go func(t target) {
			defer func() { <-sem; done <- struct{}{} }()
			if err := m.poll(ctx, t); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "CrowdSec: reading Server failed", "server_id", t.ID, "server", t.Name, "error", err)
			}
		}(t)
	}
	for range due {
		<-done
	}
}

// poll reads one Server's CrowdSec and keeps what it found.
func (m *Module) poll(ctx context.Context, t target) error {
	if _, busy := m.refreshing.LoadOrStore(t.ID, true); busy {
		return nil
	}
	defer m.refreshing.Delete(t.ID)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	st, err := m.Status(ctx, t.Agent)
	if err != nil {
		st = agentprotocol.CrowdSecStatus{State: agentprotocol.CrowdSecError, Message: err.Error(), CheckedAt: m.now()}
		if strings.Contains(err.Error(), "Unknown agent operation") {
			st.State, st.Message = agentprotocol.CrowdSecUnavailable, "This Server's agent predates CrowdSec status; upgrade it"
		}
	}
	return m.apply(ctx, t, st)
}

// apply keeps a Server's new status: decisions and alerts like any source,
// bouncers, machines, hub items, allowlists and counts replaced. A failed
// or stopped read keeps what was last read; CrowdSec gone clears it.
func (m *Module) apply(ctx context.Context, t target, st agentprotocol.CrowdSecStatus) error {
	now := m.now().UTC()
	src := serverSource(t)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var prevState string
	var okAt *time.Time
	_ = tx.QueryRow(ctx, `SELECT state,ok_at FROM crowdsec_servers WHERE environment_id::text=$1 FOR UPDATE`, t.ID).Scan(&prevState, &okAt)
	var fresh []agentprotocol.CrowdSecDecision
	switch st.State {
	case agentprotocol.CrowdSecOK:
		if fresh, err = m.keep(ctx, tx, src, st.Decisions, st.Alerts, okAt == nil, now); err != nil {
			return err
		}
		if err = replaceServer(ctx, tx, t.ID, st); err != nil {
			return err
		}
		if err = markSeen(ctx, tx, t.ID, st, now); err != nil {
			return err
		}
	case agentprotocol.CrowdSecNotInstalled, agentprotocol.CrowdSecUnavailable:
		for _, table := range []string{"crowdsec_decisions", "crowdsec_bouncers", "crowdsec_machines", "crowdsec_hub", "crowdsec_allowlists", "crowdsec_counts"} {
			if _, err = tx.Exec(ctx, `DELETE FROM `+table+` WHERE environment_id::text=$1`, t.ID); err != nil {
				return err
			}
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_servers(environment_id,state,version,mode,message,lapi,truncated,checked_at,ok_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $2='ok' THEN $8::timestamptz END)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,version=CASE WHEN EXCLUDED.version<>'' THEN EXCLUDED.version ELSE crowdsec_servers.version END,
 mode=CASE WHEN EXCLUDED.mode<>'' THEN EXCLUDED.mode ELSE crowdsec_servers.mode END,message=EXCLUDED.message,
 lapi=CASE WHEN EXCLUDED.state='ok' THEN EXCLUDED.lapi ELSE crowdsec_servers.lapi END,truncated=EXCLUDED.truncated,
 checked_at=EXCLUDED.checked_at,ok_at=COALESCE(EXCLUDED.ok_at,crowdsec_servers.ok_at)`,
		t.ID, st.State, st.Version, st.Mode, clip(st.Message, 500), st.LAPI, st.Truncated, now); err != nil {
		return err
	}
	if err = publish(ctx, tx, src); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	return m.evaluateServer(ctx, t, prevState, st, fresh)
}

func publish(ctx context.Context, tx pgx.Tx, src source) error {
	if src.Env != "" {
		if err := live.Publish(ctx, tx, "/environments/"+src.Env+"/crowdsec"); err != nil {
			return err
		}
	}
	return live.Publish(ctx, tx, "/crowdsec")
}

// community reports whether a decision comes from a community blocklist,
// which arrives in bulk and is not counted as new detections.
func community(origin string) bool {
	o := strings.ToLower(origin)
	return o == "capi" || o == "lists"
}

// keep replaces a source's decisions and adds its new alerts. New and gone
// decisions become history and new ones (not community blocklists) are
// counted; the first read of a source records what is there without
// either. It returns the decisions that are new.
func (m *Module) keep(ctx context.Context, tx pgx.Tx, src source, decisions []agentprotocol.CrowdSecDecision, alerts []agentprotocol.CrowdSecAlert, first bool, now time.Time) ([]agentprotocol.CrowdSecDecision, error) {
	prev := map[int64]agentprotocol.CrowdSecDecision{}
	rows, err := tx.Query(ctx, `SELECT decision_id,origin,type,scope,value,scenario FROM crowdsec_decisions WHERE source=$1`, src.Key)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d agentprotocol.CrowdSecDecision
		if rows.Scan(&d.ID, &d.Origin, &d.Type, &d.Scope, &d.Value, &d.Scenario) == nil {
			prev[d.ID] = d
		}
	}
	rows.Close()
	seen := map[int64]bool{}
	var fresh []agentprotocol.CrowdSecDecision
	ids := []int64{}
	var origins, types, scopes, values, scenarios, countries, asNames []string
	var untils []*time.Time
	var simulated []bool
	for _, d := range decisions {
		if d.Value == "" || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		if _, ok := prev[d.ID]; !ok && !first {
			fresh = append(fresh, d)
		}
		ids, origins, types, scopes, values, scenarios = append(ids, d.ID), append(origins, clip(d.Origin, 100)), append(types, clip(d.Type, 50)), append(scopes, clip(d.Scope, 50)), append(values, clip(d.Value, 200)), append(scenarios, clip(d.Scenario, 300))
		untils, simulated, countries, asNames = append(untils, d.Until), append(simulated, d.Simulated), append(countries, clip(d.Country, 8)), append(asNames, clip(d.ASName, 200))
	}
	if _, err = tx.Exec(ctx, `DELETE FROM crowdsec_decisions WHERE source=$1 AND NOT (decision_id = ANY($2))`, src.Key, ids); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_decisions(source,environment_id,lapi_id,decision_id,origin,type,scope,value,scenario,until,simulated,country,as_name,first_seen)
 SELECT $1,$2::uuid,$3::uuid,u.* ,$14::timestamptz FROM unnest($4::bigint[],$5::text[],$6::text[],$7::text[],$8::text[],$9::text[],$10::timestamptz[],$11::boolean[],$12::text[],$13::text[]) u
 ON CONFLICT(source,decision_id) DO UPDATE SET until=EXCLUDED.until,origin=EXCLUDED.origin,type=EXCLUDED.type,scenario=EXCLUDED.scenario`,
		src.Key, nullable(src.Env), nullable(src.LAPI), ids, origins, types, scopes, values, scenarios, untils, simulated, countries, asNames, now); err != nil {
		return nil, err
	}
	if !first {
		var kinds, evValues, evScopes, evTypes, evOrigins, evScenarios []string
		for _, d := range fresh {
			kinds, evValues, evScopes, evTypes, evOrigins, evScenarios = append(kinds, "decision"), append(evValues, clip(d.Value, 200)), append(evScopes, d.Scope), append(evTypes, d.Type), append(evOrigins, d.Origin), append(evScenarios, clip(d.Scenario, 300))
		}
		for id, d := range prev {
			if !seen[id] {
				kinds, evValues, evScopes, evTypes, evOrigins, evScenarios = append(kinds, "ended"), append(evValues, d.Value), append(evScopes, d.Scope), append(evTypes, d.Type), append(evOrigins, d.Origin), append(evScenarios, d.Scenario)
			}
		}
		// Community blocklists come and go in thousands: their history is
		// left out, as their counts are.
		keptKinds, keptValues, keptScopes, keptTypes, keptOrigins, keptScenarios := []string{}, []string{}, []string{}, []string{}, []string{}, []string{}
		for i := range kinds {
			if !community(evOrigins[i]) {
				keptKinds, keptValues, keptScopes, keptTypes, keptOrigins, keptScenarios = append(keptKinds, kinds[i]), append(keptValues, evValues[i]), append(keptScopes, evScopes[i]), append(keptTypes, evTypes[i]), append(keptOrigins, evOrigins[i]), append(keptScenarios, evScenarios[i])
			}
		}
		if len(keptKinds) > 0 {
			if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_events(source,environment_id,lapi_id,kind,value,scope,type,origin,scenario,at)
 SELECT $1,$2::uuid,$3::uuid,k,v,s,t,o,sc,$10 FROM unnest($4::text[],$5::text[],$6::text[],$7::text[],$8::text[],$9::text[]) AS u(k,v,s,t,o,sc)`,
				src.Key, nullable(src.Env), nullable(src.LAPI), keptKinds, keptValues, keptScopes, keptTypes, keptOrigins, keptScenarios, now); err != nil {
				return nil, err
			}
		}
		n := 0
		for _, d := range fresh {
			if !community(d.Origin) {
				n++
			}
		}
		if n > 0 {
			if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_buckets(source,environment_id,lapi_id,bucket,decisions) VALUES($1,$2::uuid,$3::uuid,$4,$5)
 ON CONFLICT(source,bucket) DO UPDATE SET decisions=crowdsec_buckets.decisions+EXCLUDED.decisions`, src.Key, nullable(src.Env), nullable(src.LAPI), now.Truncate(bucket), n); err != nil {
				return nil, err
			}
		}
	}
	for _, a := range alerts {
		at := now
		if a.CreatedAt != nil {
			at = *a.CreatedAt
		}
		if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_alerts(source,environment_id,lapi_id,alert_id,scenario,source_scope,source_value,country,as_name,as_number,events_count,decisions,machine_id,created_at)
 VALUES($1,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT(source,alert_id) DO UPDATE SET decisions=EXCLUDED.decisions,events_count=EXCLUDED.events_count
 WHERE NOT crowdsec_alerts.truncated`,
			src.Key, nullable(src.Env), nullable(src.LAPI), a.ID, clip(a.Scenario, 300), clip(a.SourceScope, 50), clip(a.SourceValue, 200), clip(a.Country, 8), clip(a.ASName, 200), clip(a.ASNumber, 20), a.EventsCount, a.Decisions, clip(a.MachineID, 200), at); err != nil {
			return nil, err
		}
	}
	return fresh, nil
}

// replaceServer replaces what only a Server read gives: bouncers,
// machines, hub items, allowlists and decision counts.
func replaceServer(ctx context.Context, tx pgx.Tx, env string, st agentprotocol.CrowdSecStatus) error {
	for _, table := range []string{"crowdsec_bouncers", "crowdsec_machines", "crowdsec_hub", "crowdsec_allowlists", "crowdsec_counts"} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE environment_id::text=$1`, env); err != nil {
			return err
		}
	}
	for _, b := range st.Bouncers {
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_bouncers(environment_id,name,ip_address,type,version,auth_type,valid,last_pull) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
			env, clip(b.Name, 200), clip(b.IPAddress, 100), clip(b.Type, 100), clip(b.Version, 50), clip(b.AuthType, 50), b.Valid, b.LastPull); err != nil {
			return err
		}
	}
	for _, x := range st.Machines {
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_machines(environment_id,machine_id,ip_address,version,auth_type,validated,last_heartbeat) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`,
			env, clip(x.MachineID, 200), clip(x.IPAddress, 100), clip(x.Version, 50), clip(x.AuthType, 50), x.Validated, x.LastHeartbeat); err != nil {
			return err
		}
	}
	for _, h := range st.Hub {
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_hub(environment_id,kind,name,status,local_version,latest_version,update_available,tainted) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
			env, clip(h.Kind, 50), clip(h.Name, 200), clip(h.Status, 100), clip(h.LocalVersion, 50), clip(h.LatestVersion, 50), h.UpdateAvailable, h.Tainted); err != nil {
			return err
		}
	}
	for _, a := range st.Allowlist {
		items, _ := json.Marshal(a.Items)
		if a.Items == nil {
			items = []byte("[]")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_allowlists(environment_id,name,description,items) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, env, clip(a.Name, 200), clip(a.Description, 500), items); err != nil {
			return err
		}
	}
	for _, c := range st.Counts {
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_counts(environment_id,reason,origin,action,count) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
			env, clip(c.Reason, 300), clip(c.Origin, 100), clip(c.Action, 50), c.Count); err != nil {
			return err
		}
	}
	return nil
}

// prune removes history older than the settings keep, and truncates the
// addresses in history, alerts and requests older than intrusion.FullDays.
func (m *Module) prune(ctx context.Context) error {
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	keep := now.Add(-time.Duration(s.EventDays) * 24 * time.Hour)
	for _, q := range []string{
		`DELETE FROM crowdsec_events WHERE at < $1`,
		`DELETE FROM crowdsec_alerts WHERE created_at < $1`,
		`DELETE FROM crowdsec_buckets WHERE bucket < $1`,
		`DELETE FROM crowdsec_requests WHERE created_at < $1 AND state NOT IN ('approval','queued','running')`,
	} {
		if _, err = m.DB.Exec(ctx, q, keep); err != nil {
			return err
		}
	}
	return m.truncate(ctx, now.Add(-intrusion.FullDays*24*time.Hour))
}

// truncate shortens the addresses kept before cutoff to their network
// (intrusion.Truncate): decision history, alerts and finished requests.
// Active decisions keep their full value while CrowdSec holds them, so
// they can be lifted.
func (m *Module) truncate(ctx context.Context, cutoff time.Time) error {
	type table struct{ name, key, xkey, value, at, extra string }
	for _, t := range []table{
		{"crowdsec_events", "id::text", "x.id::text", "value", "at", ""},
		{"crowdsec_alerts", "source||':'||alert_id", "x.source||':'||x.alert_id", "source_value", "created_at", ""},
		{"crowdsec_requests", "id::text", "x.id::text", "value", "created_at", " AND state NOT IN ('approval','queued','running')"},
	} {
		for {
			rows, err := m.DB.Query(ctx, `SELECT `+t.key+`,`+t.value+` FROM `+t.name+` WHERE NOT truncated AND `+t.at+` < $1`+t.extra+` LIMIT 1000`, cutoff)
			if err != nil {
				return err
			}
			var keys, values []string
			for rows.Next() {
				var k, v string
				if rows.Scan(&k, &v) == nil {
					keys, values = append(keys, k), append(values, intrusion.Truncate(v))
				}
			}
			rows.Close()
			if len(keys) == 0 {
				break
			}
			if _, err = m.DB.Exec(ctx, `UPDATE `+t.name+` x SET `+t.value+`=u.v,truncated=true FROM unnest($1::text[],$2::text[]) u(k,v) WHERE `+t.xkey+`=u.k`, keys, values); err != nil {
				return err
			}
			if len(keys) < 1000 {
				break
			}
		}
	}
	return nil
}

var errNoAgent = errors.New("CrowdSec needs an agent-managed Server")
