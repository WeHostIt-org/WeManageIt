package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// seedInvestigation writes events on web-1 and on a second Server, db-1,
// that the test's viewer may not read.
func seedInvestigation(t *testing.T, f *fixture) (other string) {
	t.Helper()
	other = platform.ID()
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'db-1','agent://agent-2')`, other); err != nil {
		t.Fatal(err)
	}
	at := f.now.Add(-time.Hour)
	events := []Event{
		{At: at, Action: "block", SrcIP: "203.0.113.77", DstIP: "192.0.2.10", Port: 22, Proto: "tcp", Rule: "UFW BLOCK", EnvironmentID: f.env},
		{At: at.Add(time.Minute), Action: "block", SrcIP: "203.0.113.77", Port: 23, Proto: "tcp", Rule: "UFW BLOCK", EnvironmentID: f.env},
		{At: at.Add(2 * time.Minute), Action: "block", SrcIP: "203.0.113.77", Port: 5432, Proto: "tcp", Rule: "secret-db-rule", EnvironmentID: other},
		{At: at, Action: "block", SrcIP: "198.51.100.5", Port: 22, Proto: "tcp", Rule: "UFW BLOCK", EnvironmentID: f.env},
	}
	if _, err := f.m.Ingest(f.ctx, "host_fw", events); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Ingest(f.ctx, "pangolin", []Event{{At: at, Action: "denied", SrcIP: "203.0.113.77", EnvironmentID: f.env, Host: "app.example.com", Method: "GET", Path: "/wp-login.php?x=secret", Status: 403}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Ingest(f.ctx, "cloudflare", []Event{{At: at, Action: "block", SrcIP: "203.0.113.77", Host: "example.com", Path: "/admin", Status: 403}}); err != nil {
		t.Fatal(err)
	}
	return other
}

// onlyWeb lets the viewer read web-1 alone.
func onlyWeb(f *fixture) {
	f.m.CanRead = func(_ context.Context, _, _, env string) bool { return env == f.env }
}

// TestInvestigateAddress gathers an address's page from readable Servers
// only, hides Cloudflare and protection from non-administrators, and keeps
// notes clean, capped and truncated.
func TestInvestigateAddress(t *testing.T) {
	f := newFixture(t)
	seedInvestigation(t, f)
	onlyWeb(f)
	code, body := f.call("viewer", "GET", "/api/firewall/investigate/address?address=203.0.113.77", nil)
	if code != 200 {
		t.Fatalf("investigate %d %s", code, body)
	}
	var v AddressInvestigation
	json.Unmarshal(body, &v)
	if !v.Single || v.Events != 3 || len(v.Servers) != 1 || v.Servers[0].Server != "web-1" || v.Protected != nil || v.CanNote {
		t.Fatalf("viewer page %+v", v)
	}
	if strings.Contains(string(body), "secret-db-rule") || strings.Contains(string(body), "db-1") || strings.Contains(string(body), "/admin") {
		t.Fatalf("leaked another Server or Cloudflare: %s", body)
	}
	if len(v.Requests) != 1 || v.Requests[0].Path != "/wp-login.php" {
		t.Fatalf("requests %+v", v.Requests)
	}
	// Administrators see every Server, Cloudflare and protection.
	code, body = f.call("admin", "GET", "/api/firewall/investigate/address?address=203.0.113.77", nil)
	json.Unmarshal(body, &v)
	if code != 200 || v.Events != 5 || len(v.Servers) != 2 || v.Protected == nil || len(v.Requests) != 2 || !v.CanNote {
		t.Fatalf("admin page %d %+v", code, v)
	}
	// A range works; too wide a range and junk do not.
	code, body = f.call("viewer", "GET", "/api/firewall/investigate/address?address=203.0.113.0/24", nil)
	json.Unmarshal(body, &v)
	if code != 200 || v.Single || v.Events != 3 {
		t.Fatalf("range %d %+v", code, v)
	}
	for _, q := range []string{"10.0.0.0/8", "nope", ""} {
		if code, _ := f.call("viewer", "GET", "/api/firewall/investigate/address?address="+q, nil); code != 400 {
			t.Fatalf("%q answered %d", q, code)
		}
	}
	// Notes need the right; text is cleaned and capped.
	if code, _ := f.call("viewer", "POST", "/api/firewall/investigate/notes", NoteInput{Address: "203.0.113.77", Text: "x"}); code != 403 {
		t.Fatalf("note without right %d", code)
	}
	f.m.HasRight = func(_ context.Context, _, right string) bool { return right == InvestigateRight }
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "viewer"}
	long := "Scanner from 203.0.113.77\x1b[31m ‮" + strings.Repeat("a", 3000)
	code, body = f.as(kim, "POST", "/api/firewall/investigate/notes", NoteInput{Address: "203.0.113.77", Text: long})
	var n IPNote
	json.Unmarshal(body, &n)
	if code != 201 || len(n.Text) > noteMaxLen || strings.ContainsAny(n.Text, "\x1b‮") {
		t.Fatalf("note %d %q", code, n.Text)
	}
	if code, _ := f.as(kim, "POST", "/api/firewall/investigate/notes", NoteInput{Address: "203.0.113.77", Text: " \x00 "}); code != 400 {
		t.Fatalf("empty note %d", code)
	}
	// Someone else with the right may not archive it; the author may.
	if code, _ := f.call("viewer", "POST", "/api/firewall/investigate/notes/"+n.ID+"/archive", nil); code != 403 {
		t.Fatalf("archive by another %d", code)
	}
	// After the full-address days the note keeps only the network, and
	// addresses in its text too.
	f.advance(31 * 24 * time.Hour)
	s, _ := f.m.Settings(f.ctx)
	if err := f.m.truncateNotes(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	code, body = f.as(kim, "GET", "/api/firewall/investigate/address?address=203.0.113.77", nil)
	json.Unmarshal(body, &v)
	if code != 200 || len(v.Notes) != 1 || !v.Notes[0].Truncated || v.Notes[0].Address != "203.0.113.0/24" || strings.Contains(v.Notes[0].Text, "203.0.113.77") || !strings.Contains(v.Notes[0].Text, "203.0.113.0/24") || !v.Notes[0].Mine {
		t.Fatalf("truncated note %+v", v.Notes)
	}
	if code, _ := f.as(kim, "POST", "/api/firewall/investigate/notes/"+n.ID+"/archive", nil); code != 204 {
		t.Fatalf("archive by author %d", code)
	}
}

func TestRedactAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"from 203.0.113.77 and 2001:db8:1:2::5": "from 203.0.113.0/24 and 2001:db8:1::/48",
		"range 198.51.100.7/32 wide 10.1.2.3/8": "range 198.51.100.0/24 wide 10.0.0.0/8",
		"at 2026-12-01T12:00:00Z":               "at 2026-12-01T12:00:00Z",
		"version 1.2.3":                         "version 1.2.3",
	} {
		if got := redactAddresses(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// TestReverseDNS is off by default, needs the right, is rate-limited and
// never reaches a real resolver here.
func TestReverseDNS(t *testing.T) {
	f := newFixture(t)
	asked := 0
	f.m.LookupAddr = func(_ context.Context, addr string) ([]string, error) {
		asked++
		return []string{"scanner.example.net.", "bad name\x1b"}, nil
	}
	f.m.HasRight = func(_ context.Context, _, right string) bool { return right == InvestigateRight }
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "viewer"}
	in := map[string]string{"address": "203.0.113.77"}
	if code, _ := f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", in); code != 409 || asked != 0 {
		t.Fatalf("off by default %d asked %d", code, asked)
	}
	s, _ := f.m.Settings(f.ctx)
	s.ReverseDNS = true
	saveSettings(t, f, s)
	code, body := f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", in)
	var r ReverseDNS
	json.Unmarshal(body, &r)
	if code != 200 || len(r.Names) != 1 || r.Names[0] != "scanner.example.net" {
		t.Fatalf("lookup %d %s", code, body)
	}
	for i := 1; i < rdnsPerHour; i++ {
		f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", in)
	}
	if code, _ := f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", in); code != 429 {
		t.Fatalf("over the hourly cap %d", code)
	}
	f.m.HasRight = nil
	if code, _ := f.call("viewer", "POST", "/api/firewall/investigate/address/reverse-dns", in); code != 403 {
		t.Fatalf("without the right %d", code)
	}
}

func saveSettings(t *testing.T, f *fixture, s Settings) {
	t.Helper()
	code, body := f.call("admin", "PUT", "/api/firewall/settings", s)
	if code != 200 {
		t.Fatalf("settings %d %s", code, body)
	}
	f.m.forgetSettings()
}

// TestInvestigateHostAndPerson serves a Server's page only to readers of
// that Server, and a person's actions only to administrators.
func TestInvestigateHostAndPerson(t *testing.T) {
	f := newFixture(t)
	other := seedInvestigation(t, f)
	onlyWeb(f)
	code, body := f.call("viewer", "GET", "/api/environments/"+f.env+"/firewall/investigation", nil)
	var h HostInvestigation
	json.Unmarshal(body, &h)
	if code != 200 || h.Server != "web-1" || h.Events24h != 4 || h.Blocked24h != 4 || len(h.Attackers) != 2 || h.Attackers[0].Address != "203.0.113.77" {
		t.Fatalf("host %d %+v", code, h)
	}
	if code, _ := f.call("viewer", "GET", "/api/environments/"+other+"/firewall/investigation", nil); code != 404 {
		t.Fatalf("unreadable Server %d", code)
	}
	if code, _ := f.call("viewer", "GET", "/api/firewall/investigate/people?user=kim", nil); code != 403 {
		t.Fatalf("person page for a viewer %d", code)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO audit(actor,actor_id,action,resource,outcome) VALUES('kim','u1','firewall.note.add','n1','success'),('kim','u1','stack.deploy','s','success')`); err != nil {
		t.Fatal(err)
	}
	code, body = f.call("admin", "GET", "/api/firewall/investigate/people?user=kim", nil)
	var p PersonInvestigation
	json.Unmarshal(body, &p)
	if code != 200 || len(p.Actions) != 1 || p.Actions[0].Action != "firewall.note.add" {
		t.Fatalf("person %d %s", code, body)
	}
	// Top attackers follow the same scope.
	code, body = f.call("viewer", "GET", "/api/firewall/attackers?hours=24", nil)
	var list []Attacker
	json.Unmarshal(body, &list)
	if code != 200 || len(list) != 2 || list[0].Events != 3 {
		t.Fatalf("attackers %d %s", code, body)
	}
	if code, _ := f.call("viewer", "GET", "/api/firewall/attackers?hours=5", nil); code != 400 {
		t.Fatalf("odd hours %d", code)
	}
}

