package firewall

// Regression tests from the FW8 security review: each tries to break one
// guard of the investigation, hunt and report paths.

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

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
