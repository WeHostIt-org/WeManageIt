package firewall

// Regression tests from the FW8 security review: each tries to break one
// guard of the investigation, hunt and report paths.

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// u builds a string from code points, so the test file holds no invisible
// characters.
func u(points ...rune) string { return string(points) }

// TestCSVSafeTricks guards cells a spreadsheet would still read as a
// formula after skipping what comes first.
func TestCSVSafeTricks(t *testing.T) {
	const nbsp, ideoSpace, zwsp, bom, emSpace = 0x00A0, 0x3000, 0x200B, 0xFEFF, 0x2003
	const fwEq, fwPlus, fwMinus, fwAt, smallEq = 0xFF1D, 0xFF0B, 0xFF0D, 0xFF20, 0xFE66
	for _, in := range []string{
		"=1+1", "+1", "-1", "@SUM(A1)", "\t=1", "\r=1", "\n=1",
		" =1", "   +cmd", u(nbsp) + "=1", u(ideoSpace) + "=1", u(zwsp) + "=1", u(bom) + "=1",
		u(fwEq) + "1+1", u(fwPlus) + "1", u(fwMinus) + "1", u(fwAt) + "SUM(A1)", u(smallEq) + "1", "|cmd",
		" " + u(nbsp, emSpace, fwEq) + "HYPERLINK(1)",
	} {
		if got := csvSafe(in); got != "'"+in {
			t.Errorf("%q not guarded: %q", in, got)
		}
	}
	for _, in := range []string{"", "web-1", "203.0.113.7", "a=b", " plain", "GET"} {
		if got := csvSafe(in); got != in {
			t.Errorf("%q changed to %q", in, got)
		}
	}
	// Every cell of an export goes through it.
	body := eventsCSV([]Event{{Source: "host_fw", Action: "block", Rule: u(nbsp) + "=cmd", Host: u(fwEq) + "x", Path: " -2", UserAgent: "@x"}})
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rows[1] {
		if c != "" && csvSafe(c) != c && c[0] != '\'' {
			t.Errorf("cell %q left unguarded", c)
		}
	}
	rep := Report{Title: u(nbsp) + "=t", Tables: []ReportTable{{Name: "x", Columns: []string{"A"}, Rows: [][]string{{u(fwPlus) + "1"}}}}}
	if b := rep.CSV(); !bytes.Contains(b, []byte("'"+u(nbsp)+"=t")) || !bytes.Contains(b, []byte("'"+u(fwPlus)+"1")) {
		t.Errorf("report CSV not guarded: %q", b)
	}
}

// TestExportCaps stops an export at its byte cap, keeps it well formed
// and serves it as an attachment browsers may not sniff.
func TestExportCaps(t *testing.T) {
	list := make([]Event, 100)
	for i := range list {
		list[i] = Event{Source: "traefik", Action: "allow", UserAgent: strings.Repeat("a", 200), Path: "/" + strings.Repeat("p", 199)}
	}
	body, kept := eventsCSVCapped(list, 4096)
	if len(body) > 4096 || kept == 0 || kept >= 100 {
		t.Fatalf("csv %d bytes, %d rows", len(body), kept)
	}
	if rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll(); err != nil || len(rows) != kept+1 {
		t.Fatalf("csv rows %d err %v", len(rows), err)
	}
	body, kept = eventsJSON(list, 4096)
	var back []Event
	if len(body) > 4096 || kept == 0 || kept >= 100 || json.Unmarshal(body, &back) != nil || len(back) != kept {
		t.Fatalf("json %d bytes, %d kept, %d parsed", len(body), kept, len(back))
	}
	f := newFixture(t)
	if _, err := f.m.Ingest(f.ctx, "host_fw", []Event{{At: f.now, Action: "block", SrcIP: "192.0.2.99", EnvironmentID: f.env}}); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"csv", "json"} {
		req := httptest.NewRequest("GET", "/api/firewall/hunt?format="+format, nil)
		req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: "u1", Username: "kim", Role: "admin"}))
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") ||
			!strings.Contains(w.Body.String(), "192.0.2.99") {
			t.Fatalf("%s export %d %v %s", format, w.Code, w.Header(), w.Body.String())
		}
	}
}

