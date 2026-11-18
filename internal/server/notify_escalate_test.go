package server

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/notify"
)

// TestNotifyEscalate covers the Escalate step with Incidents: a route opens
// an incident with a policy, a second event joins it, acknowledging it lets
// the waiting run go on, and resolving the events resolves it
// (docs/NOTIFICATIONS.md#escalate).
func TestNotifyEscalate(t *testing.T) {
	f := newIncidentFixture(t)
	work := func() {
		t.Helper()
		if err := f.app.Notifications.Work(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	var p incidents.Policy
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Platform On Call", "fallback": "admins",
		"steps": []map[string]any{{"delayMinutes": 5, "targets": []map[string]string{{"kind": "user", "id": f.ids["inc-operator"]}}}}}, 201), &p)

	var src notify.SourceSecret
	f.decode(f.call(f.admin, "POST", "/api/notify/sources", map[string]any{"name": "Panel", "verification": map[string]any{"method": "token"},
		"mapping": map[string]any{"type": "panel.{{.body.kind}}", "title": "{{.body.title}}", "severity": "{{.body.level}}", "dedupKey": "{{.body.key}}",
			"resolveWhen": `{{eq (.body.state | default "") "ok"}}`}}, 201), &src)
	var rt notify.Route
	f.decode(f.call(f.admin, "POST", "/api/notify/routes", map[string]any{"name": "Game Servers Down", "match": map[string]any{"types": []string{"panel.server.*"}},
		"steps": []map[string]any{{"kind": "escalate", "policyId": p.ID, "groupBy": "{{.source.name}}", "resolveWithEvent": true, "waitForAck": true},
			{"kind": "filter", "expression": "true"}}}, 201), &rt)

	send := func(body string) int64 {
		t.Helper()
		var res notify.HookResult
		f.decode(f.hook("/hooks/notify/panel", body, src.Secret), &res)
		if res.Status != "accepted" {
			t.Fatalf("hook %+v", res)
		}
		return res.EventID
	}
	read := func(id int64) notify.EventDetail {
		t.Helper()
		var d notify.EventDetail
		f.decode(f.call(f.admin, "GET", "/api/notify/events/"+strconv.FormatInt(id, 10), nil, 200), &d)
		return d
	}
	// event waits for the leader's own worker, which may hold the run, to
	// finish what is due.
	event := func(id int64) notify.EventDetail {
		t.Helper()
		for range 50 {
			work()
			d := read(id)
			if len(d.Runs) > 0 && len(d.Runs[0].Trace) > 1 && (d.Runs[0].State != "waiting" || d.Runs[0].Trace[len(d.Runs[0].Trace)-1].Decision == "waiting-ack") {
				return d
			}
			time.Sleep(100 * time.Millisecond)
		}
		return read(id)
	}

	first := send(`{"kind":"server.offline","title":"mc-survival-02","level":"warning","key":"mc-survival-02"}`)
	work()
	run := event(first).Runs[0]
	if run.IncidentID == "" || run.State != "waiting" || !strings.Contains(run.Trace[1].Detail, "Opened incident #") || !strings.Contains(run.Trace[1].Detail, "(SEV3) with Platform On Call") {
		t.Fatalf("escalated %+v", run.Trace)
	}
	var inc incidents.Incident
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+run.IncidentID, nil, 200), &inc)
	if inc.Severity != 3 || inc.EscalationPolicyID != p.ID || inc.Notify == nil || inc.Notify.Route != "Game Servers Down" || len(inc.Notify.Events) != 1 || inc.Title != "mc-survival-02" {
		t.Fatalf("incident %+v / %+v", inc, inc.Notify)
	}

	// Another server on the same panel joins the incident.
	second := send(`{"kind":"server.offline","title":"mc-creative-01","level":"warning","key":"mc-creative-01"}`)
	work()
	if r := event(second).Runs[0]; r.IncidentID != run.IncidentID || !strings.HasPrefix(r.Trace[1].Detail, "Joined incident #") {
		t.Fatalf("joined %+v", r.Trace)
	}

	// Acknowledging the incident acknowledges the runs.
	f.call(f.operator, "POST", "/api/incidents/"+run.IncidentID+"/acknowledge", map[string]any{}, 200)
	work()
	run = event(first).Runs[0]
	if run.State != "done" || run.AcknowledgedBy != "inc-operator" || run.AcknowledgedAt == nil {
		t.Fatalf("acknowledged %+v", run)
	}

	// The incident resolves once both servers are back.
	send(`{"kind":"server.offline","title":"mc-survival-02","level":"warning","key":"mc-survival-02","state":"ok"}`)
	work()
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+run.IncidentID, nil, 200), &inc)
	if inc.State == "resolved" {
		t.Fatal("resolved with one event still open")
	}
	send(`{"kind":"server.offline","title":"mc-creative-01","level":"warning","key":"mc-creative-01","state":"ok"}`)
	for range 50 {
		work()
		if f.decode(f.call(f.admin, "GET", "/api/incidents/"+run.IncidentID, nil, 200), &inc); inc.State == "resolved" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if inc.State != "resolved" || len(inc.Notify.Events) != 2 || inc.Notify.Events[0].ResolvedAt == nil {
		t.Fatalf("resolved %s %+v", inc.State, inc.Notify)
	}
}

// hook posts a payload to a token-verified Notifications source.
func (f *incidentFixture) hook(path, body, token string) []byte {
	f.t.Helper()
	req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Webhook-Token", token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return b
}