// TestHunts filters in the query, keeps facets to readable Servers,
// exports guarded CSV, and saves personal and shared hunts.
func TestHunts(t *testing.T) {
	f := newFixture(t)
	other := seedInvestigation(t, f)
	onlyWeb(f)
	code, body := f.call("viewer", "GET", "/api/firewall/hunt?sources=host_fw&address=203.0.113.0/24&hours=24", nil)
	var r HuntResult
	json.Unmarshal(body, &r)
	if code != 200 || len(r.Events) != 2 || r.Total != 2 || len(r.Facets.Servers) != 1 || r.Facets.Servers[0].Name != "web-1" {
		t.Fatalf("hunt %d %s", code, body)
	}
	code, body = f.call("viewer", "GET", "/api/firewall/hunt?text=WP-LOGIN&status=403", nil)
	json.Unmarshal(body, &r)
	if code != 200 || len(r.Events) != 1 || r.Events[0].Source != "pangolin" {
		t.Fatalf("text hunt %d %s", code, body)
	}
	code, _ = f.call("viewer", "GET", "/api/firewall/hunt?server="+other, nil)
	if code != 403 {
		t.Fatalf("unreadable server %d", code)
	}
	for _, q := range []string{"sources=nope", "hours=5", "port=70000", "status=42", "actions=DROP", "address=x"} {
		if code, _ := f.call("viewer", "GET", "/api/firewall/hunt?"+q, nil); code != 400 {
			t.Fatalf("%s answered %d", q, code)
		}
	}
	// Paging.
	code, body = f.call("viewer", "GET", "/api/firewall/hunt?limit=1", nil)
	json.Unmarshal(body, &r)
	if code != 200 || len(r.Events) != 1 || !r.More {
		t.Fatalf("page %d %+v", code, r)
	}
	code, body = f.call("viewer", "GET", fmt.Sprintf("/api/firewall/hunt?limit=10&before=%d", r.Events[0].ID), nil)
	json.Unmarshal(body, &r)
	if code != 200 || len(r.Events) != 3 {
		t.Fatalf("next page %d %+v", code, r)
	}
	// A cell that would be a formula is guarded.
	if _, err := f.m.Ingest(f.ctx, "host_fw", []Event{{At: f.now, Action: "block", SrcIP: "192.0.2.99", Rule: "=HYPERLINK(1)", EnvironmentID: f.env}}); err != nil {
		t.Fatal(err)
	}
	code, body = f.call("viewer", "GET", "/api/firewall/hunt?format=csv", nil)
	if code != 200 || !bytes.Contains(body, []byte("'=HYPERLINK")) || bytes.Contains(body, []byte(",=HYPERLINK")) || bytes.Contains(body, []byte("db-1")) {
		t.Fatalf("csv %d %s", code, body)
	}
	// Saved hunts: personal for anyone, shared with the right.
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "viewer"}
	lee := platform.User{ID: platform.ID(), Username: "lee", Role: "viewer"}
	in := HuntInput{Name: "SSH Scans", Query: HuntQuery{Sources: []string{"host_fw"}, Port: 22}}
	code, body = f.as(kim, "POST", "/api/firewall/hunts", in)
	var h Hunt
	json.Unmarshal(body, &h)
	if code != 201 || !h.Mine || h.Query.Hours != 24 {
		t.Fatalf("save %d %s", code, body)
	}
	in.Shared = true
	if code, _ := f.as(kim, "PUT", "/api/firewall/hunts/"+h.ID, HuntInput{Name: "SSH Scans", Query: in.Query, Shared: true, Version: h.Version}); code != 403 {
		t.Fatalf("share without right %d", code)
	}
	code, body = f.as(lee, "GET", "/api/firewall/hunts", nil)
	if code != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("lee sees kim's personal hunt %s", body)
	}
	f.m.HasRight = func(_ context.Context, _, right string) bool { return right == InvestigateRight }
	code, body = f.as(kim, "PUT", "/api/firewall/hunts/"+h.ID, HuntInput{Name: "SSH Scans", Query: in.Query, Shared: true, Version: h.Version})
	json.Unmarshal(body, &h)
	if code != 200 || !h.Shared {
		t.Fatalf("share %d %s", code, body)
	}
	code, body = f.as(lee, "GET", "/api/firewall/hunts", nil)
	var list []Hunt
	json.Unmarshal(body, &list)
	if code != 200 || len(list) != 1 || list[0].Mine {
		t.Fatalf("lee's list %d %s", code, body)
	}
	if code, _ := f.as(lee, "POST", "/api/firewall/hunts/"+h.ID+"/archive", nil); code != 403 {
		t.Fatalf("lee archives kim's hunt %d", code)
	}
	if code, _ := f.as(kim, "PUT", "/api/firewall/hunts/"+h.ID, HuntInput{Name: "x", Query: in.Query, Version: 1}); code != 409 {
		t.Fatalf("stale version %d", code)
	}
}

