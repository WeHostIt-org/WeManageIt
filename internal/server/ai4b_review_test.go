package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ai4RawCall makes a request and answers its status and body, whatever they
// are.
func ai4RawCall(f *incidentFixture, c *http.Client, method, path string, body any) (int, string) {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

// TestAI4PartTwoReviewFixes keeps the second AI4 security review's
// findings fixed (the reviewer's proofs, turned into checks): digests never
// land in the shared alerts list and stay masked; their Alerters are
// checked at save and at each run; Send Now obeys the switches; a per-item
// deny holds whatever the item is called; the Knowledge store follows
// edits and a space made restricted; passages are masked; Search By
// Meaning is bounded; an Observe log query that cannot be tied to a
// Server is refused while a Server deny exists; and digests catch up once
// after downtime.
func TestAI4PartTwoReviewFixes(t *testing.T) {
	k := newAssistantKit(t, "troubleshoot")
	f := k.f
	k.settings(nil, 200)
	policy := func(change map[string]any) {
		t.Helper()
		var p map[string]any
		f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &p)
		change["version"] = p["version"]
		f.call(f.admin, "PUT", "/api/ai/policy", change, 200)
	}
	policy(map[string]any{"helpers": map[string]bool{"incident_status_update": true}, "digests": true, "knowledge": true, "containerLogs": true})

	// 3. A per-item deny holds for every spelling of the item.
	newIncident := func(title string) (string, string) {
		code, body := ai4RawCall(f, f.admin, "POST", "/api/incidents", map[string]any{"title": title, "severity": 3})
		if code >= 300 {
			t.Fatalf("create incident: %d %s", code, body)
		}
		var inc struct {
			ID     string
			Number int
		}
		_ = json.Unmarshal([]byte(body), &inc)
		return inc.ID, fmt.Sprint(inc.Number)
	}
	incID, num := newIncident("Payments down")
	_, otherNum := newIncident("Search slow")
	f.call(f.admin, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "instance", "reason": "Test", "version": rulesVersion(t, f),
		"changes": []map[string]string{{"node": "incidents/incidents", "itemKind": "incident", "itemId": num, "capability": "explain", "effect": "deny"}}}, 200)
	preview := func(id string) (int, string) {
		return ai4RawCall(f, f.operator, "POST", "/api/ai/helpers/preview", map[string]any{"helper": "incident_status_update",
			"item": map[string]string{"kind": "incident", "id": id, "name": "x"}, "provider": "ai_ollama", "model": "fake-chat"})
	}
	for _, id := range []string{num, "INC-" + num, "inc-" + num, incID, " " + num} {
		if code, body := preview(id); code < 400 || strings.Contains(body, "shareId") {
			t.Fatalf("a denied incident spelled %q was shared: %d %.200s", id, code, body)
		}
	}
	if code, body := preview(otherNum); code != 200 {
		t.Fatalf("an allowed incident: %d %.300s", code, body)
	}

	// 2. Digest Alerters: an unknown one, and one not open for digests,
	// are refused for people who are not administrators.
	var mu sync.Mutex
	var delivered []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		delivered = append(delivered, string(b))
		mu.Unlock()
	}))
	t.Cleanup(receiver.Close)
	f.call(f.admin, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "instance", "reason": "Test", "version": rulesVersion(t, f),
		"changes": []map[string]string{{"node": "overview/alerts", "capability": "explain", "effect": "allow"}}}, 200)
	digest := func(route string, want int) map[string]any {
		t.Helper()
		var d map[string]any
		f.decode(f.call(f.operator, "POST", "/api/ai/digests", map[string]any{"name": "Morning", "cadence": "daily", "hour": 7, "sections": []string{"alerts"},
			"route": []string{route}, "provider": "ai_ollama", "model": "fake-chat", "enabled": true}, want), &d)
		return d
	}
	digest("11111111-2222-4333-8444-555555555555", 403)
	var hook map[string]any
	f.decode(f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "digest hook", "kind": "webhook", "enabled": true, "minLevel": "info",
		"destination": map[string]any{"url": receiver.URL + "/hook"}}, 200), &hook)
	hookID := hook["id"].(string)
	digest(hookID, 403)
	var usable []map[string]any
	f.decode(f.call(f.operator, "GET", "/api/ai/digests/alerters", nil, 200), &usable)
	if len(usable) != 0 {
		t.Fatalf("a person sees Alerters not open for digests: %v", usable)
	}
	setDigests := func(on bool) {
		var a map[string]any
		for _, x := range listAlerters(t, f) {
			if x["id"] == hookID {
				a = x
			}
		}
		a["aiDigests"] = on
		f.call(f.admin, "PUT", "/api/alerters/"+hookID, a, 200)
	}
	setDigests(true)
	f.decode(f.call(f.operator, "GET", "/api/ai/digests/alerters", nil, 200), &usable)
	if len(usable) != 1 || usable[0]["id"] != hookID || usable[0]["destination"] != nil {
		t.Fatalf("Alerters open for digests: %v", usable)
	}
	d := digest(hookID, 200)
	runURL := "/api/ai/digests/" + d["id"].(string) + "/run"

	// 1. A digest is delivered without a row in the shared alerts list,
	// masked whatever the provider.
	if _, err := f.app.AI.DB.Exec(f.ctx, `INSERT INTO alerts(key,type,level,title,message,started_at) VALUES('db-down','instance_health','warning','Database 10.20.30.40 down','x',now())`); err != nil {
		t.Fatal(err)
	}
	var ran map[string]any
	f.decode(f.call(f.operator, "POST", runURL, nil, 200), &ran)
	if ran["lastState"] != "sent" {
		t.Fatalf("digest run: %v", ran)
	}
	var rows int
	_ = f.app.AI.DB.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE type='ai_digest' OR key LIKE 'ai_digest:%'`).Scan(&rows)
	mu.Lock()
	got := strings.Join(delivered, "\n")
	mu.Unlock()
	if rows != 0 || !strings.Contains(got, "AI generated digest") {
		t.Fatalf("digest delivery: %d alert rows, delivered %q", rows, got)
	}
	if k.fake.sent("10.20.30.40") || strings.Contains(got, "10.20.30.40") {
		t.Fatal("a digest was not masked")
	}

	// 2 again: the Alerter is checked at each run.
	setDigests(false)
	if _, err := f.app.AI.DB.Exec(f.ctx, `UPDATE ai_digests SET last_at=now()-interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	f.decode(f.call(f.operator, "POST", runURL, nil, 200), &ran)
	if ran["lastState"] != "failed" {
		t.Fatalf("a run through an Alerter closed to digests: %v", ran)
	}
	setDigests(true)

	// 8. Send Now obeys the digest switch and the kill switch.
	_, _ = f.app.AI.DB.Exec(f.ctx, `UPDATE ai_digests SET last_at=now()-interval '2 hours'`)
	policy(map[string]any{"digests": false})
	f.call(f.operator, "POST", runURL, nil, 403)
	policy(map[string]any{"digests": true})
	_, _ = f.app.AI.DB.Exec(f.ctx, `UPDATE ai_policy SET kill_switch=true`)
	f.call(f.operator, "POST", runURL, nil, 403)
	_, _ = f.app.AI.DB.Exec(f.ctx, `UPDATE ai_policy SET kill_switch=false`)

	// 12. After downtime a digest runs once and its next run is due later.
	mu.Lock()
	before := len(delivered)
	mu.Unlock()
	_, _ = f.app.AI.DB.Exec(f.ctx, `UPDATE ai_digests SET next_at=now()-interval '3 days', last_at=now()-interval '2 hours'`)
	f.app.AI.RunDueDigests(f.ctx)
	f.app.AI.RunDueDigests(f.ctx)
	var next time.Time
	_ = f.app.AI.DB.QueryRow(f.ctx, `SELECT next_at FROM ai_digests`).Scan(&next)
	mu.Lock()
	after := len(delivered)
	mu.Unlock()
	if after != before+1 || !next.After(time.Now()) {
		t.Fatalf("catching up: %d deliveries, next at %v", after-before, next)
	}

	// 4 and 5. The Knowledge store: text and restriction as they are now,
	// passages masked.
	var space struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/docs/spaces", map[string]any{"name": "Ops Open", "visibility": "internal"}, 201), &space)
	var page struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/docs/pages", map[string]any{"spaceId": space.ID, "title": "Failover notes",
		"body": "Failover the primary database quickly. password=hunter2zebra-knowledge"}, 201), &page)
	f.app.AI.KnowledgeSync = true
	f.call(f.admin, "POST", "/api/ai/knowledge/reindex", nil, 202)
	search := func() string {
		t.Helper()
		return string(f.call(f.admin, "GET", "/api/ai/knowledge/search?q=failover+primary+database&sources=docs", nil, 200))
	}
	// Docs passages are decided at the Spaces page: closed by default.
	if s := search(); strings.Contains(s, page.ID) {
		t.Fatalf("a Docs passage without read.personal: %s", s)
	}
	// Docs page text is read.personal at the Spaces page, off in every preset.
	f.call(f.admin, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "instance", "reason": "Test", "version": rulesVersion(t, f),
		"changes": []map[string]string{{"node": "docs/spaces", "capability": "read.personal", "effect": "allow"}}}, 200)
	if s := search(); !strings.Contains(s, page.ID) || strings.Contains(s, "hunter2zebra") {
		t.Fatalf("knowledge search: %s", s)
	}
	if _, err := f.app.AI.DB.Exec(f.ctx, `UPDATE docs_pages SET body='Nothing here any more.' WHERE id=$1`, page.ID); err != nil {
		t.Fatal(err)
	}
	if s := search(); strings.Contains(s, page.ID) || strings.Contains(s, "Failover the primary") {
		t.Fatalf("edited text was still used: %s", s)
	}

	// 7. Search By Meaning has an hourly limit per person.
	if _, err := f.app.AI.DB.Exec(f.ctx, `INSERT INTO ai_knowledge_searches(user_id) SELECT $1 FROM generate_series(1,120)`, f.ids["inc-operator"]); err != nil {
		t.Fatal(err)
	}
	f.call(f.operator, "GET", "/api/ai/knowledge/search?q=failover", nil, 429)

	// 6. An Observe log query that names no Server is refused while a
	// Server's logs are denied.
	f.call(f.admin, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "instance", "reason": "Test", "version": rulesVersion(t, f),
		"changes": []map[string]string{{"node": "infrastructure/servers", "itemKind": "server", "itemId": "denied-server", "capability": "logs", "effect": "deny"}}}, 200)
	observe := func(query string) (int, string) {
		return ai4RawCall(f, f.operator, "POST", "/api/ai/help/preview", map[string]any{"kind": "logs", "node": "observe/logs-browser", "title": "logs",
			"logs": map[string]any{"kind": "observe", "datasource": "wmi-logs", "query": query}, "provider": "ai_ollama", "model": "fake-chat"})
	}
	for _, q := range []string{`{level="error"}`, `{wmi_environment=~"denied.*"}`, `{wmi_environment="denied-server"}`} {
		if code, body := observe(q); code != 403 || strings.Contains(body, "shareId") {
			t.Fatalf("Observe logs %s: %d %.200s", q, code, body)
		}
	}
}

// listAlerters answers the Alerters as an administrator sees them.
func listAlerters(t *testing.T, f *incidentFixture) []map[string]any {
	var out []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/alerters", nil, 200), &out)
	return out
}
