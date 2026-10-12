package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// TestPangolinEvents follows Pangolin's health and events: site and target
// health changes become events and Alerters' alerts (unknown health is
// neither a problem nor a recovery), the action log is polled without
// duplicates and caught up when one poll cannot read it all, streamed
// events are authenticated and deduplicated, credentials are redacted,
// retention applies, and editions without logs say so.
func TestPangolinEvents(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}}
	shop := "shop.example.com"
	p.Resources = []*pangolintest.Resource{{ResourceID: 1, NiceID: "shop", Name: "Shop", Mode: "http", FullDomain: &shop, SSO: true, Enabled: true, Org: "acme"}}
	p.Targets = []*pangolintest.Target{{TargetID: 10, ResourceID: 1, SiteID: 1, IP: "web", Port: 80, Mode: "http", Enabled: true, HCEnabled: true}}
	p.Healthy["web"] = true
	p.Unlock()
	conn := newPangolinConnection(f, p, "Edge", "org-key", nil)
	sync := func() { f.call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200) }
	open := func() int {
		var n int
		f.db.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE type='pangolin_health' AND resolved_at IS NULL`).Scan(&n)
		return n
	}
	status := func() pangolin.EventStatus {
		var s pangolin.EventStatus
		json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+conn+"/events", nil, 200), &s)
		return s
	}
	sync()
	if open() != 0 {
		t.Fatal("alerts at the first import")
	}

	// A site going offline and a target turning unhealthy raise alerts.
	p.Lock()
	p.Sites[0].Online = false
	delete(p.Healthy, "web")
	p.Unhealthy["web"] = true
	p.Unlock()
	sync()
	if open() != 2 {
		t.Fatalf("%d open alerts", open())
	}
	health := []string{}
	for _, e := range status().Events {
		if e.Kind == "health" {
			health = append(health, e.Action)
		}
	}
	if strings.Join(health, ",") != "site:1 offline,target:10 unhealthy" && strings.Join(health, ",") != "target:10 unhealthy,site:1 offline" {
		t.Fatalf("health events %v", health)
	}
	// Unknown health resolves nothing.
	p.Lock()
	delete(p.Unhealthy, "web")
	p.Targets[0].HealthStatus = "unknown"
	p.Unlock()
	sync()
	if open() != 2 {
		t.Fatalf("unknown health changed alerts: %d open", open())
	}
	p.Lock()
	p.Sites[0].Online = true
	p.Healthy["web"] = true
	p.Unlock()
	sync()
	if open() != 0 {
		t.Fatalf("%d alerts still open after recovery", open())
	}

	// The action log is polled without duplicates, with credentials
	// redacted and actions in the audit log.
	now := time.Now().Unix()
	entry := func(at int64, actor, action string) pangolintest.ActionLogEntry {
		return pangolintest.ActionLogEntry{OrgID: "acme", Action: action, ActorType: "user", ActorID: actor + "-id", Actor: actor, Timestamp: at, Metadata: map[string]any{"resourceId": 1, "password": "hunter2"}}
	}
	p.Lock()
	p.ActionLog = []pangolintest.ActionLogEntry{entry(now-180, "alice", "updateResource"), entry(now-120, "alice", "createTarget"), entry(now-60, "bob", "deleteTarget")}
	p.Unlock()
	sync()
	sync()
	actions := func() []pangolin.Event {
		out := []pangolin.Event{}
		for _, e := range status().Events {
			if e.Kind == "action" {
				out = append(out, e)
			}
		}
		return out
	}
	got := actions()
	if len(got) != 3 || strings.Contains(string(got[0].Detail), "hunter2") || !strings.Contains(string(got[0].Detail), "[redacted]") {
		t.Fatalf("polled %d: %s", len(got), got[0].Detail)
	}
	var audited int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE actor='pangolin:alice' AND action='pangolin.updateResource' AND outcome='external'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audited %d", audited)
	}
	// More than one poll reads: the oldest unread events stay pending and
	// later polls read back through them; nothing is missed.
	f.app.Pangolin.EventPage, f.app.Pangolin.EventPages = 2, 2
	p.Lock()
	for i := 0; i < 7; i++ {
		p.ActionLog = append(p.ActionLog, entry(now-50+int64(i), "carol", "updateTarget"))
	}
	p.Unlock()
	sync()
	if s := status(); len(actions()) != 7 || !strings.Contains(s.Note, "Catching up: 4 of 7 older events read") {
		t.Fatalf("first catch-up poll: %d actions, %q", len(actions()), s.Note)
	}
	sync()
	if s := status(); len(actions()) != 10 || s.Note != "" {
		t.Fatalf("after catching up: %d actions, %q", len(actions()), s.Note)
	}
	sync()
	if len(actions()) != 10 {
		t.Fatal("duplicates after catching up")
	}

	// Streamed events: authenticated by the stream's token, deduplicated,
	// in Pangolin's json_array and ndjson formats.
	f.call("POST", "/api/pangolin/connections/"+conn+"/events/stream", map[string]string{"url": "http://insecure.example.com"}, 400)
	f.call("POST", "/api/pangolin/connections/"+conn+"/events/stream", map[string]string{"url": "https://manage.example.com"}, 200)
	p.Lock()
	var config map[string]any
	json.Unmarshal([]byte(p.Destinations[0]["config"].(string)), &config)
	sends := p.Destinations[0]["sendAccessLogs"] == true && p.Destinations[0]["sendActionLogs"] == true
	p.Unlock()
	token, _ := config["bearerToken"].(string)
	if config["url"] != "https://manage.example.com/hooks/pangolin/"+conn+"/events" || config["authType"] != "bearer" || len(token) != 64 || !sends {
		t.Fatalf("destination %+v", config)
	}
	post := func(token, contentType, body string) (int, string) {
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/hooks/pangolin/"+conn+"/events", bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", contentType)
		res, err := f.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	stamp := time.Now().UTC().Format(time.RFC3339)
	batch := `[{"event":"access","timestamp":"` + stamp + `","data":{"id":501,"actor":"dave","action":"login","ip":"203.0.113.9","apiKey":"secret-value"}},{"event":"connection","timestamp":"` + stamp + `","data":{"id":77,"siteId":1}}]`
	if code, body := post("wrong", "application/json", batch); code != 401 {
		t.Fatalf("wrong token %d %s", code, body)
	}
	if code, body := post(token, "application/json", batch); code != 200 || body != `{"added":2,"duplicates":0}`+"\n" {
		t.Fatalf("stream %d %s", code, body)
	}
	if code, body := post(token, "application/json", batch); code != 200 || !strings.Contains(body, `"duplicates":2`) {
		t.Fatalf("replay %d %s", code, body)
	}
	ndjson := `{"event":"request","timestamp":"` + stamp + `","data":{"id":9001,"path":"/"}}` + "\n" + `{"event":"request","timestamp":"` + stamp + `","data":{"id":9002,"path":"/x"}}` + "\n"
	if code, body := post(token, "application/x-ndjson", ndjson); code != 200 || !strings.Contains(body, `"added":2`) {
		t.Fatalf("ndjson %d %s", code, body)
	}
	s := status()
	if !s.Streaming || s.StreamedAt == nil || s.Stale {
		t.Fatalf("status %+v", s)
	}
	for _, e := range s.Events {
		if e.Kind == "access" && (strings.Contains(string(e.Detail), "secret-value") || !strings.Contains(string(e.Detail), "203.0.113.9")) {
			t.Fatalf("access event %s", e.Detail)
		}
	}

	// Retention prunes old events.
	f.db.Exec(f.ctx, `INSERT INTO pangolin_events(connection_id,key,kind,at,source) VALUES($1,'old','action',now()-interval '3 days','poll')`, conn)
	f.call("PUT", "/api/pangolin/connections/"+conn+"/events/retention", map[string]int{"retentionDays": 0}, 400)
	f.call("PUT", "/api/pangolin/connections/"+conn+"/events/retention", map[string]int{"retentionDays": 1}, 200)
	var old int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM pangolin_events WHERE key='old'`).Scan(&old)
	if old != 0 {
		t.Fatal("old event kept")
	}

	// Editions without the action log or streaming say so; health is
	// still followed.
	p.Lock()
	p.Unlicensed["logs"], p.Unlicensed["streaming"] = true, true
	p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+conn+"/capabilities", nil, 200)
	sync()
	if s = status(); s.Polling != "unavailable" || !strings.Contains(s.Note, "not part of this Pangolin edition") {
		t.Fatalf("unlicensed %+v", s)
	}
	if body := string(f.call("POST", "/api/pangolin/connections/"+conn+"/events/stream", map[string]string{"url": "https://manage.example.com"}, 502)); !strings.Contains(body, "not part of this Pangolin edition") {
		t.Fatalf("unlicensed streaming %s", body)
	}
	// Without recent polls or streamed events the evidence is stale.
	f.db.Exec(f.ctx, `UPDATE pangolin_connections SET events_polled_at=now()-interval '2 hours',streamed_at=NULL`)
	if s = status(); !s.Stale {
		t.Fatal("old evidence not stale")
	}
}
