package netquality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// alertPrefix starts every alert key of this module.
const alertPrefix = "network_quality:"

// troubled is a link that alerts may be about.
type troubled struct {
	id, group, groupName, source, sourceName, target, targetName, state string
	recent                                                              []moment
}

func (t troubled) message() string {
	if t.state == Down {
		return fmt.Sprintf("%s gets no answer from %s any more (group %s).", t.sourceName, t.targetName, t.groupName)
	}
	last := t.recent[len(t.recent)-1]
	return fmt.Sprintf("%s to %s: %.1f%% loss, 95th percentile %.1f ms, jitter %.1f ms (group %s).", t.sourceName, t.targetName,
		lossOf(t.recent), float64(last.P95)/1000, float64(last.Jitter)/1000, t.groupName)
}

// events turns troubled links into alerts. When three or more links to one
// server are in trouble, and at least half of those measured, it is that
// server's network: one alert for it replaces those of its links.
func events(list []troubled, measured map[string]int) []alerts.Event {
	incoming := map[string][]troubled{}
	for _, t := range list {
		if t.target != "" {
			k := t.group + ":" + t.target
			incoming[k] = append(incoming[k], t)
		}
	}
	var out []alerts.Event
	whole := map[string]bool{}
	for _, t := range list {
		k := t.group + ":" + t.target
		in := incoming[k]
		if t.target == "" || whole[k] || len(in) < 3 || 2*len(in) < measured[k] {
			continue
		}
		whole[k] = true
		down := 0
		for _, x := range in {
			if x.state == Down {
				down++
			}
		}
		level, what := "warning", "is degraded"
		if 2*down >= len(in) {
			level, what = "critical", "does not answer"
		}
		out = append(out, alerts.Event{Key: alertPrefix + "server:" + k, Type: alerts.NetworkQuality, Level: level, EnvironmentID: t.target,
			ResourceKind: "environment", ResourceID: t.target, ResourceName: t.targetName, Title: "Network to " + t.targetName + " " + what,
			Message: fmt.Sprintf("%d of the %d measured links to %s in %s are in trouble; %d get no answer.", len(in), max(measured[k], len(in)), t.targetName, t.groupName, down),
			Details: map[string]string{"group": t.groupName, "link": "#observe/network-quality?tab=links&group=" + t.group}})
	}
	for _, t := range list {
		if whole[t.group+":"+t.target] || whole[t.group+":"+t.source] {
			continue
		}
		level, what := "warning", "degraded"
		if t.state == Down {
			level, what = "critical", "down"
		}
		out = append(out, alerts.Event{Key: alertPrefix + "link:" + t.id, Type: alerts.NetworkQuality, Level: level, EnvironmentID: t.source,
			ResourceKind: "environment", ResourceID: t.source, ResourceName: t.sourceName, Title: "Network " + t.sourceName + " to " + t.targetName + " " + what,
			Message: t.message(), Details: map[string]string{"group": t.groupName, "target": t.targetName, "link": "#observe/network-quality?link=" + t.id}})
	}
	return out
}

