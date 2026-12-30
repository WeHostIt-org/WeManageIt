package firewall

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestTimeline puts an address's and a Server's records in one order, and
// shows only what the caller may read.
func TestTimeline(t *testing.T) {
	f := newFixture(t)
	other := seedInvestigation(t, f)
	onlyWeb(f)
	var asked LinkedQuery
	f.m.Linked = func(_ context.Context, _ platform.User, q LinkedQuery) (Linked, error) {
		asked = q
		return Linked{
			Cases:       []LinkedCase{{Number: 7, Title: "Scanner", Severity: "medium", Status: "open", CreatedAt: f.now.Add(-30 * time.Minute)}},
			Detections:  []LinkedDetection{{ID: 3, Rule: "Port scan", Severity: "high", EnvironmentID: f.env, Server: "web-1", Count: 4, LastAt: f.now.Add(-40 * time.Minute)}},
			FileChanges: []LinkedFileChange{{ID: 9, EnvironmentID: f.env, Server: "web-1", Path: "/etc/passwd", Change: "modified", DetectedAt: f.now.Add(-50 * 24 * time.Hour)}},
		}, nil
	}
	if code, _ := f.call("admin", "POST", "/api/firewall/investigate/notes", NoteInput{Address: "203.0.113.77", Text: "Known scanner"}); code != 201 {
		t.Fatal("note", code)
	}
	f.advance(time.Second)
	read := func(role, query string) (TimelineView, string) {
		t.Helper()
		code, body := f.call(role, "GET", "/api/firewall/investigate/timeline?"+query, nil)
		if code != 200 {
			t.Fatalf("%s %s: %d %s", role, query, code, body)
		}
		var v TimelineView
		json.Unmarshal(body, &v)
		for i := 1; i < len(v.Entries); i++ {
			if v.Entries[i].At.After(v.Entries[i-1].At) {
				t.Fatalf("not newest first: %+v", v.Entries)
			}
		}
		return v, string(body)
	}
	kinds := func(v TimelineView) string {
		var k []string
		for _, e := range v.Entries {
			k = append(k, e.Kind)
		}
		return strings.Join(k, " ")
	}
	v, _ := read("admin", "address=203.0.113.77")
	// Two events of web-1's firewall are one entry; db-1's, Pangolin's and
	// Cloudflare's are their own. The old file change is out of the period.
	if got := kinds(v); got != "note case detection event event event event" {
		t.Fatalf("admin: %s", got)
	}
	if asked.Address.String() != "203.0.113.77/32" || asked.EnvironmentID != "" {
		t.Fatalf("asked %+v", asked)
	}
	v, body := read("viewer", "address=203.0.113.77")
	if got := kinds(v); got != "case detection event event" || strings.Contains(body, "secret-db-rule") || strings.Contains(body, "Known scanner") || strings.Contains(body, "cloudflare") {
		t.Fatalf("viewer: %s %s", got, body)
	}
	var fw TimelineEntry
	for _, e := range v.Entries {
		if e.Source == "host_fw" {
			fw = e
		}
	}
	if fw.Count != 2 || fw.Detail != "22, 23" || fw.Server != "web-1" {
		t.Fatalf("grouped %+v", fw)
	}
	v, _ = read("viewer", "server="+f.env+"&kinds=event")
	if asked.EnvironmentID != "" || len(v.Entries) != 2 || v.Query != "web-1" {
		t.Fatalf("server %+v", v)
	}
	if v, _ = read("viewer", "address=203.0.113.77&before="+url.QueryEscape(f.now.Add(-35*time.Minute).Format(time.RFC3339Nano))); kinds(v) != "detection event event" {
		t.Fatalf("before: %s", kinds(v))
	}
	for query, want := range map[string]int{"server=" + other: 404, "server=nope": 404, "": 400, "address=10.0.0.0/8": 400, "address=203.0.113.77&server=" + f.env: 400, "address=203.0.113.77&kinds=x": 400, "address=203.0.113.77&before=x": 400} {
		if code, _ := f.call("viewer", "GET", "/api/firewall/investigate/timeline?"+query, nil); code != want {
			t.Errorf("%q answered %d, want %d", query, code, want)
		}
	}
	// The pages show the same links.
	_, raw := f.call("viewer", "GET", "/api/firewall/investigate/address?address=203.0.113.77", nil)
	var page AddressInvestigation
	json.Unmarshal(raw, &page)
	if len(page.Cases) != 1 || len(page.Detections) != 1 {
		t.Fatalf("address page %s", raw)
	}
	_, raw = f.call("viewer", "GET", "/api/environments/"+f.env+"/firewall/investigation", nil)
	var host HostInvestigation
	json.Unmarshal(raw, &host)
	if len(host.Cases) != 1 || len(host.Detections) != 1 || len(host.FileChanges) != 1 || host.Posture != nil {
		t.Fatalf("host page %s", raw)
	}
}

// TestTimelinePages reads more than a page without missing an entry.
func TestTimelinePages(t *testing.T) {
	f := newFixture(t)
	var events []Event
	for i := range 450 {
		// Different rules, three at each moment, so no two are one entry.
		events = append(events, Event{At: f.now.Add(-time.Duration(i/3) * time.Second), Action: "block", SrcIP: "203.0.113.77", Port: 22, Proto: "tcp", Rule: "r" + itoa0(i), EnvironmentID: f.env})
	}
	if _, err := f.m.Ingest(f.ctx, "host_fw", events); err != nil {
		t.Fatal(err)
	}
	f.advance(time.Second)
	seen, before := map[string]bool{}, ""
	for page := 0; ; page++ {
		_, body := f.call("admin", "GET", "/api/firewall/investigate/timeline?address=203.0.113.77"+before, nil)
		var v TimelineView
		json.Unmarshal(body, &v)
		for _, e := range v.Entries {
			seen[e.Title] = true
		}
		if !v.More {
			break
		}
		if page > 5 {
			t.Fatal("does not end")
		}
		before = "&before=" + url.QueryEscape(v.Before.Format(time.RFC3339Nano))
	}
	if len(seen) != 450 {
		t.Fatalf("saw %d of 450", len(seen))
	}
}
