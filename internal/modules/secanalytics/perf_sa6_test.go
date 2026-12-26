package secanalytics

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/secretscan"
)

// The secrets below are made up for the tests; none is a real credential.

// perfLogLines are n log lines, one in fifty with a secret.
func perfLogLines(n int) []*Record {
	recs := make([]*Record, n)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range recs {
		body := fmt.Sprintf("GET /api/v1/items/%d 200 %dms from 203.0.113.%d user-agent=Mozilla/5.0 request_id=%08x", i%500, i%90, i%250, i)
		if i%50 == 0 {
			body += fmt.Sprintf(" DB_PASSWORD=Pw%06dSecret!", i)
		}
		recs[i] = &Record{Key: fmt.Sprint(i), At: base.Add(time.Duration(i) * time.Millisecond), Env: fmt.Sprint("env-", i%20),
			F: map[string]any{"body": body, "label.container": "api"}}
	}
	return recs
}

// TestSecretScanBudget: one scan's worth of log lines (50,000) is checked
// for secrets, with excerpts made, in 1 second.
func TestSecretScanBudget(t *testing.T) {
	recs := perfLogLines(secretRead)
	start := time.Now()
	found := scanLines(bytes.Repeat([]byte{1}, 32), recs, true, nil)
	budget(t, fmt.Sprintf("Scanning %d log lines (%d secrets)", len(recs), len(found)), time.Since(start), time.Second)
	if len(found) != secretRead/50 {
		t.Fatalf("found %d", len(found))
	}
}

// TestMaskAtIngestBudget: masking at ingest handles 4 MiB of log lines,
// the largest batch Observe takes, in 500 ms, a 1 MiB line in 100 ms, and it keeps
// every byte that is not a secret.
func TestMaskAtIngestBudget(t *testing.T) {
	line := strings.Repeat("plain words and numbers 12345 ", 140) // about 4 KiB
	lines := make([]string, (4<<20)/len(line))
	for i := range lines {
		lines[i] = line
		if i%100 == 0 {
			lines[i] = line + " token=ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789"
		}
	}
	with := func(m secretscan.Match, _ string) string { return secretscan.Marker(m.Kind, strings.Repeat("0", 24)) }
	start := time.Now()
	masked := 0
	for _, l := range lines {
		if _, n := secretscan.MaskWith(l, with); n > 0 {
			masked++
		}
	}
	budget(t, fmt.Sprintf("Masking %d lines (4 MiB, %d with secrets)", len(lines), masked), time.Since(start), 500*time.Millisecond)
	big := strings.Repeat("x", 1<<20) + " AKIAIOSFODNN7EXAMPLE"
	start = time.Now()
	out, n := secretscan.MaskWith(big, with)
	budget(t, "Masking one 1 MiB line", time.Since(start), 100*time.Millisecond)
	if n != 1 || !strings.HasPrefix(out, strings.Repeat("x", 1<<20)) || strings.Contains(out, "AKIA") {
		t.Fatalf("a long line was changed or not masked: %d", n)
	}
}

// TestMaskWorstCaseBudget: lines made to run every pattern (each holds
// every word a pattern looks for) still mask 4 MiB within 5 seconds.
func TestMaskWorstCaseBudget(t *testing.T) {
	line := strings.Repeat("https://u:p@h password secret token key credential bearer authorization mysql -p eyJ sk- wmi_ xox _live_ ghp_ aiza akia private key hooks.slack.com ", 30)
	n := (4 << 20) / len(line)
	with := func(m secretscan.Match, _ string) string { return "[redacted:" + m.Kind + "]" }
	start := time.Now()
	for range n {
		secretscan.MaskWith(line, with)
	}
	budget(t, fmt.Sprintf("Masking %d lines that run every pattern (4 MiB)", n), time.Since(start), 5*time.Second)
}

// TestHuntEvaluationBudget: a hunt's condition and three facets over its
// largest read (200,000 records) take 1.5 seconds.
func TestHuntEvaluationBudget(t *testing.T) {
	recs := perfRecords(huntRead)
	where, _, err := CompileText("events", `action in ("block", "auth_failed") and not srcIp in (10.0.0.0/8)`)
	if err != nil {
		t.Fatal(err)
	}
	facets := []string{"srcIp", "action", "port"}
	start := time.Now()
	counts := make([]map[string]int, len(facets))
	for i := range counts {
		counts[i] = map[string]int{}
	}
	matched := 0
	for _, r := range recs {
		if !where(r) {
			continue
		}
		matched++
		for i, name := range facets {
			counts[i][clip(r.text(name), 300)]++
		}
	}
	budget(t, fmt.Sprintf("Hunting over %d records (%d matched)", len(recs), matched), time.Since(start), 1500*time.Millisecond)
}
