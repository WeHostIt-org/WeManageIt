package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

func setup(t *testing.T, ctx context.Context) (*pgxpool.Pool, *alerts.Module, *Module) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "notify_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	if _, err = agents.New(ctx, db, vault); err != nil {
		t.Fatal(err)
	}
	am, err := alerts.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	nm, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// Starting again changes nothing.
	if _, err = New(ctx, db); err != nil {
		t.Fatal(err)
	}
	am.OnEvent = nm.RecordAlert
	return db, am, nm
}

func get(t *testing.T, h http.HandlerFunc, path, role string, reach platform.Reach, pattern ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	ctx := platform.WithUser(r.Context(), platform.User{ID: "u", Username: role, Role: role})
	if reach != nil {
		ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach { return reach })
	}
	r = r.WithContext(ctx)
	if len(pattern) == 2 {
		r.SetPathValue(pattern[0], pattern[1])
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func TestAlertsBecomeEvents(t *testing.T) {
	ctx := context.Background()
	db, am, nm := setup(t, ctx)

	// Core's alert types and its other events are in the catalogue.
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM notify_event_types WHERE origin='core'`).Scan(&n); err != nil || n != len(alerts.Types)+len(InternalTypeKeys()) {
		t.Fatalf("core types %d %v, want %d", n, err, len(alerts.Types)+len(InternalTypeKeys()))
	}

	e := alerts.Event{Key: "backup:nightly", Type: alerts.BackupRun, Level: "warning", Title: "Backup partly saved: nightly", Message: "1 of 2 repositories", Details: map[string]string{"Policy": "nightly"}}
	if err := am.Raise(ctx, e); err != nil {
		t.Fatal(err)
	}
	e.Level, e.Title = "critical", "Backup failed: nightly"
	if err := am.Raise(ctx, e); err != nil {
		t.Fatal(err)
	}
	// The same level again is no change and records nothing.
	if err := am.Raise(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := am.Resolve(ctx, e.Key, "Backup succeeded"); err != nil {
		t.Fatal(err)
	}
	if err := am.Notify(ctx, alerts.Event{Key: "image:web", Type: alerts.ImageUpdate, Level: "info", Title: "Image update found: web", ResourceKind: "stack", ResourceID: "s1", ResourceName: "web"}); err != nil {
		t.Fatal(err)
	}
	if err := am.Raise(ctx, alerts.Event{Key: "plugin-health", Type: "plugin:wemanageit.pangolin:health", Level: "warning", Title: "Site down"}); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Query(ctx, `SELECT type,action,severity,title,dedup_key,source_id::text,fields->>'Policy' FROM notify_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	type rec struct{ typ, action, severity, title, key, source, policy string }
	var got []rec
	for rows.Next() {
		var r rec
		var policy *string
		if err = rows.Scan(&r.typ, &r.action, &r.severity, &r.title, &r.key, &r.source, &policy); err != nil {
			t.Fatal(err)
		}
		if policy != nil {
			r.policy = *policy
		}
		got = append(got, r)
	}
	want := []rec{
		{"alert.backup_run", "open", "warning", "Backup partly saved: nightly", "alert:backup:nightly", InternalSource, "nightly"},
		{"alert.backup_run", "update", "critical", "Backup failed: nightly", "alert:backup:nightly", InternalSource, "nightly"},
		{"alert.backup_run", "resolve", "critical", "Backup failed: nightly", "alert:backup:nightly", InternalSource, "nightly"},
		{"alert.image_update", "event", "info", "Image update found: web", "alert:image:web", InternalSource, ""},
		{"alert.plugin:wemanageit.pangolin:health", "open", "warning", "Site down", "alert:plugin-health", InternalSource, ""},
	}
	if len(got) != len(want) {
		t.Fatalf("events %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	// A plugin's alert type joins the catalogue the first time it is seen.
	var label, origin string
	if err = db.QueryRow(ctx, `SELECT label,origin FROM notify_event_types WHERE key='alert.plugin:wemanageit.pangolin:health'`).Scan(&label, &origin); err != nil || label != "Health" || origin != "plugin" {
		t.Fatalf("plugin type %q %q %v", label, origin, err)
	}

	// The API: list, filter, page, read one, and scope by resource.
	w := get(t, nm.events, "/api/notify/events?type=alert.backup_run", "operator", nil)
	var page EventPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 3 || page.Events[0].Action != "resolve" || page.Events[0].Source != "WeManageIt" || page.NextBefore != 0 {
		t.Fatalf("filtered list %d %s", w.Code, w.Body)
	}
	w = get(t, nm.events, "/api/notify/events?limit=2", "admin", nil)
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 2 || page.NextBefore == 0 {
		t.Fatalf("first page %s", w.Body)
	}
	w = get(t, nm.events, "/api/notify/events?limit=2&before="+itoa(page.NextBefore), "admin", nil)
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 2 {
		t.Fatalf("second page %s", w.Body)
	}
	if w = get(t, nm.events, "/api/notify/events?type=alert.*&severity=critical", "admin", nil); !strings.Contains(w.Body.String(), "Backup failed") || strings.Contains(w.Body.String(), "Site down") {
		t.Fatalf("glob and severity %s", w.Body)
	}
	if w = get(t, nm.events, "/api/notify/events?severity=loud", "admin", nil); w.Code != 400 {
		t.Fatalf("bad severity %d", w.Code)
	}
	if w = get(t, nm.events, "/api/notify/events", "viewer", nil); w.Code != 403 {
		t.Fatalf("viewer %d", w.Code)
	}
	noStacks := platform.Reach(func(kind, id string) bool { return kind != "" && kind != "stack" })
	w = get(t, nm.events, "/api/notify/events?type=alert.image_update", "operator", noStacks)
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 0 {
		t.Fatalf("stack event shown without access: %s", w.Body)
	}
	var imageID int64
	if err = db.QueryRow(ctx, `SELECT id FROM notify_events WHERE type='alert.image_update'`).Scan(&imageID); err != nil {
		t.Fatal(err)
	}
	if w = get(t, nm.event, "/api/notify/events/x", "operator", noStacks, "id", itoa(imageID)); w.Code != 404 {
		t.Fatalf("hidden event %d", w.Code)
	}
	var one Event
	if w = get(t, nm.event, "/api/notify/events/x", "operator", nil, "id", itoa(imageID)); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &one) != nil || one.Subject.Kind != "stack" || one.Subject.Name != "web" || one.AlertID == nil {
		t.Fatalf("event %d %s", w.Code, w.Body)
	}

	w = get(t, nm.eventTypes, "/api/notify/event-types", "operator", nil)
	var types []EventType
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &types) != nil || len(types) != len(alerts.Types)+len(InternalTypeKeys())+1 {
		t.Fatalf("event types %d %s", w.Code, w.Body)
	}
	w = get(t, nm.overview, "/api/notify/overview", "operator", nil)
	var o Overview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &o) != nil || o.Events24h != 5 || o.BySeverity["critical"] != 2 || o.Sources != 1 || len(o.Recent) != 5 {
		t.Fatalf("overview %d %s", w.Code, w.Body)
	}

	// Events older than the retention period are pruned; the alert stays.
	nm.Now = func() time.Time { return time.Now().Add(Retention + time.Hour) }
	if err = nm.prune(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notify_events`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after prune %d %v", n, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM alerts`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("alerts after prune %d %v", n, err)
	}
}

func TestTitleOf(t *testing.T) {
	for in, want := range map[string]string{"backup_run": "Backup Run", "gitlab.pipeline.failed": "Gitlab Pipeline Failed", "a-b:c": "A B C"} {
		if got := titleOf(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
