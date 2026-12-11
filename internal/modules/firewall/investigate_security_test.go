package firewall

// Regression tests from the FW8 security review: each tries to break one
// guard of the investigation, hunt and report paths.

import (
	"bytes"
	"encoding/csv"
	"testing"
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
