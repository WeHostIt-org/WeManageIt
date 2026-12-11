package promqltest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorpus runs every case and fails on a wrong answer: a query the
// engine answers must be answered right; one it cannot must be refused by
// name.
func TestCorpus(t *testing.T) {
	cases, err := RunAll()
	if err != nil {
		t.Fatal(err)
	}
	all, _ := Summary(cases)
	t.Logf("%d cases: %d passed, %d failed, %d refused", all.Total, all.Pass, all.Fail, all.Refused)
	if all.Total < 150 {
		t.Fatalf("the corpus shrank to %d cases", all.Total)
	}
	for _, c := range cases {
		if c.Outcome == Fail {
			t.Errorf("%s:%d %s: %s", c.File, c.Line, c.Expr, c.Detail)
		}
	}
}

// TestReportIsCurrent keeps docs/PROMQL-CONFORMANCE.md in step with the
// engine; regenerate it with go run ./cmd/promqlconformance.
func TestReportIsCurrent(t *testing.T) {
	cases, err := RunAll()
	if err != nil {
		t.Fatal(err)
	}
	want := Markdown(cases)
	got, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "PROMQL-CONFORMANCE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatal("docs/PROMQL-CONFORMANCE.md is out of date; run go run ./cmd/promqlconformance -out docs/PROMQL-CONFORMANCE.md")
	}
}

func TestValuesNotation(t *testing.T) {
	vals, err := parseValues("0+10x2 _ stale 1x1 -1-1x1 _x2 NaN")
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 12 {
		t.Fatalf("got %d values", len(vals))
	}
	if *vals[2] != 20 || vals[3] != nil || *vals[5] != 1 || *vals[8] != -2 || vals[9] != nil {
		t.Fatalf("unexpected values")
	}
}

func TestFeatures(t *testing.T) {
	f := Features(`sum by (job) (rate(x{a="rate(b)"}[5m])) and on(job) y`)
	got := strings.Join(f, ",")
	if got != "sum,rate,vector matching,set operators" {
		t.Fatalf("features %s", got)
	}
}
