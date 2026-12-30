package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform/tenant"
)

// onCall is what a tenant (or the platform) set up to be paged.
type onCall struct {
	user, schedule, override, note, policy, rule, integration, token, provider, incident, item, unavailable, page string
	number, event                                                                                                 int64
}

// member is the ID of a signed-in client's user.
func (f tenancyFixture) member(c *http.Client) string {
	f.t.Helper()
	var me struct{ ID string }
	f.decode(f.expect(c, "GET", "/api/me", nil, nil, 200, ""), &me)
	return me.ID
}

// toHook posts to a public address.
func (f tenancyFixture) toHook(path string, body any, header map[string]string) (int, string) {
	f.t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+path, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

// setUpOnCall makes one of everything, with words in it. The names are the
// same everywhere: each is free in every tenant.
func (f tenancyFixture) setUpOnCall(c *http.Client, words string, more ...string) (o onCall) {
	t := f.t
	t.Helper()
	made := func(path string, body any) string {
		t.Helper()
		var out struct{ ID string }
		f.decode(f.expect(c, "POST", path, body, nil, 201, ""), &out)
		return out.ID
	}
	now := time.Now()
	o.user = f.member(c)
	o.schedule = made("/api/oncall/schedules", map[string]any{"name": "Primary", "description": words, "timezone": "UTC",
		"layers": []map[string]any{{"rotation": "weekly", "handoff": now.Add(-time.Hour), "participants": append([]string{o.user}, more...)}}})
	o.override = made("/api/oncall/schedules/"+o.schedule+"/overrides", map[string]any{"userId": o.user, "starts": now.Add(50 * time.Hour), "ends": now.Add(51 * time.Hour), "reason": words})
	o.note = made("/api/oncall/schedules/"+o.schedule+"/notes", map[string]any{"body": words})
	o.policy = made("/api/escalation-policies", map[string]any{"name": "Everyone", "description": words, "fallback": "admins",
		"steps": []map[string]any{{"delayMinutes": 5, "targets": []map[string]string{{"kind": "schedule", "id": o.schedule}}}}})
	o.rule = made("/api/incident-rules", map[string]any{"name": "Database", "enabled": true, "source": "event", "conditions": map[string]any{}, "action": "incident", "severity": 1,
		"escalationPolicyId": o.policy, "title": "{{.Title}} " + words, "autoResolve": true, "stop": true})
	var in struct{ ID, Token string }
	f.decode(f.expect(c, "POST", "/api/incident-integrations", map[string]any{"name": "Monitoring", "format": "generic", "defaultSeverity": 2}, nil, 201, ""), &in)
	o.integration, o.token = in.ID, in.Token
	o.provider = made("/api/incident-providers", map[string]any{"name": words, "scope": "instance", "channel": "email", "kind": "email",
		"destination": map[string]any{"host": "1.1.1.1", "port": 587, "security": "starttls", "username": "u", "password": words, "from": "pages@example.org"}})
	var i incidents.Incident
	f.decode(f.expect(c, "POST", "/api/incidents", map[string]any{"title": words, "summary": words, "severity": 3}, nil, 201, ""), &i)
	o.incident, o.number = i.ID, i.Number
	f.expect(c, "POST", "/api/incidents/"+i.ID+"/notes", map[string]any{"body": words}, nil, 201, "")
	o.item = made("/api/incidents/"+i.ID+"/action-items", map[string]any{"title": words})
	o.unavailable = made("/api/me/oncall/unavailable", map[string]any{"starts": now.Add(200 * time.Hour), "ends": now.Add(201 * time.Hour), "reason": words})
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id FROM incident_events WHERE incident_id::text=$1 AND body=$2`, i.ID, words).Scan(&o.event); err != nil {
		t.Fatal(err)
	}
	return o
}

// tenantOnCall tries every open route of Incidents and on-call as alpha's
// people on what bravo and the platform set up, and the platform's
// administrator on alpha's.
func (f tenancyFixture) tenantOnCall(cover func(...string), clean func(string, string, []byte), ann, otto, vera, ben *http.Client) {
	t := f.t
	verasID := f.member(vera)
	bravo, platform, alpha := f.setUpOnCall(ben, "bravo-secret"), f.setUpOnCall(f.admin, "platform-secret"), f.setUpOnCall(ann, "alpha", verasID)
	cover("GET /api/incidents", "POST /api/incidents", "GET /api/incidents/reports", "GET /api/incidents/settings", "PUT /api/incidents/settings", "GET /api/action-items",
		"GET /api/incident-rules", "POST /api/incident-rules", "POST /api/incident-rules/reorder", "POST /api/incident-rules/test", "GET /api/incident-integrations", "POST /api/incident-integrations",
		"GET /api/incident-providers", "GET /api/incident-providers/kinds", "POST /api/incident-providers", "GET /api/oncall/schedules", "POST /api/oncall/schedules", "GET /api/oncall/now", "POST /api/oncall/page",
		"GET /api/me/oncall", "GET /api/me/oncall/unavailable", "POST /api/me/oncall/unavailable", "GET /api/me/oncall/swaps", "GET /api/escalation-policies", "POST /api/escalation-policies",
		"GET /api/me/contact-methods", "POST /api/me/contact-methods", "GET /api/me/notification-rules", "PUT /api/me/notification-rules")
	everyone := []string{"/api/incidents?state=all", "/api/incidents?state=all&q=secret", "/api/incidents?state=all&mine=true", "/api/incidents/reports?groupBy=source", "/api/action-items?state=all",
		"/api/oncall/schedules", "/api/escalation-policies", "/api/me/oncall", "/api/me/oncall/unavailable", "/api/me/oncall/swaps", "/api/me/contact-methods", "/api/me/notification-rules"}
	managers := []string{"/api/incidents/settings", "/api/incident-rules", "/api/incident-integrations", "/api/incident-providers", "/api/incident-providers/kinds"}
	for _, p := range append(managers, everyone...) {
		clean("alpha", "GET "+p, f.expect(ann, "GET", p, nil, nil, 200, ""))
	}
	for _, c := range []*http.Client{otto, vera} {
		for _, p := range everyone {
			clean("alpha", "GET "+p, f.expect(c, "GET", p, nil, nil, 200, ""))
		}
		for _, p := range managers {
			f.expect(c, "GET", p, nil, nil, 403, "")
		}
	}
	for _, p := range append(managers[1:], everyone...) {
		if body := string(f.expect(f.admin, "GET", p, nil, nil, 200, "")); strings.Contains(body, "bravo-secret") || strings.Contains(body, `"alpha"`) {
			t.Errorf("the platform's %s: %s", p, body)
		}
	}

	// Every address with somebody else's ID in it.
	type try struct {
		pattern string
		body    any
	}
	later := func(h int) time.Time { return time.Now().Add(time.Duration(h) * time.Hour) }
	tries := func(o onCall) []try {
		layers := []map[string]any{{"rotation": "weekly", "handoff": time.Now(), "participants": []string{alpha.user}}}
		steps := []map[string]any{{"delayMinutes": 5, "targets": []map[string]string{{"kind": "user", "id": alpha.user}}}}
		return []try{
			{"GET /api/incidents/{incident}", nil}, {"PATCH /api/incidents/{incident}", map[string]any{"title": "Taken", "version": 1}},
			{"POST /api/incidents/{incident}/acknowledge", map[string]any{}}, {"POST /api/incidents/{incident}/investigate", map[string]any{}}, {"POST /api/incidents/{incident}/mitigate", map[string]any{}},
			{"POST /api/incidents/{incident}/resolve", map[string]any{}}, {"POST /api/incidents/{incident}/reopen", map[string]any{}},
			{"POST /api/incidents/{incident}/responders", map[string]any{"userId": alpha.user, "role": "responder"}}, {"DELETE /api/incidents/{incident}/responders/{user}", nil},
			{"POST /api/incidents/{incident}/notes", map[string]any{"body": "x"}}, {"PATCH /api/incidents/{incident}/notes/{event}", map[string]any{"body": "x"}},
			{"DELETE /api/incidents/{incident}/notes/{event}", nil}, {"POST /api/incidents/{incident}/events/{event}/pin", map[string]any{"pinned": true}},
			{"GET /api/incidents/{incident}/timeline", nil}, {"POST /api/incidents/{incident}/merge", map[string]any{"into": alpha.incident}}, {"GET /api/incidents/{incident}/pages", nil},
			{"GET /api/incidents/{incident}/review", nil}, {"PUT /api/incidents/{incident}/review", map[string]any{"sections": map[string]string{}}},
			{"POST /api/incidents/{incident}/review/publish", map[string]any{}}, {"POST /api/incidents/{incident}/review/reopen", map[string]any{}},
			{"GET /api/incidents/{incident}/action-items", nil}, {"POST /api/incidents/{incident}/action-items", map[string]any{"title": "x"}},
			{"PATCH /api/incidents/{incident}/action-items/{item}", map[string]any{"title": "x"}}, {"DELETE /api/incidents/{incident}/action-items/{item}", nil},
			{"PUT /api/incident-rules/{rule}", map[string]any{"name": "Taken", "source": "event", "conditions": map[string]any{}, "action": "incident", "severity": 1, "version": 1}}, {"DELETE /api/incident-rules/{rule}", nil},
			{"DELETE /api/incident-integrations/{integration}", nil}, {"POST /api/incident-integrations/{integration}/token", nil},
			{"PUT /api/incident-providers/{provider}", map[string]any{"name": "Taken", "version": 1}}, {"DELETE /api/incident-providers/{provider}", nil}, {"POST /api/incident-providers/{provider}/test", map[string]any{"to": "a@example.org"}},
			{"GET /api/oncall/schedules/{schedule}", nil}, {"PUT /api/oncall/schedules/{schedule}", map[string]any{"name": "Taken", "timezone": "UTC", "version": 1, "layers": layers}}, {"DELETE /api/oncall/schedules/{schedule}", nil},
			{"GET /api/oncall/schedules/{schedule}/shifts", nil}, {"GET /api/oncall/schedules/{schedule}/overrides", nil},
			{"POST /api/oncall/schedules/{schedule}/overrides", map[string]any{"userId": alpha.user, "starts": later(1), "ends": later(2)}}, {"DELETE /api/oncall/schedules/{schedule}/overrides/{override}", nil},
			{"POST /api/oncall/schedules/{schedule}/ics", map[string]any{}}, {"DELETE /api/oncall/schedules/{schedule}/ics", nil},
			{"GET /api/oncall/schedules/{schedule}/notes", nil}, {"POST /api/oncall/schedules/{schedule}/notes", map[string]any{"body": "x"}}, {"DELETE /api/oncall/schedules/{schedule}/notes/{note}", nil},
			{"POST /api/oncall/schedules/{schedule}/swaps", map[string]any{"toUserId": alpha.user, "starts": later(1), "ends": later(2)}},
			{"DELETE /api/me/oncall/unavailable/{unavailable}", nil},
			{"GET /api/escalation-policies/{policy}", nil}, {"PUT /api/escalation-policies/{policy}", map[string]any{"name": "Taken", "fallback": "admins", "steps": steps, "version": 1}},
			{"DELETE /api/escalation-policies/{policy}", nil}, {"POST /api/escalation-policies/{policy}/test", map[string]any{"step": 1}},
		}
	}
	// The names in the patterns above, as the routes have them.
	names := strings.NewReplacer("{incident}", "{id}", "{rule}", "{id}", "{integration}", "{id}", "{provider}", "{id}", "{schedule}", "{id}", "{policy}", "{id}", "{unavailable}", "{id}")
	foreign := func(c *http.Client, who string, o onCall) {
		t.Helper()
		at := strings.NewReplacer("{incident}", o.incident, "{rule}", o.rule, "{integration}", o.integration, "{provider}", o.provider, "{schedule}", o.schedule, "{policy}", o.policy, "{unavailable}", o.unavailable,
			"{user}", o.user, "{event}", itoa(int(o.event)), "{item}", o.item, "{override}", o.override, "{note}", o.note)
		for _, q := range tries(o) {
			if who == "alpha" {
				cover(names.Replace(q.pattern))
			}
			method, path, _ := strings.Cut(q.pattern, " ")
			body := f.expect(c, method, at.Replace(path), q.body, nil, 404, "")
			if who == "alpha" {
				clean("alpha", q.pattern, body)
			}
		}
	}
	foreign(ann, "alpha", bravo)
	foreign(ann, "alpha", platform)
	foreign(f.admin, "platform", alpha)
	for _, n := range []int64{bravo.number, platform.number} {
		clean("alpha", "GET /api/incidents/INC", f.expect(ann, "GET", fmt.Sprintf("/api/incidents/%d", n), nil, nil, 404, "Incident not found"))
	}
	cover("PUT /api/incident-integrations/{id}", "POST /api/incident-pages/{id}/retry", "POST /api/oncall/swaps/{id}/{answer}",
		"PUT /api/me/contact-methods/{id}", "DELETE /api/me/contact-methods/{id}", "POST /api/me/contact-methods/{id}/verify", "POST /api/me/contact-methods/{id}/test")
	f.expect(ann, "PUT", "/api/incident-integrations/"+bravo.integration, map[string]any{"name": "Taken", "format": "generic", "version": 1}, nil, 409, "")
	f.expect(ann, "POST", "/api/incidents/"+alpha.incident+"/merge", map[string]any{"into": bravo.incident}, nil, 404, "The incident to merge into was not found")

	// Names from outside are unknown wherever one is asked for: another
	// tenant's policy and schedule, and people who are not members.
	f.expect(ann, "POST", "/api/incidents", map[string]any{"title": "x", "severity": 3, "escalationPolicyId": bravo.policy}, nil, 400, "Unknown escalation policy")
	f.expect(ann, "PATCH", "/api/incidents/"+alpha.incident, map[string]any{"escalationPolicyId": platform.policy, "version": 1}, nil, 400, "Unknown escalation policy")
	f.expect(ann, "POST", "/api/incident-integrations", map[string]any{"name": "x", "format": "generic", "escalationPolicyId": bravo.policy}, nil, 400, "Unknown escalation policy")
	f.expect(ann, "POST", "/api/incidents/"+alpha.incident+"/responders", map[string]any{"userId": bravo.user, "role": "responder"}, nil, 422, "No active person with that ID")
	f.expect(ann, "POST", "/api/incidents/"+alpha.incident+"/action-items", map[string]any{"title": "x", "ownerId": bravo.user}, nil, 400, "Unknown owner")
	f.expect(ann, "PUT", "/api/incidents/"+alpha.incident+"/review", map[string]any{"sections": map[string]string{}, "ownerId": platform.user}, nil, 400, "Unknown owner")
	for _, q := range []string{"schedule=" + bravo.schedule, "policy=" + platform.policy} {
		clean("alpha", "GET /api/oncall/now", f.expect(ann, "GET", "/api/oncall/now?"+q, nil, nil, 404, ""))
	}
	for _, target := range []map[string]string{{"kind": "user", "id": bravo.user}, {"kind": "schedule", "id": bravo.schedule}, {"kind": "group", "id": bravo.policy}, {"kind": "managers", "id": bravo.policy}} {
		f.expect(ann, "POST", "/api/escalation-policies", map[string]any{"name": "Outside", "fallback": "admins", "steps": []map[string]any{{"delayMinutes": 5, "targets": []map[string]string{target}}}}, nil, 400, "")
	}
	f.expect(ann, "POST", "/api/oncall/schedules", map[string]any{"name": "Outside", "timezone": "UTC",
		"layers": []map[string]any{{"rotation": "weekly", "handoff": time.Now(), "participants": []string{bravo.user}}}}, nil, 400, "")
	f.expect(ann, "POST", "/api/oncall/page", map[string]any{"title": "x", "severity": 2, "userId": bravo.user}, nil, 422, "")
	f.expect(ann, "POST", "/api/oncall/page", map[string]any{"title": "x", "severity": 2, "scheduleId": bravo.schedule}, nil, 422, "")

	// Settings are each tenant's own, and Owners and Admins set things up.
	var set incidents.Settings
	f.decode(f.expect(ann, "GET", "/api/incidents/settings", nil, nil, 200, ""), &set)
	set.GroupMinutes = 7
	f.decode(f.expect(ann, "PUT", "/api/incidents/settings", set, nil, 200, ""), &set)
	for _, c := range []*http.Client{ben, f.admin} {
		var other incidents.Settings
		if f.decode(f.expect(c, "GET", "/api/incidents/settings", nil, nil, 200, ""), &other); other.GroupMinutes == 7 {
			t.Error("alpha's incident settings are not alpha's alone")
		}
	}
	set.PrivateHosts = []string{"10.0.0.1"}
	f.expect(ann, "PUT", "/api/incidents/settings", set, nil, 400, "")
	for _, q := range []string{"/api/oncall/schedules", "/api/escalation-policies", "/api/incident-rules", "/api/incident-integrations", "/api/incident-providers"} {
		f.expect(otto, "POST", q, map[string]any{"name": "x"}, nil, 403, "")
	}
	f.expect(vera, "POST", "/api/incidents", map[string]any{"title": "x", "severity": 3}, nil, 403, "")
	f.expect(vera, "POST", "/api/oncall/page", map[string]any{"title": "x"}, nil, 403, "")
	f.expect(vera, "POST", "/api/incidents/"+alpha.incident+"/resolve", map[string]any{}, nil, 403, "")
	f.expect(ann, "POST", "/api/incident-rules", map[string]any{"name": "Alerts", "source": "alert", "conditions": map[string]any{}, "action": "incident", "severity": 1}, nil, 400, "Rules in a tenant are about events from its integrations")
	f.expect(ann, "POST", "/api/incident-providers", map[string]any{"name": "x", "scope": "team", "scopeId": bravo.policy, "channel": "sms", "kind": "twilio"}, nil, 400, "A tenant's paging providers are for the whole tenant: scope is instance")

	// A shift swap stays between members, and only the one asked answers.
	var swap struct{ ID string }
	f.expect(ann, "POST", "/api/oncall/schedules/"+alpha.schedule+"/swaps", map[string]any{"toUserId": bravo.user, "starts": later(3), "ends": later(4)}, nil, 400, "")
	f.decode(f.expect(ann, "POST", "/api/oncall/schedules/"+alpha.schedule+"/swaps", map[string]any{"toUserId": verasID, "starts": later(3), "ends": later(4), "note": "alpha"}, nil, 201, ""), &swap)
	for _, c := range []*http.Client{ben, f.admin, otto} {
		if status, _ := f.do(c, "POST", "/api/oncall/swaps/"+swap.ID+"/accept", nil, nil); status != 404 && status != 403 {
			t.Errorf("a stranger's answer to a swap: %d", status)
		}
	}
	f.expect(vera, "POST", "/api/oncall/swaps/"+swap.ID+"/accept", nil, nil, 200, "")
	var told int
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM user_notifications n JOIN tenants t ON t.id=n.tenant_id AND t.slug='alpha' WHERE n.user_id::text IN ($1,$2) AND n.context='On-Call'`, verasID, alpha.user).Scan(&told); err != nil || told == 0 {
		t.Errorf("a swap told nobody in alpha (%d, %v)", told, err)
	}

	// What a tenant has no use for does not exist there.
	for _, q := range []string{"GET /api/incident-assets/" + bravo.policy, "GET /api/incidents/" + alpha.incident + "/proposals", "GET /api/incidents/" + alpha.incident + "/context", "POST /api/incidents/" + alpha.incident + "/signals"} {
		method, path, _ := strings.Cut(q, " ")
		f.expect(ann, method, path, nil, nil, 404, "")
	}
	// The trail of it all is alpha's.
	var here, away int
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE tenant_id=(SELECT id FROM tenants WHERE slug='alpha')),count(*) FILTER (WHERE tenant_id=1) FROM audit WHERE resource=ANY($1)`,
		[]string{alpha.incident, alpha.schedule, alpha.policy, alpha.rule, alpha.integration, alpha.provider}).Scan(&here, &away); err != nil || here < 6 || away != 0 {
		t.Errorf("the trail has %d entries here and %d on the platform (%v)", here, away, err)
	}
}

// TestTenantOnCall covers Incidents and on-call inside tenants: isolation,
// and a page's whole way from an integration's event to the link that
// acknowledges it, with a slow neighbour.
func TestTenantOnCall(t *testing.T) {
	f, alphaID, bravoID, ann, ben := ownServersFixture(t, "tenantoncall")
	otto, vera := f.join(ann, "operator", "otto"), f.join(ann, "viewer", "vera")
	f.tenantOnCall(func(...string) {}, func(_, what string, body []byte) {
		if strings.Contains(string(body), "-secret") {
			t.Errorf("%s shows %s", what, body)
		}
	}, ann, otto, vera, ben)

	db, m := f.app.Auth.DB, f.app.Incidents
	var mu sync.Mutex
	pages := map[string][]map[string]any{}
	stall := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(stall) }) }
	defer release()
	slow := false
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		_ = json.NewDecoder(r.Body).Decode(&v)
		mu.Lock()
		pages[r.URL.Path] = append(pages[r.URL.Path], v)
		wait := slow && r.URL.Path == "/bravo"
		mu.Unlock()
		if wait {
			select {
			case <-stall:
			case <-r.Context().Done():
			}
		}
	}))
	defer receiver.Close()
	sent := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return len(pages[path])
	}
	contact := func(c *http.Client, name string) string {
		t.Helper()
		hook := map[string]any{"kind": "webhook", "label": name, "fields": map[string]string{"url": receiver.URL + "/" + name}}
		// A tenant reaches nothing on private addresses, whatever it says;
		// the test's receiver is one.
		f.expect(c, "POST", "/api/me/contact-methods", hook, nil, 400, "")
		if _, err := db.Exec(f.ctx, `UPDATE incident_settings SET private_hosts='{127.0.0.1}' WHERE tenant_id=$1`, map[string]int64{"alpha": alphaID, "bravo": bravoID}[name]); err != nil {
			t.Fatal(err)
		}
		var cm incidents.ContactMethod
		f.decode(f.expect(c, "POST", "/api/me/contact-methods", hook, nil, 201, ""), &cm)
		var tested incidents.TestResult
		if f.decode(f.expect(c, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, nil, 200, ""), &tested); !tested.OK {
			t.Fatalf("test page %+v", tested)
		}
		f.expect(c, "PUT", "/api/me/notification-rules", map[string]any{"high": []map[string]any{{"delayMinutes": 0, "contactMethodId": cm.ID}}, "low": []any{}}, nil, 200, "")
		return cm.ID
	}
	// Bravo's settings are a row of their own once it changed them.
	var set incidents.Settings
	f.decode(f.expect(ben, "GET", "/api/incidents/settings", nil, nil, 200, ""), &set)
	f.expect(ben, "PUT", "/api/incidents/settings", set, nil, 200, "")
	annsContact := contact(ann, "alpha")
	contact(ben, "bravo")
	// A contact method is its person's: nobody else in the tenant has it.
	for _, c := range []*http.Client{otto, ben, f.admin} {
		f.expect(c, "POST", "/api/me/contact-methods/"+annsContact+"/test", nil, nil, 404, "Contact method not found")
		f.expect(c, "DELETE", "/api/me/contact-methods/"+annsContact, nil, nil, 404, "Contact method not found")
	}
	if n := sent("/alpha"); n != 1 {
		t.Fatalf("alpha's receiver got %d", n)
	}

	integration := func(c *http.Client, name string) (id, token string) {
		t.Helper()
		var in struct{ ID, Token string }
		f.decode(f.expect(c, "POST", "/api/incident-integrations", map[string]any{"name": name, "format": "generic", "defaultSeverity": 2}, nil, 201, ""), &in)
		return in.ID, in.Token
	}
	alphaHook, alphaToken := integration(ann, "Shop")
	bravoHook, bravoToken := integration(ben, "Shop")
	event := func(id, token, action, title string, status int) string {
		t.Helper()
		got, body := f.toHook("/hooks/incidents/events/"+id, map[string]any{"action": action, "dedupKey": "db", "title": title, "severity": "critical"}, map[string]string{"Authorization": "Token " + token})
		if got != status {
			t.Fatalf("an event to %s: %d %s", id, got, body)
		}
		return body
	}
	event(alphaHook, bravoToken, "trigger", "x", 401)

	// The loop of a running Core: the platform's work, tenants' beside it.
	loop, stop := context.WithCancel(f.ctx)
	defer stop()
	stopped := make(chan struct{})
	go func() { defer close(stopped); m.Run(loop) }()

	// Bravo's receiver never answers. Alpha is paged all the same.
	mu.Lock()
	slow = true
	mu.Unlock()
	event(bravoHook, bravoToken, "trigger", "bravo-secret database", 202)
	until(t, "bravo's page is being sent", func() bool { return sent("/bravo") >= 2 })
	event(alphaHook, alphaToken, "trigger", "Database down", 202)
	until(t, "alpha is paged while bravo's receiver hangs", func() bool { return sent("/alpha") >= 2 })
	release()

	open := func(c *http.Client) (out []incidents.Incident) {
		t.Helper()
		var list struct{ Items []incidents.Incident }
		f.decode(f.expect(c, "GET", "/api/incidents?state=open&q=database", nil, nil, 200, ""), &list)
		return list.Items
	}
	mine, theirs := open(ann), open(ben)
	if len(mine) != 1 || len(theirs) != 1 || !strings.HasPrefix(mine[0].Title, "Database down") || mine[0].Severity != 1 {
		t.Fatalf("incidents %+v and %+v", mine, theirs)
	}
	if list := open(f.admin); len(list) != 0 {
		t.Fatalf("the platform shows %+v", list)
	}
	mu.Lock()
	raw, _ := json.Marshal(pages["/alpha"])
	last := pages["/alpha"][len(pages["/alpha"])-1]
	mu.Unlock()
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("alpha's pages show %s", raw)
	}
	ack := ""
	links, _ := last["links"].([]any)
	for _, l := range links {
		if x, _ := l.(map[string]any); x["kind"] == "acknowledge" {
			ack, _ = x["url"].(string)
		}
	}
	if ack == "" {
		t.Fatalf("no acknowledge link in %v", last)
	}
	var delivered []incidents.PageDelivery
	f.decode(f.expect(ann, "GET", "/api/incidents/"+mine[0].ID+"/pages", nil, nil, 200, ""), &delivered)
	if len(delivered) != 1 || delivered[0].Username != "ann" {
		t.Fatalf("pages %+v", delivered)
	}
	f.expect(ben, "POST", fmt.Sprintf("/api/incident-pages/%d/retry", delivered[0].ID), nil, nil, 404, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/incident-pages/%d/retry", delivered[0].ID), nil, nil, 404, "")

	// Nobody answers, and the policy has no further step: alpha's Owners and
	// Admins hear it, and no alert opens on the platform.
	stop()
	<-stopped
	until(t, "tenants' work ends", func() bool { return m.Idle() })
	now := time.Now
	m.Now = func() time.Time { return now().Add(3 * time.Hour) }
	m.TenantPass(f.ctx, tenant.ID(alphaID), true)
	m.Now = nil
	var told, alerts int
	if err := db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM user_notifications WHERE tenant_id=$1 AND severity='critical' AND link=$2),(SELECT count(*) FROM alerts WHERE type='incident_unrouted')`, alphaID,
		fmt.Sprintf("#incident/%d", mine[0].Number)).Scan(&told, &alerts); err != nil || told != 1 || alerts != 0 {
		t.Fatalf("unrouted: %d told, %d alerts, %v", told, alerts, err)
	}

	// The link acknowledges alpha's incident as ann, in alpha's trail.
	if status, body := f.toHook(ack[strings.Index(ack, "/hooks/"):], nil, map[string]string{"X-WMI-Ack": "1"}); status != 200 {
		t.Fatalf("acknowledging: %d %s", status, body)
	}
	var i incidents.Incident
	if f.decode(f.expect(vera, "GET", "/api/incidents/"+mine[0].ID, nil, nil, 200, ""), &i); i.State != "acknowledged" || i.AcknowledgedBy != "ann" {
		t.Fatalf("after the link %+v", i)
	}
	if theirs = open(ben); theirs[0].State != "triggered" {
		t.Fatalf("bravo's incident is %q", theirs[0].State)
	}
	// The same key resolves alpha's incident, not bravo's.
	event(alphaHook, alphaToken, "resolve", "Database down", 202)
	m.TenantPass(f.ctx, tenant.ID(alphaID), false)
	if len(open(ann)) != 0 {
		t.Fatal("alpha's event did not resolve its incident")
	}
	if len(open(ben)) != 1 {
		t.Fatal("alpha's event resolved bravo's incident")
	}

	// A calendar is its tenant's, and closes with it, as the integration does.
	var schedules []incidents.Schedule
	f.decode(f.expect(ann, "GET", "/api/oncall/schedules", nil, nil, 200, ""), &schedules)
	var feed incidents.ICSFeed
	f.decode(f.expect(ann, "POST", "/api/oncall/schedules/"+schedules[0].ID+"/ics", map[string]any{}, nil, 200, ""), &feed)
	calendar := func() (int, string) {
		res, err := http.Get(f.srv.URL + feed.URL[strings.Index(feed.URL, "/hooks/"):])
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	if status, body := calendar(); status != 200 || !strings.Contains(body, "On call: ann") {
		t.Fatalf("calendar %d %s", status, body)
	}
	if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='archived' WHERE id=$1`, alphaID); err != nil {
		t.Fatal(err)
	}
	if status, _ := calendar(); status != 404 {
		t.Errorf("an archived tenant's calendar: %d", status)
	}
	event(alphaHook, alphaToken, "trigger", "Database down", 503)

	// The provider's password is sealed with the tenant's own key.
	var sealed string
	if err := db.QueryRow(f.ctx, `SELECT destination FROM incident_paging_providers WHERE tenant_id=$1`, alphaID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	var id string
	_ = db.QueryRow(f.ctx, `SELECT id::text FROM incident_paging_providers WHERE tenant_id=$1`, alphaID).Scan(&id)
	if inner, _, err := m.Vault.OpenFor("incidents.provider", id, sealed); err != nil || strings.Contains(inner, "1.1.1.1") {
		t.Errorf("the platform's own key alone opens a tenant's paging provider (%v)", err)
	}
}