// TestReportsAndSchedules builds each kind in each format, runs a
// schedule as its owner, notifies with counts only and redacts kept runs.
func TestReportsAndSchedules(t *testing.T) {
	f := newFixture(t)
	seedInvestigation(t, f)
	if err := f.m.rollup(f.ctx); err != nil {
		t.Fatal(err)
	}
	onlyWeb(f)
	for _, kind := range []string{"attacks", "exposure", "bans"} {
		for _, format := range []string{"json", "csv", "pdf", "html"} {
			req := httptest.NewRequest("GET", "/api/firewall/reports/"+kind+"?days=7&format="+format, nil)
			req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: "u1", Username: "kim", Role: "viewer"}))
			w := httptest.NewRecorder()
			f.mux.ServeHTTP(w, req)
			if w.Code != 200 || w.Header().Get("X-WMI-Report-SHA256") == "" {
				t.Fatalf("%s %s: %d %s", kind, format, w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "secret-db-rule") {
				t.Fatalf("%s %s leaked another Server", kind, format)
			}
		}
	}
	code, body := f.call("viewer", "GET", "/api/firewall/reports/attacks?days=7", nil)
	var rep Report
	json.Unmarshal(body, &rep)
	if code != 200 || len(rep.Summary) < 2 || rep.Summary[0].Value != "4" {
		t.Fatalf("attacks %d %s", code, body)
	}
	if code, _ := f.call("viewer", "GET", "/api/firewall/reports/attacks?days=3", nil); code != 400 {
		t.Fatalf("odd days %d", code)
	}
	if code, _ := f.call("viewer", "GET", "/api/firewall/reports/nope", nil); code != 400 {
		t.Fatalf("odd kind %d", code)
	}
	// HTML escapes what sources wrote.
	if _, err := f.m.Ingest(f.ctx, "host_fw", []Event{{At: f.now, Action: "block", SrcIP: "192.0.2.99", Port: 99, Rule: "<script>alert(1)</script>", EnvironmentID: f.env}}); err != nil {
		t.Fatal(err)
	}
	_, body = f.call("viewer", "GET", "/api/firewall/reports/attacks?days=1&format=html", nil)
	if bytes.Contains(body, []byte("<script>alert")) {
		t.Fatal("HTML report does not escape")
	}
	// Schedules need the right; they run as the owner and notify counts.
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "viewer"}
	if code, _ := f.as(kim, "POST", "/api/firewall/reports/schedules", ScheduleInput{Name: "Weekly", Kind: "attacks", Cadence: "weekly", Enabled: true}); code != 403 {
		t.Fatalf("schedule without right %d", code)
	}
	f.m.HasRight = func(_ context.Context, _, right string) bool { return right == InvestigateRight }
	code, body = f.as(kim, "POST", "/api/firewall/reports/schedules", ScheduleInput{Name: "Weekly", Kind: "attacks", Cadence: "weekly", Enabled: true})
	var s Schedule
	json.Unmarshal(body, &s)
	if code != 201 || !s.NextAt.After(f.now) {
		t.Fatalf("schedule %d %s", code, body)
	}
	var notices []ReportNotice
	f.m.Notify = func(_ context.Context, n ReportNotice) { notices = append(notices, n) }
	active := true
	f.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) { return kim, active && id == kim.ID }
	f.advance(6 * 24 * time.Hour)
	f.m.runDueSchedules(f.ctx)
	if len(notices) != 1 || notices[0].OwnerID != kim.ID {
		t.Fatalf("notices %+v", notices)
	}
	raw, _ := json.Marshal(notices[0])
	if strings.Contains(string(raw), "203.0.113") {
		t.Fatalf("notice carries an address: %s", raw)
	}
	code, body = f.as(kim, "GET", "/api/firewall/reports", nil)
	var v ReportsView
	json.Unmarshal(body, &v)
	if code != 200 || len(v.Runs) != 1 || len(v.Schedules) != 1 || !v.Schedules[0].NextAt.After(f.now) || v.Schedules[0].LastState != "done" {
		t.Fatalf("reports view %d %s", code, body)
	}
	run := v.Runs[0].ID
	if code, _ := f.call("viewer", "GET", "/api/firewall/reports/runs/"+run, nil); code != 404 {
		t.Fatalf("someone else reads kim's run %d", code)
	}
	code, body = f.as(kim, "GET", "/api/firewall/reports/runs/"+run+"?format=csv", nil)
	if code != 200 || !bytes.Contains(body, []byte("203.0.113.77")) {
		t.Fatalf("kept run %d %s", code, body)
	}
	// After the full-address days kept runs hold networks only.
	f.advance(31 * 24 * time.Hour)
	st, _ := f.m.Settings(f.ctx)
	if err := f.m.truncateReportRuns(f.ctx, st); err != nil {
		t.Fatal(err)
	}
	_, body = f.as(kim, "GET", "/api/firewall/reports/runs/"+run, nil)
	if bytes.Contains(body, []byte("203.0.113.77")) || !bytes.Contains(body, []byte("203.0.113.0/24")) {
		t.Fatalf("kept run not redacted: %s", body)
	}
	// An inactive owner's schedule is skipped.
	active = false
	f.m.runDueSchedules(f.ctx)
	_, body = f.as(kim, "GET", "/api/firewall/reports", nil)
	json.Unmarshal(body, &v)
	if len(notices) != 1 || v.Schedules[0].LastState != "skipped" {
		t.Fatalf("inactive owner: notices %d state %q", len(notices), v.Schedules[0].LastState)
	}
}