// TestReverseDNSPublicOnly never asks Core's resolver about addresses
// whose reverse zones are private or local, caps everyone's lookups
// together, keeps only clean names and gives up at its timeout.
func TestReverseDNSPublicOnly(t *testing.T) {
	f := newFixture(t)
	asked := []string{}
	f.m.LookupAddr = func(ctx context.Context, addr string) ([]string, error) {
		asked = append(asked, addr)
		if addr == "198.51.100.9" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []string{"<b>x</b>.example.", strings.Repeat("a", 300) + ".example.", "ok.example.net."}, nil
	}
	f.m.HasRight = func(_ context.Context, _, right string) bool { return right == InvestigateRight }
	s, _ := f.m.Settings(f.ctx)
	s.ReverseDNS = true
	saveSettings(t, f, s)
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "viewer"}
	for _, a := range []string{"10.1.2.3", "192.168.1.1", "172.16.5.4", "127.0.0.1", "169.254.1.1", "100.64.1.1", "0.0.0.0", "224.0.0.1",
		"255.255.255.255", "::1", "fe80::1", "fd00::1", "::ffff:10.0.0.1", "64:ff9b::a00:1", "2002:a00:1::1", "fec0::1", "198.18.0.1"} {
		if code, _ := f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", map[string]string{"address": a}); code != 400 {
			t.Errorf("%s answered %d", a, code)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("asked the resolver about %v", asked)
	}
	code, body := f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", map[string]string{"address": "203.0.113.5"})
	var r ReverseDNS
	json.Unmarshal(body, &r)
	if code != 200 || len(r.Names) != 1 || r.Names[0] != "ok.example.net" {
		t.Fatalf("names %d %s", code, body)
	}
	start := time.Now()
	code, body = f.as(kim, "POST", "/api/firewall/investigate/address/reverse-dns", map[string]string{"address": "198.51.100.9"})
	if code != 200 || time.Since(start) > rdnsTimeout+2*time.Second || !strings.Contains(string(body), "No reverse DNS name") {
		t.Fatalf("timeout %d after %v: %s", code, time.Since(start), body)
	}
	// The address page offers the lookup only for public addresses.
	_, body = f.as(kim, "GET", "/api/firewall/investigate/address?address=10.1.2.3", nil)
	var v AddressInvestigation
	json.Unmarshal(body, &v)
	if v.CanRDNS {
		t.Fatal("offers a lookup of a private address")
	}
	// Everyone together stays under the global cap.
	f.m.rdnsUsed = nil
	allowed := 0
	for i := 0; i < rdnsAllRatePerHour+50; i++ {
		if f.m.rdnsAllowed(fmt.Sprintf("user-%d", i%40)) {
			allowed++
		}
	}
	if allowed != rdnsAllRatePerHour {
		t.Fatalf("allowed %d lookups an hour in all", allowed)
	}
}

// TestNotesRedactAndNeedTheRight masks credentials pasted into a note,
// shows notes only to holders of the right, and keeps a note's text as
// text.
func TestNotesRedactAndNeedTheRight(t *testing.T) {
	f := newFixture(t)
	f.m.HasRight = func(_ context.Context, id, right string) bool { return right == InvestigateRight && id != "nobody" }
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "viewer"}
	text := "Login with password=hunter2secret and header Bearer abcdefghijklmnop1234 <script>x</script>"
	code, body := f.as(kim, "POST", "/api/firewall/investigate/notes", NoteInput{Address: "203.0.113.8", Text: text})
	var n IPNote
	json.Unmarshal(body, &n)
	if code != 201 || strings.Contains(n.Text, "hunter2secret") || strings.Contains(n.Text, "abcdefghijklmnop1234") || !strings.Contains(n.Text, "[redacted]") {
		t.Fatalf("note %d %q", code, n.Text)
	}
	if !strings.Contains(n.Text, "<script>x</script>") {
		t.Fatalf("note text is changed beyond redaction: %q", n.Text)
	}
	// Someone without the right sees no notes on the page.
	nobody := platform.User{ID: "nobody", Username: "nobody", Role: "viewer"}
	_, body = f.as(nobody, "GET", "/api/firewall/investigate/address?address=203.0.113.8", nil)
	var v AddressInvestigation
	json.Unmarshal(body, &v)
	if len(v.Notes) != 0 || v.CanNote || strings.Contains(string(body), "Login with") {
		t.Fatalf("notes shown without the right: %s", body)
	}
	if code, _ := f.as(nobody, "POST", "/api/firewall/investigate/notes", NoteInput{Address: "203.0.113.8", Text: "x"}); code != 403 {
		t.Fatalf("note written without the right: %d", code)
	}
}

