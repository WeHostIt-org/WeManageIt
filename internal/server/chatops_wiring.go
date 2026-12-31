package server

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/chatops"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/platform/tenant"
)

// wireChatOps connects chat platforms (docs/CHATOPS.md) to the incidents
// that alerts belong to, and to the Channels that post alerts.
func wireChatOps(db *pgxpool.Pool, m *chatops.Module, alertModule *alerts.Module, incidentModule *incidents.Module, runbookModule *runbooks.Module, has func(string) bool) {
	alertModule.ChatPost = m.PostAlert
	// A command of the control panel may be for one group's members only.
	m.InGroup = func(ctx context.Context, user, group string) bool {
		var in bool
		_ = db.QueryRow(tenant.AsPlatform(ctx), `SELECT EXISTS(SELECT 1 FROM iam_groups g WHERE g.id::text=$2 AND (g.everyone OR EXISTS(SELECT 1 FROM iam_group_members x WHERE x.group_id=g.id AND x.user_id::text=$1)))`, user, group).Scan(&in)
		return in
	}
	// How an execution ended is told to whoever started it from chat, who
	// was given its ID then; its output is not.
	m.RunStates = func(ctx context.Context, ids []string) (map[string]chatops.RunState, error) {
		rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT id::text,state,label,COALESCE(extract(epoch FROM finished_at-started_at),0)::float8 FROM jobs WHERE id::text=ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]chatops.RunState{}
		for rows.Next() {
			var id string
			var x chatops.RunState
			var seconds float64
			if err := rows.Scan(&id, &x.State, &x.Label, &seconds); err != nil {
				return nil, err
			}
			x.Took = time.Duration(seconds * float64(time.Second))
			out[id] = x
		}
		return out, rows.Err()
	}
	// The charts of alerts come from Monitoring's own samples, which are
	// there without Observe.
	m.Usage = func(ctx context.Context, server, metric string, back time.Duration) ([]float64, error) {
		column := map[string]string{"cpu": "cpu", "memory": "memory_used::float8*100/NULLIF(memory_total,0)", "disk": "disk_used::float8*100/NULLIF(disk_total,0)"}[metric]
		if column == "" {
			return nil, nil
		}
		rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT avg(`+column+`)::float8 v FROM host_metrics WHERE environment_id::text=$1 AND at>=now()-make_interval(secs=>$2) GROUP BY date_bin(make_interval(secs=>$3),at,TIMESTAMPTZ '2000-01-01') HAVING avg(`+column+`) IS NOT NULL ORDER BY min(at)`,
			server, back.Seconds(), max(back.Seconds()/180, 60))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[float64])
	}
	if runbookModule != nil && has("runbooks") {
		m.RunbookFor = func(ctx context.Context, a alerts.Alert) string {
			about := runbooks.IncidentRef{AlertTypes: []string{a.Type}}
			if a.EnvironmentID != "" {
				about.EnvironmentIDs = []string{a.EnvironmentID}
			}
			if a.ResourceKind == "stack" && a.ResourceID != "" {
				about.Resources = [][2]string{{"stack", a.ResourceID}}
			}
			_, hash := runbookModule.IncidentLink(tenant.With(tenant.AsPlatform(ctx), tenant.Platform), about)
			return strings.TrimPrefix(hash, "#runbook/")
		}
	}
	if !has("incidents") {
		return
	}
	m.IncidentOf = func(ctx context.Context, alert int64) string {
		var id string
		_ = db.QueryRow(tenant.With(ctx, tenant.Platform), `SELECT i.id::text FROM incidents i JOIN incident_signals s ON s.incident_id=i.id WHERE s.alert_id=$1 AND i.resolved_at IS NULL ORDER BY s.id DESC LIMIT 1`, alert).Scan(&id)
		return id
	}
	m.AlertsOf = func(ctx context.Context, incident string) []int64 {
		rows, err := db.Query(tenant.With(ctx, tenant.Platform), `SELECT DISTINCT alert_id FROM incident_signals WHERE incident_id::text=$1 AND alert_id IS NOT NULL LIMIT 200`, incident)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				out = append(out, id)
			}
		}
		return out
	}
	incidentModule.Changed = chainIncident(incidentModule.Changed, func(ctx context.Context, c incidents.Change) {
		var by string
		if c.Event == "incident.acknowledged" {
			_ = db.QueryRow(ctx, `SELECT COALESCE(u.username,'') FROM incidents i LEFT JOIN users u ON u.id=i.acknowledged_by WHERE i.id::text=$1`, c.ID).Scan(&by)
		}
		m.IncidentChanged(ctx, c.ID, c.Event, c.Number, by)
	})
}
