package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/incidents"
)

// TestOnCallAndPaging covers phases B and C: schedules with overrides
// and the ICS feed, contact methods behind the SSRF guard, escalation
// through a policy's steps with a fake clock, the fallback alert when
// nobody can be paged, and acknowledging from a notification link.
func TestOnCallAndPaging(t *testing.T) {
	f := newIncidentFixture(t)
	var mu sync.Mutex
	hooks := []map[string]any{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		mu.Lock()
		hooks = append(hooks, v)
		mu.Unlock()
	}))
	defer receiver.Close()
	var lee struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/users", map[string]string{"username": "inc-lee", "password": "inc-lee-password", "role": "viewer"}, 201), &lee)
	leeClient := newClient()
	f.call(leeClient, "POST", "/api/auth/login", map[string]string{"username": "inc-lee", "password": "inc-lee-password"}, 200)
	viewer := f.ids["inc-viewer"]

	// A daily rotation: the viewer is on call now, lee tomorrow.
	now := time.Now()
	schedule := map[string]any{"name": "Shop primary", "timezone": "Europe/London", "layers": []map[string]any{{"rotation": "daily", "handoff": now.Add(-time.Hour), "participants": []string{viewer, lee.ID}}}}
	f.call(f.viewer, "POST", "/api/oncall/schedules", schedule, 403)
	var s incidents.Schedule
	f.decode(f.call(f.admin, "POST", "/api/oncall/schedules", schedule, 201), &s)
	if s.OnCall == nil || s.OnCall.ID != viewer || s.Next == nil || s.Next.UserID != lee.ID {
		t.Fatalf("schedule %+v", s)
	}
	f.call(f.admin, "POST", "/api/oncall/schedules", map[string]any{"name": "bad", "layers": []map[string]any{{"rotation": "hourly", "handoff": now, "participants": []string{viewer}}}}, 400)
	// Participants cover shifts themselves; nobody else's.
	cover := map[string]any{"userId": lee.ID, "starts": now.Add(2 * time.Hour), "ends": now.Add(3 * time.Hour), "reason": "swap"}
	f.call(f.viewer, "POST", "/api/oncall/schedules/"+s.ID+"/overrides", cover, 403)
	var o incidents.Override
	f.decode(f.call(leeClient, "POST", "/api/oncall/schedules/"+s.ID+"/overrides", cover, 201), &o)
	if o.Replaces != viewer {
		t.Fatalf("override %+v", o)
	}
	var shifts incidents.ShiftList
	f.decode(f.call(f.viewer, "GET", "/api/oncall/schedules/"+s.ID+"/shifts?from="+now.UTC().Format(time.RFC3339)+"&to="+now.Add(24*time.Hour).UTC().Format(time.RFC3339), nil, 200), &shifts)
	if len(shifts.Final) < 3 || shifts.Final[1].UserID != lee.ID || shifts.Final[1].Name != "inc-lee" {
		t.Fatalf("final shifts %+v", shifts.Final)
	}
	var feed incidents.ICSFeed
	f.decode(f.call(f.admin, "POST", "/api/oncall/schedules/"+s.ID+"/ics", nil, 200), &feed)
	path := strings.TrimPrefix(feed.URL, strings.TrimSuffix(feed.URL[:strings.Index(feed.URL, "/hooks/")], "/"))
	res, err := http.Get(f.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	ics, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(ics), "SUMMARY:On call: inc-viewer") {
		t.Fatalf("ics %d %s", res.StatusCode, ics)
	}
	if res, _ := http.Get(f.srv.URL + "/hooks/oncall/" + s.ID + ".ics?token=wrong"); res.StatusCode != 404 {
		t.Fatalf("wrong ICS token: %d", res.StatusCode)
	}

	// Contact methods: private addresses only once an administrator allows
	// the host; secrets never come back; a test verifies push and webhooks.
	hook := map[string]any{"kind": "webhook", "label": "My phone bridge", "fields": map[string]string{"url": receiver.URL + "/page?token=abc", "secret": "s3cret"}}
	f.call(f.viewer, "POST", "/api/me/contact-methods", hook, 400)
	var settings incidents.Settings
	f.decode(f.call(f.admin, "GET", "/api/incidents/settings", nil, 200), &settings)
	settings.PrivateHosts = []string{"127.0.0.1"}
	f.call(f.admin, "PUT", "/api/incidents/settings", settings, 200)
	var cm incidents.ContactMethod
	f.decode(f.call(f.viewer, "POST", "/api/me/contact-methods", hook, 201), &cm)
	if cm.Verified || cm.Fields != nil || !strings.HasPrefix(cm.Hint, "127.0.0.1") {
		t.Fatalf("contact method %+v", cm)
	}
	var tested incidents.TestResult
	f.decode(f.call(f.viewer, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, 200), &tested)
	if !tested.OK {
		t.Fatalf("test page %+v", tested)
	}
	var mine []incidents.ContactMethod
	f.decode(f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200), &mine)
	if len(mine) != 1 || !mine[0].Verified {
		t.Fatalf("not verified %+v", mine)
	}
	f.call(f.admin, "GET", "/api/me/contact-methods/"+cm.ID+"/test", nil, 405)
	f.call(f.admin, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, 404) // someone else's
	f.call(f.viewer, "PUT", "/api/me/notification-rules", map[string]any{"high": []map[string]any{{"delayMinutes": 0, "contactMethodId": cm.ID}}, "low": []map[string]any{}}, 200)
	f.call(f.viewer, "PUT", "/api/me/notification-rules", map[string]any{"high": []map[string]any{}, "low": []map[string]any{}}, 400) // on a schedule
	var provider struct{ ID string }
	f.call(f.viewer, "POST", "/api/incident-providers", map[string]any{"name": "x", "scope": "instance", "channel": "sms", "kind": "twilio"}, 403)
	f.call(f.admin, "POST", "/api/incident-providers", map[string]any{"name": "x", "scope": "instance", "channel": "sms", "kind": "slack"}, 400)
	_ = provider

	// A policy: the schedule first, then lee (who cannot be paged), with a
	// channel post to an Alerter.
	var channel alerts.Alerter
	f.decode(f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "ops channel", "kind": "webhook", "enabled": true, "minLevel": "critical", "types": []string{"instance_health"}, "destination": map[string]any{"url": receiver.URL + "/channel"}}, 200), &channel)
	var p incidents.Policy
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Shop", "alerterIds": []string{channel.ID}, "fallback": "admins",
		"steps": []map[string]any{{"delayMinutes": 5, "targets": []map[string]string{{"kind": "schedule", "id": s.ID}}}, {"delayMinutes": 5, "targets": []map[string]string{{"kind": "user", "id": lee.ID}}}}}, 201), &p)
	var detail incidents.Policy
	f.decode(f.call(f.viewer, "GET", "/api/escalation-policies/"+p.ID, nil, 200), &detail)
	if len(detail.Now) != 2 || len(detail.Now[0].People) != 1 || detail.Now[0].People[0].ID != viewer || len(detail.Warnings) == 0 {
		t.Fatalf("policy now %+v", detail)
	}
	f.call(f.admin, "DELETE", "/api/oncall/schedules/"+s.ID, nil, 409)

	var rules []incidents.Rule
	f.decode(f.call(f.admin, "GET", "/api/incident-rules", nil, 200), &rules)
	rules[0].Enabled, rules[0].EscalationPolicyID = true, p.ID
	f.call(f.admin, "PUT", "/api/incident-rules/"+rules[0].ID, rules[0], 200)
	f.raise("pay-1", "critical", "pay-1 stopped", nil)
	f.process()
	f.app.Incidents.EscalateNow(f.ctx)
	list := f.incidents(f.admin, "")
	if len(list) != 1 || list[0].EscalationStep != 1 {
		t.Fatalf("incident %+v", list)
	}
	inc := list[0]
	var ack string
	mu.Lock()
	for _, h := range hooks {
		links, _ := h["links"].([]any)
		for _, l := range links {
			if m, _ := l.(map[string]any); m["kind"] == "acknowledge" {
				ack, _ = m["url"].(string)
			}
		}
	}
	channels := len(hooks)
	mu.Unlock()
	if ack == "" || channels < 3 { // test page, the viewer's page, the channel post
		t.Fatalf("no acknowledge link in %d hooks", channels)
	}

	// Five minutes later step 2 has nobody to page: the fallback alert.
	f.app.Incidents.Now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	f.app.Incidents.EscalateNow(f.ctx)
	var open []alerts.Alert
	f.decode(f.call(f.admin, "GET", "/api/alerts?state=open", nil, 200), &open)
	unrouted := false
	for _, a := range open {
		unrouted = unrouted || a.Type == alerts.IncidentUnrouted
	}
	if !unrouted {
		t.Fatalf("no unrouted alert: %+v", open)
	}
	// That alert is critical too, but opens no incident of its own, which
	// nobody could be paged for either.
	f.process()
	if n := len(f.incidents(f.admin, "")); n != 1 {
		t.Fatalf("%d incidents after the unrouted alert", n)
	}
	f.app.Incidents.Now = nil

	// The link: GET only shows a page; POST acknowledges as the viewer.
	ackPath := ack[strings.Index(ack, "/hooks/"):]
	res, err = http.Get(f.srv.URL + ackPath)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), "Acknowledge as inc-viewer") || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("ack page %d %s", res.StatusCode, page)
	}
	var still incidents.Incident
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+inc.ID, nil, 200), &still)
	if still.State != "triggered" {
		t.Fatalf("GET acknowledged: %+v", still)
	}
	form, _ := http.NewRequest("POST", f.srv.URL+ackPath, strings.NewReader("t=1&n=forged"))
	form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if res, _ := http.DefaultClient.Do(form); res.StatusCode != 400 {
		t.Fatalf("forged form: %d", res.StatusCode)
	}
	req, _ := http.NewRequest("POST", f.srv.URL+ackPath, nil)
	req.Header.Set("X-WMI-Ack", "1")
	res, err = http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("ack post: %v %d", err, res.StatusCode)
	}
	res.Body.Close()
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+inc.ID, nil, 200), &still)
	if still.State != "acknowledged" || still.AcknowledgedBy != "inc-viewer" {
		t.Fatalf("after link %+v", still)
	}
	f.process()
	f.decode(f.call(f.admin, "GET", "/api/alerts?state=open", nil, 200), &open)
	for _, a := range open {
		if a.Type == alerts.IncidentUnrouted {
			t.Fatal("unrouted alert still open after acknowledging")
		}
	}
	if res, _ := http.Get(f.srv.URL + "/hooks/incidents/ack/not-a-token"); res.StatusCode != 404 {
		t.Fatalf("bad token: %d", res.StatusCode)
	}
	var pages []incidents.PageDelivery
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+inc.ID+"/pages", nil, 200), &pages)
	if len(pages) < 2 {
		t.Fatalf("pages %+v", pages)
	}
	for _, pg := range pages {
		if strings.Contains(pg.Error, "127.0.0.1") {
			t.Fatalf("address in page error %+v", pg)
		}
	}
	// The viewer's shifts and incidents.
	var me incidents.MyOnCall
	f.decode(f.call(f.viewer, "GET", "/api/me/oncall", nil, 200), &me)
	if !me.OnCallNow || len(me.Incidents) != 1 {
		t.Fatalf("my on-call %+v", me)
	}
}

func newClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}
