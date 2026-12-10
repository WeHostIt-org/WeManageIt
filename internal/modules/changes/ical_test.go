package changes

import (
	"bytes"
	"flag"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"

	"wemanageit/internal/maintenance"
)

var update = flag.Bool("update", false, "rewrite the golden .ics files")

// fixtureFeed is a fixed calendar with something of every kind, including
// text that may hold secrets, which must never reach the feed.
func fixtureFeed() (feed, Calendar, []Freeze) {
	now := time.Date(2026, 12, 9, 15, 4, 5, 0, time.UTC)
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	ptr := func(t time.Time) *time.Time { return &t }
	freezes := []Freeze{
		{ID: "11111111-1111-4111-8111-111111111111", Title: "Year end, payroll; and \\ backups", Description: "SECRET-freeze-description", Enabled: true, Mode: "block",
			Classes: []string{Deploys, Updates}, Version: 3, UpdatedAt: at(1, 9),
			Schedule: maintenance.Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "Europe/Amsterdam", Weekdays: []int{5}, StartTime: "18:00", EndTime: "08:00"}},
		{ID: "22222222-2222-4222-8222-222222222222", Title: "Holiday", Enabled: true, Mode: "approval", Version: 1, UpdatedAt: at(2, 9),
			Schedule: maintenance.Schedule{Strategy: "single", Active: true, Timezone: "UTC", Starts: ptr(at(24, 0)), Ends: ptr(at(27, 0))}},
		{ID: "33333333-3333-4333-8333-333333333333", Title: "Off", Enabled: false, Mode: "warn",
			Schedule: maintenance.Schedule{Strategy: "manual", Active: true}},
	}
	cal := Calendar{
		Planned: []Planned{
			{ID: "schedule:aaaa:2026-12-10T02:00:00Z", Source: "schedule", Class: Automation, Label: "Schedule SECRET-label · db", At: at(10, 2), Automatic: true, Link: "#schedules/aaaa"},
			{ID: "automation:bbbb", Source: "automation", Class: Deploys, Label: "GitOps automation · shop: SECRET-commit-message", At: at(11, 6), Automatic: true, Link: "#gitops/automation", Conflict: "wait"},
		},
		Bands: []Band{{ID: "packages:Nightly SECRET-window:1765328400", Source: "packages", Title: "Nightly SECRET-window", From: at(10, 1), To: at(10, 4), Link: "#hosts/updates"}},
		Requests: []ChangeRequest{{ID: "44444444-4444-4444-8444-444444444444", Number: 7, Class: Deploys, Label: "Deploy SECRET-request-label", Reason: "SECRET-request-reason",
			State: "approved", CreatedAt: at(8, 10), PassUntil: ptr(at(8, 11)), ResolvedAt: ptr(at(8, 10).Add(5 * time.Minute))}},
		Overrides: []Override{{ID: "55555555-5555-4555-8555-555555555555", Number: 3, FreezeIDs: []string{"11111111-1111-4111-8111-111111111111"}, Reason: "Payments down, password=SECRET-override-reason",
			StartsAt: at(4, 20), EndsAt: at(4, 21), RevokedAt: ptr(at(4, 20).Add(30 * time.Minute))}},
	}
	f := feed{Base: "https://wmi.example.test", From: now.Add(-feedBack), To: now.Add(feedAhead), Now: now}
	f.To = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) // keep the golden file short
	return f, cal, freezes
}

func TestFeedGolden(t *testing.T) {
	f, cal, freezes := fixtureFeed()
	got := f.render(cal, freezes)
	path := filepath.Join("testdata", "feed.golden.ics")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("feed differs from %s (run with -update after checking it):\n%s", path, got)
	}
	// The same calendar renders the same bytes, so the ETag holds.
	if !bytes.Equal(got, f.render(cal, freezes)) {
		t.Fatal("rendering is not stable")
	}
}

