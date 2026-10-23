package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform"
)

// incidentRelated reads what other modules recorded about an incident's
// resources within its window, for the timeline (incidents-oncall.md
// §4.5): executions on them, audited changes and deployments (action,
// actor, resource and outcome; never details), and uptime state changes.
// The incident's own visibility already required reading every resource.
func incidentRelated(db *pgxpool.Pool) func(r *http.Request, q incidents.RelatedQuery) ([]incidents.TimelineItem, error) {
	return func(r *http.Request, q incidents.RelatedQuery) ([]incidents.TimelineItem, error) {
		ctx := r.Context()
		ids, monitors := []string{}, []string{}
		for _, res := range q.Resources {
			switch res.Kind {
			case "server", "stack", "swarm", "backup-policy":
				ids = append(ids, res.ID)
			case "container":
				if res.EnvironmentID != "" {
					ids = append(ids, res.EnvironmentID)
				}
			case "uptime-monitor":
				monitors = append(monitors, res.ID)
			}
		}
		out := []incidents.TimelineItem{}
		want := func(s string) bool { return len(q.Sources) == 0 || slices.Contains(q.Sources, s) }
		patterns := make([]string, len(ids))
		for i, id := range ids {
			patterns[i] = "%" + strings.ReplaceAll(id, "%", "") + "%"
		}
		if want("executions") && len(patterns) > 0 {
			rows, err := db.Query(ctx, `SELECT id::text,kind,label,actor,state,COALESCE(finished_at,started_at,created_at) FROM jobs
 WHERE resource LIKE ANY($1) AND created_at BETWEEN $2 AND $3 ORDER BY created_at DESC LIMIT 100`, patterns, q.From, q.To)
			if err == nil {
				for rows.Next() {
					var it incidents.TimelineItem
					var id, kind string
					if rows.Scan(&id, &kind, &it.Title, &it.Actor, &it.Outcome, &it.At) == nil {
						it.Source, it.Kind, it.Link = "execution", kind, "#Executions?job="+id
						out = append(out, it)
					}
				}
				rows.Close()
			}
		}
		if want("changes") && len(patterns) > 0 {
			rows, err := db.Query(ctx, `SELECT action,actor,resource,outcome,created_at FROM audit WHERE category IN ('change','execution') AND resource LIKE ANY($1)
 AND created_at BETWEEN $2 AND $3 AND action NOT LIKE 'incident.%' ORDER BY created_at DESC LIMIT 100`, patterns, q.From, q.To)
			if err == nil {
				for rows.Next() {
					var it incidents.TimelineItem
					var action, resource string
					if rows.Scan(&action, &it.Actor, &resource, &it.Outcome, &it.At) == nil {
						it.Source, it.Kind, it.Title = "change", action, action+" "+resource
						if strings.Contains(action, "deploy") || strings.HasPrefix(action, "release.") || strings.HasPrefix(action, "gitops.") {
							it.Source = "deployment"
						}
						out = append(out, it)
					}
				}
				rows.Close()
			}
		}
		if want("uptime") && len(monitors) > 0 {
			reach := platform.Reaching(r, "read")
			rows, err := db.Query(ctx, `SELECT b.monitor_id::text,m.name,b.status,b.message,b.at FROM uptime_beats b JOIN uptime_monitors m ON m.id=b.monitor_id
 WHERE b.important AND b.monitor_id::text=ANY($1) AND b.at BETWEEN $2 AND $3 ORDER BY b.at DESC LIMIT 100`, monitors, q.From, q.To)
			if err == nil {
				for rows.Next() {
					var it incidents.TimelineItem
					var id, name, message string
					var status int
					if rows.Scan(&id, &name, &status, &message, &it.At) == nil && reach("uptime-monitor", id) {
						state := map[int]string{0: "down", 1: "up", 2: "pending", 3: "maintenance"}[status]
						it.Source, it.Kind, it.Title, it.Link = "uptime", state, name+" is "+state+": "+message, "#monitor/"+id
						out = append(out, it)
					}
				}
				rows.Close()
			}
		}
		return out, nil
	}
}
