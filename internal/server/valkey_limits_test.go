package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"wemanageit/internal/modules/incidents"
)

// TestRepeatedEventsAndSharedLimits: an alert storm's repeated events are
// answered without being queued again, a trigger after a resolve always
// is, and incoming webhooks and API keys are held to their limits a
// minute. The test Core has no Valkey, so it counts on its own, as every
// Core does when Valkey is absent or down (docs/PERFORMANCE.md).
func TestRepeatedEventsAndSharedLimits(t *testing.T) {
	f := newIncidentFixture(t)
	send := func(path, token string, body any) (int, incidents.InboundAccepted) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Token "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out incidents.InboundAccepted
		raw, _ := io.ReadAll(res.Body)
		_ = json.Unmarshal(raw, &out)
		return res.StatusCode, out
	}
	var ci incidents.IntegrationCreated
	f.decode(f.call(f.admin, "POST", "/api/incident-integrations", map[string]any{"name": "Storm", "format": "events_v2"}, 201), &ci)
	hook := "/hooks/incidents/events/" + ci.ID
	trigger := map[string]any{"event_action": "trigger", "dedup_key": "disk-full", "payload": map[string]any{"summary": "Disk full", "severity": "error", "source": "db-1"}}
	resolve := map[string]any{"event_action": "resolve", "dedup_key": "disk-full"}
	if code, out := send(hook, ci.Token, trigger); code != 202 || out.Status != "queued" {
		t.Fatalf("first trigger: %d %+v", code, out)
	}
	for range 3 {
		if code, out := send(hook, ci.Token, trigger); code != 202 || out.Status != "duplicate" || out.Duplicates != 1 || len(out.DedupKeys) != 1 {
			t.Fatalf("a repeated trigger: %d %+v", code, out)
		}
	}
	var queued int
	if err := f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM incident_inbound WHERE integration_id=$1`, ci.ID).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued %d events for one trigger and its repeats (%v)", queued, err)
	}
	// Resolve, then trigger again: both are processed.
	if code, out := send(hook, ci.Token, resolve); code != 202 || out.Status != "queued" {
		t.Fatalf("resolve: %d %+v", code, out)
	}
	if code, out := send(hook, ci.Token, trigger); code != 202 || out.Status != "queued" {
		t.Fatalf("a trigger after a resolve was suppressed: %d %+v", code, out)
	}

	// Limits a minute, set on the Performance settings.
	var view map[string]any
	f.decode(f.call(f.admin, "GET", "/api/performance/settings", nil, 200), &view)
	view["webhookPerMinute"], view["apiKeyPerMinute"] = 3, 3
	f.call(f.admin, "PUT", "/api/performance/settings", view, 200)
	var other incidents.IntegrationCreated
	f.decode(f.call(f.admin, "POST", "/api/incident-integrations", map[string]any{"name": "Busy", "format": "events_v2"}, 201), &other)
	for i, key := range []string{"a", "b", "c"} {
		ev := map[string]any{"event_action": "trigger", "dedup_key": key, "payload": map[string]any{"summary": "Event " + key, "severity": "info", "source": "x"}}
		if code, _ := send("/hooks/incidents/events/"+other.ID, other.Token, ev); code != 202 {
			t.Fatalf("event %d under the limit: %d", i+1, code)
		}
	}
	over := map[string]any{"event_action": "trigger", "dedup_key": "d", "payload": map[string]any{"summary": "Event d", "severity": "info", "source": "x"}}
	if code, _ := send("/hooks/incidents/events/"+other.ID, other.Token, over); code != 429 {
		t.Fatalf("the fourth event a minute: %d", code)
	}

	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "Busy script", "role": "admin", "days": 1}, 201), &key)
	codes := []int{}
	for range 4 {
		req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/api/environments", nil)
		req.Header.Set("Authorization", "Bearer "+key.Key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		codes = append(codes, res.StatusCode)
	}
	if codes[0] != 200 || codes[2] != 200 || codes[3] != 429 {
		t.Fatalf("API key requests a minute: %v", codes)
	}
}