func TestFeedHasNoSecrets(t *testing.T) {
	f, cal, freezes := fixtureFeed()
	out := string(f.render(cal, freezes))
	if strings.Contains(out, "SECRET") {
		i := strings.Index(out, "SECRET")
		t.Fatalf("free text reached the feed: %q", out[max(0, i-80):min(len(out), i+40)])
	}
	if !strings.Contains(out, "CHG-7") || !strings.Contains(out, "OVR-3") || !strings.Contains(out, "https://wmi.example.test/#Change%20calendar?tab=overrides") {
		t.Fatalf("feed lacks references or links:\n%s", out)
	}
}

// TestFeedRoundTrip parses the feed with an iCalendar library and checks
// what calendar apps rely on.
func TestFeedRoundTrip(t *testing.T) {
	f, cal, freezes := fixtureFeed()
	parsed, err := ical.NewDecoder(bytes.NewReader(f.render(cal, freezes))).Decode()
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := parsed.Props.Text("X-WR-CALNAME"); name != "WeManageIt Change Calendar" {
		t.Fatalf("calendar name %q", name)
	}
	if p := parsed.Props.Get("REFRESH-INTERVAL"); p == nil || p.Value != feedRefresh {
		t.Fatalf("refresh %+v", p)
	}
	uids := map[string]bool{}
	titles := []string{}
	for _, ev := range parsed.Events() {
		id, err := ev.Props.Text(ical.PropUID)
		if err != nil || id == "" || uids[id] {
			t.Fatalf("UID %q %v", id, err)
		}
		uids[id] = true
		for _, p := range []string{ical.PropDateTimeStamp, ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropSequence, ical.PropSummary} {
			if ev.Props.Get(p) == nil {
				t.Fatalf("%s lacks %s", id, p)
			}
		}
		start, err := ev.DateTimeStart(time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		end, err := ev.DateTimeEnd(time.UTC)
		if err != nil || !end.After(start) {
			t.Fatalf("%s ends %v before it starts %v (%v)", id, end, start, err)
		}
		s, _ := ev.Props.Text(ical.PropSummary)
		titles = append(titles, s)
	}
	// Seven Fridays of the weekly freeze from 9 November to 31 December
	// (the first starts 13 November), one holiday, two planned changes, a
	// window, a request and an override.
	if len(uids) != 13 {
		t.Fatalf("%d events: %v", len(uids), titles)
	}
	// Escaped text comes back as written.
	if !contains(titles, "Change freeze: Year end, payroll; and \\ backups (Block)") {
		t.Fatalf("titles %q", titles)
	}
	// The holiday is whole days: an all-day event.
	for _, ev := range parsed.Events() {
		if s, _ := ev.Props.Text(ical.PropSummary); strings.HasPrefix(s, "Change freeze: Holiday") {
			if p := ev.Props.Get(ical.PropDateTimeStart); p.ValueType() != ical.ValueDate || p.Value != "20261224" {
				t.Fatalf("holiday start %+v", p)
			}
		}
	}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// TestFeedDST keeps a freeze at its local time across a daylight saving
// change: 09:00 in Toronto is 13:00 UTC before 1 November 2026 and 14:00
// after it.
func TestFeedDST(t *testing.T) {
	fr := Freeze{ID: "66666666-6666-4666-8666-666666666666", Title: "Weekend", Enabled: true, Mode: "block",
		Schedule: maintenance.Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "America/Toronto", Weekdays: []int{6}, StartTime: "09:00", EndTime: "10:00"}}
	f := feed{Kinds: []string{KindFreezes}, From: time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC), Now: time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)}
	out := string(f.render(Calendar{}, []Freeze{fr}))
	for _, want := range []string{"DTSTART:20261024T130000Z", "DTSTART:20261031T130000Z", "DTSTART:20261107T140000Z", "DTEND:20261107T150000Z"} {
		if !strings.Contains(out, want) {
			t.Fatalf("lacks %s:\n%s", want, out)
		}
	}
}

