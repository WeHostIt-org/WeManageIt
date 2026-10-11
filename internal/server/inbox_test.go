package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"testing"

	"wemanageit/internal/modules/alerts"
)

// TestNotificationInbox keeps each person's notifications of alerts with
// an unread count: warnings and above by default, chosen levels and types,
// read one at a time or all at once, and private to each person.
func TestNotificationInbox(t *testing.T) {
	f := newBackupFixture(t)
	f.call("POST", "/api/users", map[string]string{"username": "inbox-viewer", "password": "inbox-viewer-password", "role": "viewer"}, 201)
	jar, _ := cookiejar.New(nil)
	viewer := &http.Client{Jar: jar, Transport: f.admin.Transport}
	as := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, out)
		}
		return out
	}
	as(viewer, "POST", "/api/auth/login", map[string]string{"username": "inbox-viewer", "password": "inbox-viewer-password"}, 200)
	type inbox struct {
		Unread int
		Items  []struct {
			ID                        int64
			Event, Type, Level, Title string
			ReadAt                    *string
		}
	}
	read := func(c *http.Client, query string) inbox {
		var i inbox
		json.Unmarshal(as(c, "GET", "/api/notifications"+query, nil, 200), &i)
		return i
	}
	// The viewer wants info and above, but only backup runs.
	as(viewer, "PUT", "/api/notifications/settings", map[string]any{"minLevel": "loud"}, 400)
	as(viewer, "PUT", "/api/notifications/settings", map[string]any{"minLevel": "info", "types": []string{"nope"}}, 400)
	as(viewer, "PUT", "/api/notifications/settings", map[string]any{"minLevel": "info", "types": []string{"backup_run"}}, 200)

	raise := func(e alerts.Event) {
		t.Helper()
		if err := f.app.Alerts.Raise(f.ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	raise(alerts.Event{Key: "backup:policy:x", Type: alerts.BackupRun, Level: "critical", EnvironmentID: f.server, ResourceKind: "environment", ResourceID: f.server, Title: "Backup failed: nightly"})
	raise(alerts.Event{Key: "usage:x", Type: alerts.ServerUsage, Level: "warning", EnvironmentID: f.server, ResourceKind: "environment", ResourceID: f.server, Title: "Disk 85% on storage-01"})
	if err := f.app.Alerts.Notify(f.ctx, alerts.Event{Key: "backup:policy:x:ok", Type: alerts.BackupRun, Level: "info", EnvironmentID: f.server, Title: "Backup succeeded: nightly"}); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Alerts.Resolve(f.ctx, "backup:policy:x", "Fixed"); err != nil {
		t.Fatal(err)
	}

	// The administrator (default: warning and above, every type) sees the
	// failure, the usage warning and the resolution, not the info event.
	admin := read(f.admin, "")
	if admin.Unread != 3 || len(admin.Items) != 3 || admin.Items[0].Event != "resolve" || admin.Items[2].Title != "Backup failed: nightly" {
		t.Fatalf("admin inbox %+v", admin)
	}
	// The viewer sees only backup runs, info included.
	v := read(viewer, "")
	titles := []string{}
	for _, i := range v.Items {
		titles = append(titles, i.Event+" "+i.Title)
	}
	if v.Unread != 3 || len(titles) != 3 || titles[0] != "resolve Backup failed: nightly" || titles[1] != "open Backup succeeded: nightly" || titles[2] != "open Backup failed: nightly" {
		t.Fatalf("viewer inbox %v", titles)
	}

	// Marking read is per person.
	as(viewer, "POST", "/api/notifications/"+itoa(int(admin.Items[0].ID))+"/read", nil, 404)
	as(viewer, "POST", "/api/notifications/"+itoa(int(v.Items[2].ID))+"/read", nil, 200)
	if v = read(viewer, "?unread=true"); v.Unread != 2 || len(v.Items) != 2 {
		t.Fatalf("after reading one %+v", v)
	}
	if admin = read(f.admin, ""); admin.Unread != 3 {
		t.Fatalf("admin after viewer read %+v", admin)
	}
	var all struct{ Read int }
	json.Unmarshal(as(viewer, "POST", "/api/notifications/read", nil, 200), &all)
	if v = read(viewer, ""); all.Read != 2 || v.Unread != 0 || len(v.Items) != 3 || v.Items[0].ReadAt == nil {
		t.Fatalf("after read all %d %+v", all.Read, v)
	}
	var settings struct {
		MinLevel string
		Types    []string
	}
	json.Unmarshal(as(viewer, "GET", "/api/notifications/settings", nil, 200), &settings)
	if settings.MinLevel != "info" || len(settings.Types) != 1 {
		t.Fatalf("settings %+v", settings)
	}
	as(viewer, "GET", "/api/notifications?limit=500", nil, 400)
}
