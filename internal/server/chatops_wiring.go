package server

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/chatops"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform/tenant"
)

// wireChatOps connects chat platforms (docs/CHATOPS.md) to the incidents
// that alerts belong to, and to the Channels that post alerts.
func wireChatOps(db *pgxpool.Pool, m *chatops.Module, alertModule *alerts.Module, incidentModule *incidents.Module, has func(string) bool) {
	alertModule.ChatPost = m.PostAlert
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
