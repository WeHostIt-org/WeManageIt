package notify

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// TestEventGroups: events are grouped by type and subject, with what is
// still a problem first and critical first within it.
func TestEventGroups(t *testing.T) {
	ctx := context.Background()
	_, am, nm := setup(t, ctx)
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	clock := func() time.Time { now = now.Add(time.Second); return now }
	am.Now, nm.Now = clock, clock
	raise := func(key, typ, level, title, stack string) {
		t.Helper()
		if err := am.Raise(ctx, alerts.Event{Key: key, Type: typ, Level: level, Title: title, ResourceKind: "stack", ResourceID: stack, ResourceName: stack}); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		raise("stack:web", alerts.StackState, "critical", "web down", "web")
		if err := am.Resolve(ctx, "stack:web", ""); err != nil {
			t.Fatal(err)
		}
	}
	raise("backup:db", alerts.BackupRun, "critical", "db not saved", "db")
	raise("stack:db", alerts.StackState, "warning", "db degraded", "db")

	read := func(query string, reach platform.Reach) EventGroupPage {
		t.Helper()
		w := get(t, nm.eventGroups, "/api/notify/event-groups"+query, "operator", reach)
		var p EventGroupPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		return p
	}
	p := read("", nil)
	if p.Total != 3 || p.Matching != 8 || len(p.Groups) != 3 || p.Groups[0].Latest.Title != "db not saved" || p.Groups[1].Latest.Title != "db degraded" {
		t.Fatalf("groups %+v", p)
	}
	web := p.Groups[2]
	if web.Count != 6 || web.Latest.Action != "resolve" || !web.LastAt.After(web.FirstAt) || !web.LastAt.Equal(web.Latest.ReceivedAt) {
		t.Fatalf("web %+v", web)
	}
	if _, ok := p.Counts[itoa(web.Latest.ID)]; !ok {
		t.Fatalf("counts %+v", p.Counts)
	}
	// A group expands to its own events.
	w := get(t, nm.events, "/api/notify/events?limit=4&group="+web.Key, "operator", nil)
	var list EventPage
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Events) != 4 || list.NextBefore == 0 || list.Events[0].Subject.ID != "web" {
		t.Fatalf("expanded %s", w.Body)
	}
	if p = read("?severity=critical&type=alert.stack_*", nil); p.Total != 0 {
		t.Fatalf("a glob ends with .*: %+v", p)
	}
	if p = read("?severity=critical&type=alert.*&limit=1&offset=1", nil); p.Total != 2 || p.Matching != 7 || len(p.Groups) != 1 || p.Groups[0].Key != web.Key {
		t.Fatalf("filtered page %+v", p)
	}
	// Groups and counts leave out subjects a person may not read.
	p = read("", func(kind, id string) bool { return kind == "stack" && id == "db" })
	if p.Total != 2 || p.Matching != 2 || p.Groups[1].Latest.Subject.ID != "db" {
		t.Fatalf("scoped %+v", p)
	}
	for _, q := range []string{"?severity=loud", "?limit=0", "?offset=-1"} {
		if w := get(t, nm.eventGroups, "/api/notify/event-groups"+q, "operator", nil); w.Code != 400 {
			t.Fatalf("%s: %d", q, w.Code)
		}
	}
	if w := get(t, nm.eventGroups, "/api/notify/event-groups", "viewer", nil); w.Code != 403 {
		t.Fatalf("viewer %d", w.Code)
	}
}
