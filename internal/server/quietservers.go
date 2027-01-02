package server

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/plugins"
)

// serverAlerts are the alerts a plugin is told of: about the Server itself.
// The titles of others name containers, images, secrets or detections, and
// that there is one at all can be news to whoever broke in.
var serverAlerts = append([]string{alerts.ServerUnreachable}, alerts.UsageTypes...)

// maxQuietServers is the most Servers a plugin is told about.
const maxQuietServers = 50

// quietServers says how the Servers are doing that an administrator chose
// for a plugin connection's quiet times (plugin API 27). Backups that cannot
// be read are left out rather than failing the rest.
func quietServers(ctx context.Context, db *pgxpool.Pool, m *changes.Module, plugin, connection string, backups func(context.Context, []string) (backuppolicies.PluginCoverage, error)) ([]plugins.ServerState, error) {
	ids, quiet, err := m.QuietServers(ctx, plugin, connection)
	if err != nil || len(ids) == 0 {
		return []plugins.ServerState{}, err
	}
	rows, err := db.Query(ctx, `SELECT e.id::text,e.name,h.at,COALESCE(h.cpu,0),COALESCE(h.memory_used,0),COALESCE(h.memory_total,0),COALESCE(h.disk_used,0),COALESCE(h.disk_total,0)
 FROM environments e LEFT JOIN LATERAL (SELECT * FROM host_metrics WHERE environment_id=e.id AND at>now()-interval '10 minutes' ORDER BY at DESC LIMIT 1) h ON true
 WHERE e.id=ANY($1::uuid[]) ORDER BY e.name LIMIT $2`, ids, maxQuietServers)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (s plugins.ServerState, err error) {
		s.Alerts = []plugins.ServerAlert{}
		return s, r.Scan(&s.ID, &s.Name, &s.At, &s.CPU, &s.MemoryUsed, &s.MemoryTotal, &s.DiskUsed, &s.DiskTotal)
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	at := map[string]*plugins.ServerState{}
	ids = ids[:0]
	for i := range out {
		at[out[i].ID] = &out[i]
		ids = append(ids, out[i].ID)
		if quiet != nil {
			out[i].Quiet = &plugins.ServerQuiet{Title: quiet.Title, Until: quiet.Until}
		}
	}
	rows, err = db.Query(ctx, `SELECT environment_id::text,level,title,started_at FROM (SELECT *,row_number() OVER (PARTITION BY environment_id ORDER BY level='critical' DESC,started_at DESC) n
 FROM alerts WHERE environment_id=ANY($1::uuid[]) AND resolved_at IS NULL AND level IN ('warning','critical') AND type=ANY($2)) a WHERE n<=10 ORDER BY n`, ids, serverAlerts)
	if err != nil {
		return nil, err
	}
	var id string
	var a plugins.ServerAlert
	if _, err = pgx.ForEachRow(rows, []any{&id, &a.Level, &a.Title, &a.Since}, func() error {
		at[id].Alerts = append(at[id].Alerts, a)
		return nil
	}); err != nil {
		return nil, err
	}
	cover, err := backups(ctx, ids)
	if err != nil {
		slog.WarnContext(ctx, "The backups of a plugin's Servers could not be read", "plugin", plugin, "error", err)
		return out, nil
	}
	for _, s := range cover.Servers {
		for _, r := range s.Resources {
			if r.Kind == "host" && at[s.ID] != nil {
				at[s.ID].Backup = &plugins.ServerBackup{Status: r.Status, LastCopy: r.LastCopy, LastVerified: r.LastVerified}
			}
		}
	}
	return out, nil
}
