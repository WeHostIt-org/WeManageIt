package secanalytics

import (
	"bytes"
	"strings"
	"testing"
)

// TestHuntSlotsPerPerson: one person holds at most two of the Core's hunt
// slots, so others can still hunt.
func TestHuntSlotsPerPerson(t *testing.T) {
	m := &Module{}
	r1, err := m.huntSlot("viewer-1")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := m.huntSlot("viewer-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.huntSlot("viewer-1"); err != errHuntMine {
		t.Fatalf("third hunt of one person: %v", err)
	}
	r3, err := m.huntSlot("viewer-2")
	if err != nil {
		t.Fatalf("another person: %v", err)
	}
	r4, err := m.huntSlot("viewer-3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.huntSlot("viewer-4"); err != errHuntBusy {
		t.Fatalf("past the Core's slots: %v", err)
	}
	r1()
	if _, err := m.huntSlot("viewer-4"); err != nil {
		t.Fatalf("a slot freed: %v", err)
	}
	r2()
	r3()
	r4()
}

// TestExportGuards: cells that a spreadsheet reads as a formula are quoted,
// even after spaces, and an export stops at its size.
func TestExportGuards(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "  =cmd": "'  =cmd", " @SUM(1)": "' @SUM(1)", "＝1": "'＝1", "\n=1": "'\n=1", "web-1": "web-1", "": ""} {
		if got := csvCell(in); got != want {
			t.Errorf("csvCell(%q) = %q", in, got)
		}
	}
	var b bytes.Buffer
	lw := &limitWriter{w: &b, left: 10}
	if _, err := lw.Write([]byte("12345")); err != nil {
		t.Fatal(err)
	}
	if lw.fits(6) || !lw.fits(5) {
		t.Fatal("fits")
	}
	if _, err := lw.Write([]byte("123456")); err == nil || b.Len() != 5 {
		t.Fatal("wrote past the limit")
	}
}

// TestDigestMarkdownEscapes: names in the digest cannot add links, images,
// HTML or table cells, and a sent digest is cut on a whole character.
func TestDigestMarkdownEscapes(t *testing.T) {
	d := SecurityDigest{Title: "Security Digest, Last 7 Days", Days: 7, Hits: DigestHits{BySeverity: []SeverityCount{}},
		TopRules: []DigestRule{{Name: "[Click](https://evil.example/x) ![i](http://evil.example/i.png) <img src=x> a|b **bold** `code`", Severity: "high", Hits: 3}}}
	md := d.Markdown()
	for _, bad := range []string{"](", "://", "<img", " a|b", "**bold", "`code`", "![i]"} {
		if strings.Contains(md, bad) {
			t.Fatalf("%q in the Markdown:\n%s", bad, md)
		}
	}
	long := strings.Repeat("é", maxDigestText)
	if c := clipBytes(long, maxDigestText); len(c) > maxDigestText || strings.ToValidUTF8(c, "?") != c {
		t.Fatal("cut inside a character")
	}
}
