package server

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/notify"
)

// TestNotifyInternalEvents covers WeManageIt's own events other than
// alerts (executions, backup runs, image updates, Flow events) and the Run
// Flow step with its Notification Event trigger (docs/NOTIFICATIONS.md#events,
// #run-flow).
func TestNotifyInternalEvents(t *testing.T) {
	// Every event a WeManageIt Event trigger starts on, other than alerts'
	// and the Flow-only ones (Work's), is in the catalogue; the Flow-only
	// ones never are, so no route can send them to its audiences.
	for _, typ := range flows.FlowOnlyEventTypes {
		if !slices.Contains(flows.EventTypes, typ) {
			t.Errorf("Flow-only event %s is not a WeManageIt Event type", typ)
		}
	}
	for _, typ := range flows.EventTypes {
		inCatalogue := slices.Contains(notify.InternalTypeKeys(), typ)
		switch {
		case slices.Contains(flows.FlowOnlyEventTypes, typ):
			if inCatalogue {
				t.Errorf("Flow-only event %s is a notification event type", typ)
			}
		case !strings.HasPrefix(typ, "alert.") && !inCatalogue:
			t.Errorf("%s is not a notification event type", typ)
		}
	}

	f := newIncidentFixture(t)
	n := f.app.Notifications
	var types []notify.EventType
	f.decode(f.call(f.admin, "GET", "/api/notify/event-types", nil, 200), &types)
	core := map[string]notify.EventType{}
	for _, et := range types {
		core[et.Key] = et
		if strings.HasPrefix(et.Key, "work.") {
			t.Errorf("routes are offered the Work event %s", et.Key)
		}
	}
	if et := core["backup.failed"]; et.Origin != "core" || et.Label != "Backup Failed" || et.DefaultSeverity != "critical" || !et.Confirmed {
		t.Fatalf("backup.failed %+v", et)
	}

	type row struct{ typ, severity, action, title, dedup, link string }
	since := func(after int64) []row {
		t.Helper()
		rows, err := n.DB.Query(f.ctx, `SELECT type,severity,action,title,dedup_key,link FROM notify_events WHERE source_id=$1 AND id>$2 AND type NOT LIKE 'job.%' ORDER BY id`, notify.InternalSource, after)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.typ, &r.severity, &r.action, &r.title, &r.dedup, &r.link); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	last := func() int64 {
		var id int64
		_ = n.DB.QueryRow(f.ctx, `SELECT COALESCE(max(id),0) FROM notify_events`).Scan(&id)
		return id
	}

	// Backup runs open a story that a success resolves; updates are one-off.
	mark := last()
	n.BackupEnded(f.ctx, "p-1", "Nightly", "web-1", "r-1", "failed", "repository unreachable")
	n.BackupEnded(f.ctx, "p-1", "Nightly", "web-1", "r-2", "succeeded", "")
	n.UpdateFound(f.ctx, "e-1", "web-1", "nginx:1.27", "sha256:abc", []string{"proxy"})
	n.FlowEvent(f.ctx, "incident.triggered", map[string]any{"id": "i-1", "number": 7, "title": "Disk full", "severity": 2, "url": "https://core.example/#incident/7"})
	n.FlowEvent(f.ctx, "incident.resolved", map[string]any{"id": "i-1", "number": 7, "title": "Disk full"})
	n.FlowEvent(f.ctx, "incident.triggered", map[string]any{"id": "i-2", "number": 8, "title": "Slow page", "severity": 4})
	n.FlowEvent(f.ctx, "alert.opened", map[string]any{"id": 1})
	got := since(mark)
	want := []row{
		{"backup.failed", "critical", "open", "Backup of Nightly failed", "backup/p-1", ""},
		{"backup.succeeded", "info", "resolve", "Backup of Nightly succeeded", "backup/p-1", ""},
		{"update.available", "info", "event", "A newer nginx:1.27 is available", "", ""},
		{"incident.triggered", "critical", "open", "Incident Triggered: #7 Disk full", "incident/i-1", "https://core.example/#incident/7"},
		{"incident.resolved", "info", "resolve", "Incident Resolved: #7 Disk full", "incident/i-1", ""},
		{"incident.triggered", "info", "open", "Incident Triggered: #8 Slow page", "incident/i-2", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("events %+v", got)
	}
	for i := range want {
		g := got[i]
		if g.typ != want[i].typ || g.severity != want[i].severity || g.action != want[i].action || g.title != want[i].title || g.dedup != want[i].dedup {
			t.Errorf("event %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if !strings.HasSuffix(got[0].link, "/#Backups") || !strings.HasSuffix(got[2].link, "/#Image%20updates") {
		t.Errorf("links %q %q", got[0].link, got[2].link)
	}

	// A Flow with a Notification Event trigger, and one without.
	saveFlow := func(name, trigger string) string {
		t.Helper()
		var out struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": map[string]any{
			"nodes": []any{
				map[string]any{"id": "on", "name": "On", "type": trigger, "position": []float64{0, 0}, "parameters": map[string]any{}},
				map[string]any{"id": "noop", "name": "Pass", "type": "core.noop", "position": []float64{200, 0}, "parameters": map[string]any{}},
			},
			"edges": []any{map[string]any{"id": "e1", "source": "on", "sourceHandle": "", "target": "noop"}}}}, 200), &out)
		return out.ID
	}
	ticket := saveFlow("Open Ticket", "trigger.notify")
	manual := saveFlow("Manual Only", "trigger.manual")
	var rt notify.Route
	f.decode(f.call(f.admin, "POST", "/api/notify/routes", map[string]any{"name": "Failed Executions", "match": map[string]any{"types": []string{"job.failed"}},
		"steps": []map[string]any{{"kind": "run_flow", "flowId": ticket}, {"kind": "run_flow", "flowId": manual}}}, 201), &rt)
	f.call(f.admin, "POST", "/api/notify/routes", map[string]any{"name": "Bad", "steps": []map[string]any{{"kind": "run_flow", "flowId": "nope"}}}, 400)

	trace := func(typ string) []notify.TraceEntry {
		t.Helper()
		var id int64
		if err := n.DB.QueryRow(f.ctx, `SELECT id FROM notify_events WHERE type=$1 ORDER BY id DESC LIMIT 1`, typ).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for range 50 {
			if err := n.Work(f.ctx); err != nil {
				t.Fatal(err)
			}
			var d notify.EventDetail
			f.decode(f.call(f.admin, "GET", "/api/notify/events/"+strconv.FormatInt(id, 10), nil, 200), &d)
			for _, r := range d.Runs {
				if r.RouteID == rt.ID && r.State == "done" {
					return r.Trace
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("no run of %s", typ)
		return nil
	}
	n.JobEnded(f.ctx, "00000000-0000-4000-8000-000000000001", "compose.deploy", "failed", "compose:tcp://x:web", "Deploy web")
	tr := trace("job.failed")
	if len(tr) < 3 || tr[1].Decision != "ran-flow" || !strings.Contains(tr[1].Detail, "Started Open Ticket (execution ") ||
		tr[2].Decision != "failed" || !strings.Contains(tr[2].Detail, "no enabled Notification Event trigger") {
		t.Fatalf("trace %+v", tr)
	}
	job := strings.TrimSuffix(strings.TrimPrefix(tr[1].Detail, "Started Open Ticket (execution "), ")")
	var label string
	if err := n.DB.QueryRow(f.ctx, `SELECT label FROM jobs WHERE id::text=$1`, job).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if label != "Flow: Open Ticket (job.failed)" {
		t.Errorf("label %q", label)
	}

	// A Flow run's own execution ending does not start Flows.
	n.JobEnded(f.ctx, "00000000-0000-4000-8000-000000000002", "flow.run", "failed", "flow:x", "Flow: Open Ticket")
	if tr := trace("job.failed"); tr[1].Decision != "skipped" || !strings.Contains(tr[1].Detail, "Events a Flow's run raised") {
		t.Fatalf("flow's own %+v", tr)
	}
}