// reconcileAlerts opens alerts for links in trouble and closes the rest,
// also those of links that left or that nobody measures any more.
func (m *Module) reconcileAlerts(ctx context.Context) error {
	if m.Raise == nil || m.Resolve == nil || m.OpenAlerts == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,g.id::text,g.name,l.source::text,s.name,COALESCE(l.target::text,''),COALESCE(t.name,l.target_name),l.state,l.recent
 FROM netmesh_links l JOIN netmesh_groups g ON g.id=l.group_id JOIN environments s ON s.id=l.source LEFT JOIN environments t ON t.id=l.target
 WHERE l.active AND g.enabled AND g.alerts AND l.state IN ('ok','degraded','down') ORDER BY l.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []troubled
	measured := map[string]int{}
	for rows.Next() {
		var t troubled
		var recent []byte
		if err := rows.Scan(&t.id, &t.group, &t.groupName, &t.source, &t.sourceName, &t.target, &t.targetName, &t.state, &recent); err != nil {
			return err
		}
		if t.target != "" {
			measured[t.group+":"+t.target]++
		}
		if json.Unmarshal(recent, &t.recent) == nil && t.state != OK && len(t.recent) > 0 {
			list = append(list, t)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	open, err := m.OpenAlerts(ctx, alertPrefix)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	var failed error
	for _, e := range events(list, measured) {
		wanted[e.Key] = true
		failed = errors.Join(failed, m.Raise(ctx, e))
	}
	for _, key := range open {
		if wanted[key] {
			continue
		}
		message := "The network recovered."
		if id, ok := strings.CutPrefix(key, alertPrefix+"link:"); ok {
			var state string
			switch err := m.DB.QueryRow(ctx, `SELECT state FROM netmesh_links WHERE id::text=$1 AND active`, id).Scan(&state); {
			case errors.Is(err, pgx.ErrNoRows):
				message = "This link is no longer measured."
			case state == Unknown:
				message = "The server stopped reporting, so the state of this link is unknown."
			case state == Degraded || state == Down:
				message = "Part of a wider problem, or its group no longer alerts."
			}
		}
		failed = errors.Join(failed, m.Resolve(ctx, key, message))
	}
	return failed
}

// Path is a captured network path.
type Path struct {
	ID string `json:"id"`
	// Reason is baseline (healthy, to compare with), degraded, recovered
	// or manual.
	Reason  string                     `json:"reason"`
	At      time.Time                  `json:"at"`
	Address string                     `json:"address"`
	Reached bool                       `json:"reached"`
	Hops    []agentprotocol.NetMeshHop `json:"hops"`
	Error   string                     `json:"error"`
}

const (
	// capturesATick bounds the paths taken in one step, captureGap how
	// often one link's is.
	capturesATick = 10
	captureGap    = 5 * time.Minute
)

// capturePaths takes the paths that are due: of links that changed, and of
// healthy ones whose baseline is old. The step does not wait for them.
func (m *Module) capturePaths(ctx context.Context) {
	if m.Agents.Call == nil || !m.capturing.CompareAndSwap(false, true) {
		return
	}
	type due struct{ id, source, reason string }
	var list []due
	rows, err := m.DB.Query(ctx, `UPDATE netmesh_links l SET path_due='',path_at=$1 FROM (
 SELECT l.id,CASE WHEN l.path_due<>'' THEN l.path_due ELSE 'baseline' END AS reason FROM netmesh_links l JOIN netmesh_groups g ON g.id=l.group_id CROSS JOIN netmesh_settings s
 WHERE l.active AND l.problem='' AND g.capture_paths AND (l.path_at IS NULL OR l.path_at < $2)
 AND (l.path_due<>'' OR (l.state='ok' AND (l.baseline_at IS NULL OR l.baseline_at < $1::timestamptz - make_interval(mins => s.path_minutes))))
 ORDER BY l.path_due='',l.baseline_at NULLS FIRST,l.id LIMIT $3) d WHERE l.id=d.id RETURNING l.id::text,l.source::text,d.reason`, m.now(), m.now().Add(-captureGap), capturesATick)
	if err == nil {
		list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
			var d due
			return d, row.Scan(&d.id, &d.source, &d.reason)
		})
	}
	if err != nil || len(list) == 0 {
		m.capturing.Store(false)
		return
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		defer m.capturing.Store(false)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		for _, d := range list {
			if m.Agents.Online == nil || m.Agents.Online(ctx, d.source) {
				_, _ = m.capture(ctx, d.source, d.id, d.reason)
			}
		}
	}()
}

// capture asks a link's source for the path to its target and keeps it.
func (m *Module) capture(ctx context.Context, source, id, reason string) (Path, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, _ := json.Marshal(agentprotocol.NetMeshTrace{Link: id})
	body, err := m.Agents.Call(ctx, source, agentprotocol.NetMeshTraceTask, body)
	if err != nil {
		return Path{}, err
	}
	var got agentprotocol.NetMeshPath
	if err := json.Unmarshal(body, &got); err != nil || len(got.Hops) > agentprotocol.NetMeshMaxHops {
		return Path{}, errors.New("The server's agent sent an invalid path")
	}
	p := Path{ID: platform.ID(), Reason: reason, At: m.now().UTC(), Address: clip(got.Address, 253), Reached: got.Reached, Hops: []agentprotocol.NetMeshHop{}, Error: clip(got.Error, 300)}
	for i, h := range got.Hops {
		h.TTL = i + 1
		if a, err := netip.ParseAddr(h.Address); err != nil {
			h.Address = ""
		} else {
			h.Address = a.String()
		}
		h.Sent = min(max(h.Sent, 0), 10)
		h.Received = min(max(h.Received, 0), h.Sent)
		h.AvgUs = min(max(h.AvgUs, 0), 60_000_000)
		p.Hops = append(p.Hops, h)
	}
	hops, _ := json.Marshal(p.Hops)
	if _, err := m.DB.Exec(ctx, `INSERT INTO netmesh_paths(id,link_id,at,reason,address,reached,hops,error) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		p.ID, id, p.At, p.Reason, p.Address, p.Reached, hops, p.Error); err != nil {
		return Path{}, errors.New("Could not keep the path")
	}
	// A path taken after recovery is the new healthy one.
	if reason == "baseline" || reason == "recovered" {
		_, _ = m.DB.Exec(ctx, `UPDATE netmesh_links SET baseline_at=$2 WHERE id=$1`, id, p.At)
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM netmesh_paths WHERE link_id=$1 AND id NOT IN (SELECT id FROM netmesh_paths WHERE link_id=$1 ORDER BY at DESC LIMIT 100)`, id)
	return p, nil
}