// TestFeedRecurringStable gives each occurrence of a recurring freeze its
// own UID, the same whatever window the feed is read for.
func TestFeedRecurringStable(t *testing.T) {
	fr := Freeze{ID: "77777777-7777-4777-8777-777777777777", Title: "Nightly", Enabled: true, Mode: "warn",
		Schedule: maintenance.Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "UTC", Weekdays: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "23:00", EndTime: "01:00"}}
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := feed{Kinds: []string{KindFreezes}, From: from, To: from.AddDate(0, 0, 7), Now: from}.events(Calendar{}, []Freeze{fr})
	b := feed{Kinds: []string{KindFreezes}, From: from.AddDate(0, 0, 3), To: from.AddDate(0, 0, 10), Now: from}.events(Calendar{}, []Freeze{fr})
	if len(a) < 7 {
		t.Fatalf("%d occurrences", len(a))
	}
	byStart := map[time.Time]string{}
	for _, e := range a {
		if byStart[e.start] != "" {
			t.Fatalf("two events start at %v", e.start)
		}
		byStart[e.start] = e.uid
	}
	same := 0
	for _, e := range b {
		if id, ok := byStart[e.start]; ok {
			same++
			if id != e.uid {
				t.Fatalf("occurrence at %v changed UID", e.start)
			}
		}
	}
	if same < 3 {
		t.Fatalf("only %d occurrences in both windows", same)
	}
}

func TestFold(t *testing.T) {
	long := "SUMMARY:" + strings.Repeat("é", 60) + strings.Repeat("x", 50)
	out := fold(long)
	if !strings.HasSuffix(out, "\r\n") {
		t.Fatal("no CRLF")
	}
	for _, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
		if len(l) > 75 || !utf8.ValidString(l) {
			t.Fatalf("line of %d octets: %q", len(l), l)
		}
	}
	if strings.ReplaceAll(strings.TrimSuffix(out, "\r\n"), "\r\n ", "") != long {
		t.Fatal("unfolding does not give the line back")
	}
	if got := text("a,b;c\\d\r\ne"); got != `a\,b\;c\\d\ne` {
		t.Fatalf("escaped %q", got)
	}
}

func TestFeedQuery(t *testing.T) {
	q, err := parseFeedQuery(url.Values{"kinds": {"Freezes, planned"}, "classes": {"deploys"}, "servers": {"A"}})
	if err != nil || len(q.kinds) != 2 || q.filter.classes[0] != "deploys" || q.filter.servers[0] != "a" {
		t.Fatalf("%+v %v", q, err)
	}
	if _, err = parseFeedQuery(url.Values{"kinds": {"secrets"}}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err = parseFeedQuery(url.Values{"classes": {"nope"}}); err == nil {
		t.Fatal("unknown class accepted")
	}
	f := filter{classes: []string{Restores}}
	if f.scoped([]string{Deploys}, Scope{Everything: true}) || !f.scoped(nil, Scope{Everything: true}) {
		t.Fatal("class filter")
	}
	f = filter{servers: []string{"s1"}}
	if f.scoped(nil, Scope{Servers: []string{"s2"}}) || !f.scoped(nil, Scope{Servers: []string{"s1"}}) || !f.scoped(nil, Scope{Tags: []string{"web"}}) {
		t.Fatal("scope filter")
	}
}

func TestFeedLimiter(t *testing.T) {
	var l feedLimiter
	now := time.Now()
	for i := 0; i < feedBurst; i++ {
		if ok, _ := l.allow("t", now); !ok {
			t.Fatalf("read %d refused", i)
		}
	}
	if ok, wait := l.allow("t", now.Add(time.Minute)); ok || wait <= 0 {
		t.Fatal("over the limit")
	}
	if ok, _ := l.allow("other", now); !ok {
		t.Fatal("limits are per token")
	}
	if ok, _ := l.allow("t", now.Add(feedPeriod)); !ok {
		t.Fatal("the next period")
	}
}