// TestRollup counts events by hour, adds late events once and keeps the
// counts after the events go.
func TestRollup(t *testing.T) {
	f := newFixture(t)
	if _, err := f.m.Ingest(f.ctx, "host_fw", []Event{{At: f.now.Add(-30 * time.Minute), Action: "block", SrcIP: "203.0.113.1", EnvironmentID: f.env}}); err != nil {
		t.Fatal(err)
	}
	sum := func() (n int64) {
		f.m.DB.QueryRow(f.ctx, `SELECT COALESCE(sum(events),0) FROM sec_event_hours`).Scan(&n)
		return
	}
	for range 3 {
		if err := f.m.rollup(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if sum() != 1 {
		t.Fatalf("after repeated rollups %d", sum())
	}
	// A late event ten hours old is added once.
	if _, err := f.m.Ingest(f.ctx, "host_fw", []Event{{At: f.now.Add(-10 * time.Hour), Action: "block", SrcIP: "203.0.113.2", EnvironmentID: f.env}}); err != nil {
		t.Fatal(err)
	}
	f.m.rollup(f.ctx)
	f.m.rollup(f.ctx)
	if sum() != 2 {
		t.Fatalf("late event %d", sum())
	}
	// Events pruned; counts stay until SummaryDays.
	f.advance(100 * 24 * time.Hour)
	s, _ := f.m.Settings(f.ctx)
	f.m.rollup(f.ctx)
	f.m.prune(f.ctx, s)
	if sum() != 2 {
		t.Fatalf("after pruning events %d", sum())
	}
	f.advance(time.Duration(s.SummaryDays) * 24 * time.Hour)
	f.m.pruneSummaries(f.ctx, s)
	if sum() != 0 {
		t.Fatalf("after SummaryDays %d", sum())
	}
}

// TestIngestBudget is the load test: a day of a busy fleet's events at a
// realistic rate, then the views people open, each within a budget. The
// budgets are for this database on a shared machine, generous on purpose;
// under the race detector timings mean nothing, so only correctness is
// checked there.
func TestIngestBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("load test")
	}
	f := newFixture(t)
	s, _ := f.m.Settings(f.ctx)
	s.EventsPerMinute = 100000
	saveSettings(t, f, s)
	// 20 Servers; 50,000 events spread over 24 hours from 2,000 addresses.
	envs := []string{f.env}
	for i := 1; i < 20; i++ {
		id := platform.ID()
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, id, fmt.Sprintf("srv-%d", i)); err != nil {
			t.Fatal(err)
		}
		envs = append(envs, id)
	}
	const total, batch = 50000, 1000
	best := time.Duration(1 << 62)
	for b := 0; b < total/batch; b++ {
		list := make([]Event, batch)
		for i := range list {
			n := b*batch + i
			list[i] = Event{At: f.now.Add(-time.Duration(n%86400) * time.Second), Action: []string{"block", "allow", "ban"}[n%3], SrcIP: fmt.Sprintf("203.0.%d.%d", (n/250)%8, n%250+1),
				Port: []int{22, 80, 443, 3389}[n%4], Proto: "tcp", Rule: "rule-" + fmt.Sprint(n%7), EnvironmentID: envs[n%len(envs)]}
		}
		start := time.Now()
		if _, err := f.m.Ingest(f.ctx, "host_fw", list); err != nil {
			t.Fatal(err)
		}
		best = min(best, time.Since(start))
	}
	var n int64
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events`).Scan(&n)
	if n != total {
		t.Fatalf("stored %d of %d", n, total)
	}
	timed := func(name string, budget time.Duration, run func()) {
		t.Helper()
		took := time.Duration(1 << 62)
		for range 3 {
			start := time.Now()
			run()
			took = min(took, time.Since(start))
		}
		t.Logf("%s: %v (budget %v)", name, took, budget)
		if !raceEnabled && took > budget {
			t.Errorf("%s took %v, over its budget of %v", name, took, budget)
		}
	}
	t.Logf("ingest: best batch of %d in %v", batch, best)
	if !raceEnabled && best > 2*time.Second {
		t.Errorf("a batch of %d events took %v, over its budget of 2s", batch, best)
	}
	timed("rollup", 10*time.Second, func() {
		if err := f.m.rollup(f.ctx); err != nil {
			t.Fatal(err)
		}
	})
	timed("hunt", 2*time.Second, func() {
		if code, body := f.call("admin", "GET", "/api/firewall/hunt?sources=host_fw&port=22&hours=24", nil); code != 200 {
			t.Fatalf("hunt %d %s", code, body)
		}
	})
	timed("address page", 2*time.Second, func() {
		if code, body := f.call("admin", "GET", "/api/firewall/investigate/address?address=203.0.1.7", nil); code != 200 {
			t.Fatalf("address %d %s", code, body)
		}
	})
	timed("attacks report", 3*time.Second, func() {
		if code, body := f.call("admin", "GET", "/api/firewall/reports/attacks?days=7", nil); code != 200 {
			t.Fatalf("report %d %s", code, body)
		}
	})
	timed("top attackers", 2*time.Second, func() {
		if code, body := f.call("admin", "GET", "/api/firewall/attackers?hours=24", nil); code != 200 {
			t.Fatalf("attackers %d %s", code, body)
		}
	})
}