// TestScheduledReportsUseCurrentAccess builds each run with the owner's
// access at the time it runs, skips owners who lost the right, keeps a run
// readable only while its owner may still read what it covers, and keeps
// addresses out of notices.
func TestScheduledReportsUseCurrentAccess(t *testing.T) {
	f := newFixture(t)
	seedInvestigation(t, f)
	if err := f.m.rollup(f.ctx); err != nil {
		t.Fatal(err)
	}
	kim := platform.User{ID: platform.ID(), Username: "kim", Role: "admin"}
	holds := true
	f.m.HasRight = func(_ context.Context, id, right string) bool {
		return right == InvestigateRight && id == kim.ID && holds
	}
	f.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) { return kim, id == kim.ID }
	var notices []ReportNotice
	f.m.Notify = func(_ context.Context, n ReportNotice) { notices = append(notices, n) }
	code, body := f.as(kim, "POST", "/api/firewall/reports/schedules", ScheduleInput{Name: "Daily 203.0.113.77 watch", Kind: "attacks", Cadence: "daily", Enabled: true})
	var s Schedule
	json.Unmarshal(body, &s)
	if code != 201 {
		t.Fatalf("schedule %d %s", code, body)
	}
	runNow := func() (int, ReportRun) {
		code, body := f.as(platform.User{ID: platform.ID(), Username: "root", Role: "admin"}, "POST", "/api/firewall/reports/schedules/"+s.ID+"/run", nil)
		var r ReportRun
		json.Unmarshal(body, &r)
		return code, r
	}
	// Built while kim is an administrator: it covers every Server.
	code, wide := runNow()
	if code != 200 {
		t.Fatalf("run as admin %d", code)
	}
	// Kim becomes a viewer of web-1 only: the next run holds web-1 alone.
	kim.Role = "viewer"
	onlyWeb(f)
	code, narrow := runNow()
	if code != 200 {
		t.Fatalf("run as viewer %d", code)
	}
	_, body = f.as(kim, "GET", "/api/firewall/reports/runs/"+narrow.ID+"?format=csv", nil)
	if strings.Contains(string(body), "secret-db-rule") || strings.Contains(string(body), "db-1") || !strings.Contains(string(body), "203.0.113.77") {
		t.Fatalf("narrow run holds another Server or is empty: %s", body)
	}
	// The wide run is no longer kim's to read.
	if code, _ := f.as(kim, "GET", "/api/firewall/reports/runs/"+wide.ID, nil); code != 403 {
		t.Fatalf("viewer reads an all-Servers run: %d", code)
	}
	// Someone else cannot read either run by its ID.
	lee := platform.User{ID: platform.ID(), Username: "lee", Role: "viewer"}
	for _, id := range []string{wide.ID, narrow.ID} {
		if code, _ := f.as(lee, "GET", "/api/firewall/reports/runs/"+id, nil); code != 404 {
			t.Fatalf("lee reads kim's run: %d", code)
		}
	}
	// Kim loses web-1: the narrow run goes too.
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	if code, _ := f.as(kim, "GET", "/api/firewall/reports/runs/"+narrow.ID, nil); code != 403 {
		t.Fatalf("run readable after losing its Server: %d", code)
	}
	// Kim loses the right: due runs are skipped.
	holds = false
	f.advance(2 * 24 * time.Hour)
	before := len(notices)
	f.m.runDueSchedules(f.ctx)
	var state string
	f.m.DB.QueryRow(f.ctx, `SELECT last_state FROM fw_report_schedules WHERE id=$1`, s.ID).Scan(&state)
	if state != "skipped" || len(notices) != before {
		t.Fatalf("ran without the right: state %q, notices %d", state, len(notices)-before)
	}
	for _, n := range notices {
		raw, _ := json.Marshal(n)
		if strings.Contains(string(raw), "203.0.113") {
			t.Fatalf("notice carries an address: %s", raw)
		}
	}
	if got := withoutAddresses("Hunt: 203.0.113.0/24 and 2001:db8::1 at 12:00"); got != "Hunt: an address and an address at 12:00" {
		t.Fatalf("withoutAddresses %q", got)
	}
}

