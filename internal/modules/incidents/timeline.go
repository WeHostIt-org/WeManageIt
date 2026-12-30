package incidents

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// TimelinePage is a page of an incident's merged timeline, newest first.
type TimelinePage struct {
	Items []TimelineItem `json:"items"`
	// Before is the time to pass for the next page; empty ends.
	Before string `json:"before"`
}

// timeline merges the incident's own events, its signals and, through
// Related, what other modules recorded about its resources in the window
// (§4.5). Each source is read as the viewer.
func (m *Module) timeline(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.load(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	before := m.now().Add(time.Minute)
	if s := q.Get("before"); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			platform.Error(w, 400, "before must be an RFC 3339 time")
			return
		}
		before = t
	}
	limit := 200
	if s := q.Get("limit"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 200 {
			limit = n
		}
	}
	sources := []string{"events", "signals", "executions", "changes", "uptime", "drift", "services"}
	if s := q.Get("sources"); s != "" {
		sources = strings.Split(s, ",")
	}
	ctx := r.Context()
	items := []TimelineItem{}
	if slices.Contains(sources, "events") {
		rows, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM incident_events WHERE incident_id::text=$1 AND at<$2 ORDER BY at DESC,id DESC LIMIT $3`, i.ID, before, limit)
		if err != nil {
			platform.Error(w, 500, "Could not load the timeline")
			return
		}
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				continue
			}
			ev := e
			item := TimelineItem{At: e.At, Source: "incident", Kind: e.Kind, Title: eventTitle(e), Actor: e.ActorName, Event: &ev}
			if link, _ := e.Data["link"].(string); strings.HasPrefix(e.Kind, "runbook.") && strings.HasPrefix(link, "#runbook-run/") {
				item.Link = link
			}
			items = append(items, item)
		}
		rows.Close()
	}
	if slices.Contains(sources, "signals") {
		rows, err := m.DB.Query(ctx, `SELECT a.id,a.type,a.level,a.title,a.started_at,a.resolved_at,COALESCE(a.environment_id::text,''),a.resource_kind,a.resource_id
 FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id::text=$1`, i.ID)
		if err == nil {
			reach := platform.Reaching(r, "read")
			for rows.Next() {
				var id int64
				var typ, level, title, env, kind, rid string
				var started time.Time
				var resolved *time.Time
				if rows.Scan(&id, &typ, &level, &title, &started, &resolved, &env, &kind, &rid) != nil {
					continue
				}
				probe := Incident{Resources: alertResources(env, "", kind, rid, "")}
				if !(viewer{reach: reach, everything: platform.Everything(reach)}).readableResources(&probe) {
					continue
				}
				data := map[string]any{"alertId": id, "type": typ, "level": level}
				if started.Before(before) {
					items = append(items, TimelineItem{At: started, Source: "alert", Kind: "opened", Title: title, Data: data})
				}
				if resolved != nil && resolved.Before(before) {
					items = append(items, TimelineItem{At: *resolved, Source: "alert", Kind: "resolved", Title: title, Data: data})
				}
			}
			rows.Close()
		}
	}
	if m.Related != nil && !inTenant(ctx) {
		to := m.now()
		if i.ResolvedAt != nil {
			to = i.ResolvedAt.Add(30 * time.Minute)
		}
		if to.After(before) {
			to = before
		}
		related, err := m.Related(r, RelatedQuery{Resources: i.Resources, From: i.TriggeredAt.Add(-2 * time.Hour), To: to, Sources: sources})
		if err == nil {
			items = append(items, related...)
		}
	}
	sort.SliceStable(items, func(a, b int) bool { return items[a].At.After(items[b].At) })
	out := TimelinePage{Items: items}
	if len(items) > limit {
		out.Items = items[:limit]
		out.Before = items[limit-1].At.Format(time.RFC3339Nano)
	}
	platform.JSON(w, 200, out)
}

// readableResources is readable without the workspace rule, for one
// related record.
func (v viewer) readableResources(i *Incident) bool {
	for _, r := range i.Resources {
		if r.Kind == "container" || r.Kind == "asset" || r.Kind == "workspace_item" {
			continue
		}
		if !v.reach(r.Kind, r.ID) {
			return false
		}
	}
	return true
}

func eventTitle(e Event) string {
	str := func(k string) string { s, _ := e.Data[k].(string); return s }
	switch e.Kind {
	case "state":
		if e.Data["reopened"] == true {
			return "Reopened"
		}
		return "State: " + str("to")
	case "note":
		return "Note"
	case "severity":
		return "Severity changed"
	case "assign":
		if e.Data["removed"] == true {
			return "Responder removed"
		}
		return str("username") + " added as " + str("role")
	case "page":
		if n := str("note"); n != "" {
			return n
		}
		return "Paged " + str("username")
	case "escalate":
		return "Escalated"
	case "signal":
		return "Signal " + str("how") + ": " + str("title")
	case "merge":
		return "Merged in"
	case "suppressed":
		return "Paging suppressed: " + str("reason")
	case "runbook.start":
		return "Runbook started"
	case "runbook.step":
		return "Runbook step"
	case "runbook.finish":
		return "Runbook " + map[string]string{"completed": "completed", "failed": "failed", "abandoned": "abandoned"}[str("state")]
	}
	return strings.ReplaceAll(e.Kind, "_", " ")
}
