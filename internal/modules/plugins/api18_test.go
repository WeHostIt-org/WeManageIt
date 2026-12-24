package plugins

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestChangeEvents (plugin API 18): an event whose type is a change is kept
// with its area, the Server it names and who made it; other events, and
// events of an older API, are not changes.
func TestChangeEvents(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	m.Host.ResolveServer = func(_ context.Context, id string) (string, error) {
		if id == "hostname:web1" {
			return "env-web1", nil
		}
		return "", nil
	}
	p := &Installed{ID: "dev.example.releases", Manifest: pluginkit.Manifest{ID: "dev.example.releases", Name: "Releases", API: 18, Events: []pluginkit.Event{
		{ID: "released", Label: "Released", Change: &pluginkit.EventChange{Area: "deployments"}}, {ID: "viewed", Label: "Viewed"}}}}
	if _, err := db.Exec(ctx, `INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES($1,'1.0.0','local','','','{}','','','','admin')`, p.ID); err != nil {
		t.Fatal(err)
	}
	var events []incoming
	if err := json.Unmarshal([]byte(`[
 {"type":"released","id":"r1","title":"Shop 4.2 released","actor":"release-bot","resource":{"identifier":"hostname:web1"},"data":{"token":"s3cret"}},
 {"type":"released","id":"r2","title":"Docs released"},
 {"type":"viewed","id":"v1","title":"Viewed","actor":"ada"},
 {"type":"released","id":"r3","title":"Too long","actor":"`+strings.Repeat("a", 121)+`"}]`), &events); err != nil {
		t.Fatal(err)
	}
	if n, problems := m.RecordEvents(ctx, p, "", "poll", events); n != 3 || len(problems) != 1 || !strings.Contains(problems[0], "actor is up to 120") {
		t.Fatalf("recorded %d, %v", n, problems)
	}
	// The same release again is the same change.
	if n, _ := m.RecordEvents(ctx, p, "", "poll", events[:1]); n != 0 {
		t.Fatalf("recorded a repeated event %d times", n)
	}
	older := *p
	older.Manifest.API = 17
	if err := json.Unmarshal([]byte(`[{"type":"released","id":"r4","title":"Older","actor":"x"}]`), &events); err != nil {
		t.Fatal(err)
	}
	m.RecordEvents(ctx, &older, "", "poll", events)
	rows, err := db.Query(ctx, `SELECT dedupe||'|'||change_area||'|'||change_object||'|'||change_actor FROM plugin_events ORDER BY dedupe`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if s := strings.Join(got, " "); s != "r1|deployments|environment:env-web1|release-bot r2|deployments|| r4||| v1|||" {
		t.Fatalf("changes %s", s)
	}
}