// TestHuntLimits holds each person to two hunts at once and everyone to
// eight, gives the place back when a hunt ends, keeps user text out of
// the SQL and bounds the period.
func TestHuntLimits(t *testing.T) {
	f := newFixture(t)
	var releases []func()
	for i := 0; i < huntsPerPersonNow; i++ {
		r, ok := f.m.huntSlot("kim")
		if !ok {
			t.Fatalf("slot %d refused", i)
		}
		releases = append(releases, r)
	}
	if _, ok := f.m.huntSlot("kim"); ok {
		t.Fatal("a third hunt for one person")
	}
	kim := platform.User{ID: "kim", Username: "kim", Role: "admin"}
	if code, _ := f.as(kim, "GET", "/api/firewall/hunt", nil); code != 429 {
		t.Fatalf("busy hunt answered %d", code)
	}
	for i := 0; i < huntsNow-huntsPerPersonNow; i++ {
		r, ok := f.m.huntSlot(fmt.Sprint("p", i))
		if !ok {
			t.Fatalf("global slot %d refused", i)
		}
		releases = append(releases, r)
	}
	if _, ok := f.m.huntSlot("lee"); ok {
		t.Fatal("a hunt over the global limit")
	}
	for _, r := range releases {
		r()
	}
	if f.m.huntTotal != 0 || len(f.m.huntRunning) != 0 {
		t.Fatalf("places not given back: %d %v", f.m.huntTotal, f.m.huntRunning)
	}
	// Text that would be SQL is only ever a parameter.
	for _, q := range []string{"rule=%27%29%20OR%201%3D1--", "text=%27%3B%20DROP%20TABLE%20sec_events%3B--", "rule=%25"} {
		if code, body := f.as(kim, "GET", "/api/firewall/hunt?"+q, nil); code != 200 || !strings.Contains(string(body), `"events":[]`) {
			t.Fatalf("%s answered %d %s", q, code, body)
		}
	}
	if code, _ := f.as(kim, "GET", "/api/firewall/hunt?hours=8760", nil); code != 400 {
		t.Fatalf("a year-long hunt answered %d", code)
	}
}

// TestReportHTMLIsInert serves the HTML report as a sandboxed attachment
// that browsers may not sniff, with every value escaped.
func TestReportHTMLIsInert(t *testing.T) {
	f := newFixture(t)
	if _, err := f.m.Ingest(f.ctx, "host_fw", []Event{{At: f.now, Action: "block", SrcIP: "192.0.2.99", Port: 99,
		Rule: `"><img src=x onerror=alert(1)><script>alert(2)</script>`, EnvironmentID: f.env}}); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"html", "csv", "pdf", "json"} {
		req := httptest.NewRequest("GET", "/api/firewall/reports/attacks?days=1&format="+format, nil)
		req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: "u1", Username: "kim", Role: "admin"}))
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		h := w.Header()
		if w.Code != 200 || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") ||
			!strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Fatalf("%s headers %d %v", format, w.Code, h)
		}
		if format != "json" && !strings.HasPrefix(h.Get("Content-Disposition"), `attachment; filename="firewall-attacks-`) {
			t.Fatalf("%s is not an attachment: %q", format, h.Get("Content-Disposition"))
		}
		if format == "html" && (strings.Contains(w.Body.String(), "<script>") || strings.Contains(w.Body.String(), "<img")) {
			t.Fatalf("HTML report runs markup: %s", w.Body.String())
		}
	}
	for in, want := range map[string]string{`a"; x=y`: "axy", "../../etc": "etc", "": "firewall-report", "firewall-hunt-20261210": "firewall-hunt-20261210"} {
		if got := safeFileName(in); got != want {
			t.Errorf("safeFileName(%q) = %q, want %q", in, got, want)
		}
	}
}
