package crowdsec

import (
	"context"
	"net/netip"
	"time"

	"wemanageit/internal/metrics"
	"wemanageit/internal/modules/inventory"
)

// Samples are CrowdSec's metrics on Core's /metrics, which Observe reads
// like the rest of WeManageIt's own (docs/METRICS.md). Sources are labelled
// by their Server's or connection's name.
func (m *Module) Samples(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out []metrics.Sample
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(e.name,l.name,d.source),d.origin,d.type,count(*) FROM crowdsec_decisions d
 LEFT JOIN environments e ON e.id=d.environment_id LEFT JOIN crowdsec_lapis l ON l.id=d.lapi_id GROUP BY 1,2,3 ORDER BY 1,2,3 LIMIT 2000`)
	if err != nil {
		return nil
	}
	for rows.Next() {
		var src, origin, typ string
		var n float64
		if rows.Scan(&src, &origin, &typ, &n) == nil {
			out = append(out, metrics.Sample{Name: "wmi_crowdsec_active_decisions", Help: "Active CrowdSec decisions, by Server or connection, origin and type.",
				Labels: []string{"source", src, "origin", origin, "type", typ}, Value: n})
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT COALESCE(e.name,l.name,a.source),count(*) FROM crowdsec_alerts a
 LEFT JOIN environments e ON e.id=a.environment_id LEFT JOIN crowdsec_lapis l ON l.id=a.lapi_id WHERE a.created_at>$1 GROUP BY 1 ORDER BY 1 LIMIT 2000`, m.now().Add(-24*time.Hour))
	if err != nil {
		return out
	}
	for rows.Next() {
		var src string
		var n float64
		if rows.Scan(&src, &n) == nil {
			out = append(out, metrics.Sample{Name: "wmi_crowdsec_alerts_24h", Help: "CrowdSec alerts in the last 24 hours, by Server or connection.", Labels: []string{"source", src}, Value: n})
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT e.name,b.name,b.last_pull FROM crowdsec_bouncers b JOIN environments e ON e.id=b.environment_id WHERE b.valid AND b.last_pull IS NOT NULL ORDER BY 1,2 LIMIT 2000`)
	if err != nil {
		return out
	}
	now := m.now()
	for rows.Next() {
		var server, name string
		var at time.Time
		if rows.Scan(&server, &name, &at) == nil {
			out = append(out, metrics.Sample{Name: "wmi_crowdsec_bouncer_lag_seconds", Help: "Seconds since a CrowdSec bouncer last pulled decisions, by Server and bouncer.",
				Labels: []string{"server", server, "bouncer", name}, Value: now.Sub(at).Seconds()})
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT scenario,count(*) FROM crowdsec_decisions WHERE lower(origin) NOT IN ('capi','lists') GROUP BY 1 ORDER BY 2 DESC LIMIT 50`)
	if err != nil {
		return out
	}
	for rows.Next() {
		var scenario string
		var n float64
		if rows.Scan(&scenario, &n) == nil {
			out = append(out, metrics.Sample{Name: "wmi_crowdsec_decisions_by_scenario", Help: "Active CrowdSec decisions by scenario, community blocklists left out (top 50).",
				Labels: []string{"scenario", scenario}, Value: n})
		}
	}
	rows.Close()
	return out
}

// local reports whether an address a Local API saw is its own host.
func local(addr string) bool {
	a, err := netip.ParseAddr(addr)
	return addr == "" || (err == nil && a.Unmap().IsLoopback())
}

// InventorySource contributes CrowdSec bouncers and machines to the
// inventory: a bouncer runs on the Server at its address (the Local API's
// own Server when it pulls locally), and a Server is monitored by the
// machine reading its logs.
func (m *Module) InventorySource() inventory.Source {
	return inventory.Source{Name: "crowdsec", Collect: func(ctx context.Context) (inventory.Batch, error) {
		b := inventory.Batch{Complete: true}
		rows, err := m.DB.Query(ctx, `SELECT environment_id::text,name,ip_address,type,version,valid,last_pull FROM crowdsec_bouncers ORDER BY environment_id,name`)
		if err != nil {
			return b, err
		}
		for rows.Next() {
			var env, name, ip, typ, version string
			var valid bool
			var pull *time.Time
			if rows.Scan(&env, &name, &ip, &typ, &version, &valid, &pull) != nil {
				continue
			}
			key := "crowdsec-bouncer:" + env + "/" + name
			b.Assets = append(b.Assets, inventory.Asset{Key: key, Kind: "crowdsec-bouncer", Name: name, Ref: env + "/" + name, PermKind: "server", PermID: env, Scope: env,
				Facts: map[string]any{"type": typ, "version": version, "valid": valid, "address": ip, "lastPull": pull}})
			e := inventory.Edge{From: key, Type: inventory.RunsOn, Via: "crowdsec", Rule: "crowdsec.bouncer"}
			if local(ip) {
				e.To = "server:" + env
			} else {
				e.ToIdent = "ip:" + ip
			}
			b.Edges = append(b.Edges, e)
		}
		rows.Close()
		rows, err = m.DB.Query(ctx, `SELECT environment_id::text,machine_id,ip_address,version,validated,last_heartbeat FROM crowdsec_machines ORDER BY environment_id,machine_id`)
		if err != nil {
			return b, err
		}
		for rows.Next() {
			var env, id, ip, version string
			var validated bool
			var beat *time.Time
			if rows.Scan(&env, &id, &ip, &version, &validated, &beat) != nil {
				continue
			}
			key := "crowdsec-machine:" + env + "/" + id
			b.Assets = append(b.Assets, inventory.Asset{Key: key, Kind: "crowdsec-machine", Name: id, Ref: env + "/" + id, PermKind: "server", PermID: env, Scope: env,
				Facts: map[string]any{"version": version, "validated": validated, "address": ip, "lastHeartbeat": beat}})
			e := inventory.Edge{To: key, Type: inventory.MonitoredBy, Via: "crowdsec", Rule: "crowdsec.machine"}
			if local(ip) {
				e.From = "server:" + env
			} else {
				e.FromIdent = "ip:" + ip
			}
			b.Edges = append(b.Edges, e)
		}
		rows.Close()
		return b, nil
	}}
}
