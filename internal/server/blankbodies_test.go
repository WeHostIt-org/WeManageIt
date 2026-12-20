package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestNewItemBlankBodies posts what the web forms send for a new Build
// Runner, freeze window and maintenance window: their blanks carry the
// read-only timestamps empty (updatedAt "", createdAt ""), which are not
// times. The server must not refuse the body for that.
func TestNewItemBlankBodies(t *testing.T) {
	f := newIncidentFixture(t)
	post := func(path string, body map[string]any) (int, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := f.admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(data)
	}
	schedule := map[string]any{"strategy": "single", "active": true, "timezone": "UTC", "starts": "2027-01-01T00:00:00Z", "ends": "2027-01-02T00:00:00Z", "startTime": "02:00", "endTime": "04:00",
		"weekdays": []any{}, "daysOfMonth": []any{}, "intervalDays": 7, "cron": "0 3 * * 0", "durationMinutes": 60}

	// Builders.tsx newRunner().
	runner := map[string]any{"id": "", "name": "runner-1", "kind": "servers", "environmentIds": []any{}, "slots": 1, "version": 0, "updatedAt": "", "updatedBy": ""}
	if code, body := post("/api/builders", runner); strings.Contains(body, "Invalid request body") {
		t.Fatalf("new Build Runner: %d %s", code, body)
	}

	// ChangeCalendar.tsx blankFreeze(), titled, with a scope.
	freeze := map[string]any{"id": "", "title": "Holiday freeze", "description": "", "schedule": schedule,
		"scope":   map[string]any{"everything": true, "servers": []any{}, "stacks": []any{}, "tags": []any{}, "environments": []any{}},
		"classes": []any{"deploys"}, "appliesTo": "all", "mode": "block", "deferred": "wait",
		"approval": map[string]any{"workspace": "", "groups": []any{}, "roles": []any{}, "allowSelf": false, "expiresHours": 24, "passMinutes": 60},
		"override": map[string]any{"allowed": true, "maxMinutes": 120, "requireIncident": false},
		"enabled":  true, "createdBy": "", "updatedBy": "", "version": 0, "createdAt": "", "updatedAt": "", "on": false}
	if code, body := post("/api/changes/freezes", freeze); code != 200 && code != 201 {
		t.Fatalf("new freeze: %d %s", code, body)
	}

	// Maintenance.tsx blank(), without on/from/to as its save sends it.
	window := map[string]any{"id": "", "title": "Patch night", "description": "", "monitorIds": []any{}, "version": 0, "updatedAt": ""}
	for k, v := range schedule {
		window[k] = v
	}
	if code, body := post("/api/uptime/maintenance", window); code != 200 && code != 201 {
		t.Fatalf("new maintenance window: %d %s", code, body)
	}
}
