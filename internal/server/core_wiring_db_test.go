package server

import (
	"strings"
	"testing"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/incidents"
)

// TestCoreWiringIncidents covers what the combined branch connects: an
// Observe alert rule's alert is accepted by alerts.Raise and matched by an
// incident rule's labelMatchers on its label.<name> details, and an
// acknowledgement in the service that raised an alert (a plugin's
// ctx.alerts.acknowledge, through Host.Acknowledge) acknowledges the
// incident.
func TestCoreWiringIncidents(t *testing.T) {
	f := newIncidentFixture(t)
	f.call(f.admin, "POST", "/api/incident-rules", map[string]any{"name": "API alerts", "enabled": true, "source": "alert", "action": "incident", "severity": 2,
		"conditions": map[string]any{"types": []string{alerts.ObservabilityRule}, "labelMatchers": []map[string]string{{"label": "job", "op": "=", "value": "api"}}}}, 201)
	raise := func(key, job string) {
		t.Helper()
		if err := f.app.Alerts.Raise(f.ctx, alerts.Event{Key: key, Type: alerts.ObservabilityRule, Level: "critical", EnvironmentID: f.env, Title: "HighLoad on " + job,
			Details: map[string]string{"label.job": job, "label.alertname": "HighLoad", "rule_uid": "r1"}}); err != nil {
			t.Fatal(err)
		}
	}
	raise("obs:api", "api")
	raise("obs:web", "web")
	f.process()
	list := f.incidents(f.admin, "")
	if len(list) != 1 || !strings.Contains(list[0].Title, "api") || list[0].State != "triggered" {
		t.Fatalf("incidents %+v", list)
	}
	inc := list[0]

	// Taking an acknowledgement back before any is only noted.
	if err := f.app.Incidents.AcknowledgeAlert(f.ctx, "obs:api", "Grafana:bob", "", false); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Incidents.AcknowledgeAlert(f.ctx, "obs:web", "Grafana:bob", "", true); err != nil {
		t.Fatal(err) // no incident: nothing to do
	}
	if i := f.incidents(f.admin, ""); i[0].State != "triggered" {
		t.Fatalf("unacknowledged changed the state: %+v", i[0])
	}
	if err := f.app.Incidents.AcknowledgeAlert(f.ctx, "obs:api", "Grafana:bob", "Looking at it", true); err != nil {
		t.Fatal(err)
	}
	if i := f.incidents(f.admin, ""); i[0].State != "acknowledged" {
		t.Fatalf("not acknowledged: %+v", i[0])
	}
	var tl incidents.TimelinePage
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+inc.ID+"/timeline", nil, 200), &tl)
	var state, note bool
	for _, e := range tl.Items {
		if e.Event == nil || e.Event.ActorName != "Grafana:bob" || e.Event.ActorKind != "integration" {
			continue
		}
		state = state || (e.Event.Kind == "state" && e.Event.Body == "Looking at it")
		note = note || e.Event.Kind == "note"
	}
	if !state || !note {
		t.Fatalf("timeline %+v", tl.Items)
	}
}
