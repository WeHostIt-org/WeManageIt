package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform"
)

// TestIncidentSourcesAndResponders covers phases D–G: inbound
// integrations (Alertmanager and Events v2), reviews and action items,
// reports, runbook validation, API key scopes, proposals that run as
// their approver, and the responder context.
func TestIncidentSourcesAndResponders(t *testing.T) {
	f := newIncidentFixture(t)
	send := func(path, token string, body any) (int, []byte) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Token "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}

	// Inbound: Alertmanager firing then resolved.
	f.call(f.operator, "POST", "/api/incident-integrations", map[string]any{"name": "am", "format": "alertmanager"}, 403)
	var am incidents.IntegrationCreated
	f.decode(f.call(f.admin, "POST", "/api/incident-integrations", map[string]any{"name": "Prometheus", "format": "alertmanager", "defaultSeverity": 3}, 201), &am)
	if am.Token == "" || am.TokenHint != am.Token[len(am.Token)-4:] {
		t.Fatalf("integration %+v", am)
	}
	var listed []incidents.Integration
	f.decode(f.call(f.admin, "GET", "/api/incident-integrations", nil, 200), &listed)
	if raw, _ := json.Marshal(listed); strings.Contains(string(raw), am.Token) {
		t.Fatal("token listed")
	}
	hook := "/hooks/incidents/events/" + am.ID
	firing := map[string]any{"status": "firing", "alerts": []map[string]any{{"status": "firing", "fingerprint": "abc123",
		"labels": map[string]string{"alertname": "HighLatency", "severity": "critical", "team": "shop"}, "annotations": map[string]string{"summary": "Checkout p99 above 2 s"}}}}
	if code, _ := send(hook, "wrong", firing); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	if code, body := send(hook, am.Token, firing); code != 202 {
		t.Fatalf("firing: %d %s", code, body)
	}
	f.process()
	list := f.incidents(f.admin, "")
	if len(list) != 1 || list[0].Source != "event" || list[0].Severity != 2 || list[0].Title != "Checkout p99 above 2 s" {
		t.Fatalf("event incident %+v", list)
	}
	event := list[0]
	firing["alerts"].([]map[string]any)[0]["status"] = "resolved"
	if code, body := send(hook, am.Token, firing); code != 202 {
		t.Fatalf("resolved: %d %s", code, body)
	}
	f.process()
	var closed incidents.Incident
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+event.ID, nil, 200), &closed)
	if closed.State != "resolved" || closed.ResolveReason != "event" {
		t.Fatalf("event resolve %+v", closed)
	}
	// Events v2: trigger, then acknowledge by dedup key.
	var v2 incidents.IntegrationCreated
	f.decode(f.call(f.admin, "POST", "/api/incident-integrations", map[string]any{"name": "CI", "format": "events_v2"}, 201), &v2)
	if code, _ := send("/hooks/incidents/events/"+v2.ID, v2.Token, map[string]any{"event_action": "trigger", "payload": map[string]any{"severity": "warning"}}); code != 400 {
		t.Fatalf("trigger without summary: %d", code)
	}
	send("/hooks/incidents/events/"+v2.ID, v2.Token, map[string]any{"event_action": "trigger", "dedup_key": "deploy-42", "payload": map[string]any{"summary": "Deploy 42 failed", "severity": "error", "source": "gitlab"}})
	f.process()
	send("/hooks/incidents/events/"+v2.ID, v2.Token, map[string]any{"event_action": "acknowledge", "dedup_key": "deploy-42"})
	f.process()
	var deploy incidents.Incident
	for _, i := range f.incidents(f.admin, "") {
		if i.Title == "Deploy 42 failed" {
			deploy = i
		}
	}
	if deploy.State != "acknowledged" || deploy.Severity != 3 {
		t.Fatalf("events v2 %+v", deploy)
	}

	// Reviews open for SEV1–2 incidents when they resolve.
	var review incidents.Review
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+event.ID+"/review", nil, 200), &review)
	if review.State != "draft" || review.DueAt == nil {
		t.Fatalf("review %+v", review)
	}
	f.call(f.viewer, "PUT", "/api/incidents/"+event.ID+"/review", review, 403)
	review.Sections = map[string]string{"summary": "Latency from a slow query", "rootCause": "Missing index"}
	f.decode(f.call(f.operator, "PUT", "/api/incidents/"+event.ID+"/review", review, 200), &review)
	f.call(f.operator, "PUT", "/api/incidents/"+event.ID+"/review", map[string]any{"sections": map[string]string{"weather": "x"}, "version": review.Version}, 400)
	f.call(f.admin, "POST", "/api/incidents/"+event.ID+"/review/publish", nil, 200)
	f.call(f.operator, "PUT", "/api/incidents/"+event.ID+"/review", review, 409)
	var item incidents.ActionItem
	f.call(f.operator, "POST", "/api/incidents/"+event.ID+"/action-items", map[string]any{"title": "Add index", "externalUrl": "http://tracker"}, 400)
	f.decode(f.call(f.operator, "POST", "/api/incidents/"+event.ID+"/action-items", map[string]any{"title": "Add index", "ownerId": f.ids["inc-operator"], "dueOn": "2026-12-01", "externalUrl": "https://tracker.example.org/1"}, 201), &item)
	var mine []incidents.ActionItem
	f.decode(f.call(f.operator, "GET", "/api/action-items?owner=me", nil, 200), &mine)
	if len(mine) != 1 || mine[0].Title != "Add index" || mine[0].Number != event.Number {
		t.Fatalf("my items %+v", mine)
	}
	var report incidents.IncidentReport
	f.decode(f.call(f.viewer, "GET", "/api/incidents/reports?groupBy=source", nil, 200), &report)
	if report.Total.Count < 2 || report.Total.MTTR <= 0 || len(report.Groups) == 0 {
		t.Fatalf("report %+v", report)
	}

	// Runbooks are https links or items of this instance.
	asset := platform.ID()
	f.call(f.admin, "PUT", "/api/incident-assets/"+asset+"/runbooks", map[string]any{"runbooks": []map[string]any{{"title": "x", "kind": "url", "url": "javascript:alert(1)"}}}, 400)
	f.call(f.admin, "PUT", "/api/incident-assets/"+asset+"/runbooks", map[string]any{"runbooks": []map[string]any{{"title": "Restart checkout", "kind": "url", "url": "https://wiki.example.org/checkout"}}}, 200)
	f.call(f.viewer, "PUT", "/api/incident-assets/"+asset+"/runbooks", map[string]any{"runbooks": []map[string]any{}}, 403)

	// Scoped API keys: notes yes, resolving and other groups no.
	f.call(f.operator, "POST", "/api/me/api-keys", map[string]any{"name": "bot", "role": "operator", "days": 7, "scopes": []string{"weather:read"}}, 400)
	var key struct{ Key string }
	f.decode(f.call(f.operator, "POST", "/api/me/api-keys", map[string]any{"name": "bot", "role": "operator", "days": 7, "scopes": []string{"incidents:read", "incidents:note", "incidents:propose"}}, 201), &key)
	bearer := func(method, path string, body any) (int, []byte) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-WMI-Request", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	path := "/api/incidents/" + deploy.ID
	if code, body := bearer("GET", path, nil); code != 200 {
		t.Fatalf("scoped read: %d %s", code, body)
	}
	if code, body := bearer("POST", path+"/notes", map[string]string{"body": "Looking at the pipeline"}); code != 201 {
		t.Fatalf("scoped note: %d %s", code, body)
	}
	if code, body := bearer("POST", path+"/resolve", nil); code != 403 || !strings.Contains(string(body), "incidents:resolve") {
		t.Fatalf("scoped resolve: %d %s", code, body)
	}
	if code, _ := bearer("GET", "/api/environments", nil); code != 403 {
		t.Fatalf("other group: %d", code)
	}

	// A proposal: the key's owner cannot approve it; an administrator's
	// approval resolves the incident as the administrator.
	code, body := bearer("POST", path+"/proposals", map[string]any{"kind": "transition", "target": map[string]string{"state": "resolved"}, "rationale": "The rerun passed"})
	if code != 201 {
		t.Fatalf("proposal: %d %s", code, body)
	}
	var p incidents.Proposal
	json.Unmarshal(body, &p)
	f.call(f.operator, "POST", "/api/approvals/"+p.ApprovalID+"/approve", map[string]any{"payload": map[string]any{}}, 403)
	var approved approvals.Approval
	f.decode(f.call(f.admin, "POST", "/api/approvals/"+p.ApprovalID+"/approve", map[string]any{"payload": map[string]any{}}, 200), &approved)
	var after incidents.Incident
	f.decode(f.call(f.admin, "GET", path, nil, 200), &after)
	if after.State != "resolved" || after.ResolvedBy != "inc-admin" {
		t.Fatalf("after proposal %+v", after)
	}
	var props []incidents.Proposal
	f.decode(f.call(f.admin, "GET", path+"/proposals", nil, 200), &props)
	if len(props) != 1 || props[0].State != "done" || props[0].DecidedBy != "inc-admin" {
		t.Fatalf("proposals %+v", props)
	}
	var ctxb incidents.IncidentContext
	f.decode(f.call(f.viewer, "GET", "/api/incidents/"+event.ID+"/context", nil, 200), &ctxb)
	if ctxb.Incident == nil || ctxb.Incident.ID != event.ID {
		t.Fatalf("context %+v", ctxb)
	}
	var scopes []map[string]any
	f.decode(f.call(f.viewer, "GET", "/api/auth/scopes", nil, 200), &scopes)
	if len(scopes) < 10 {
		t.Fatalf("scopes %v", scopes)
	}
}
