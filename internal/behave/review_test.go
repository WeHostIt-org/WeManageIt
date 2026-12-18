package behave

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Review fixes (SA1b security review).

// One client flooding one detector cannot use up the findings limit: every
// detector keeps a fair share, and one subject has a quota of its own.
func TestReviewCapIsFair(t *testing.T) {
	var in Input
	// 600 hosts scanned from one source: 600 scanning findings about the
	// same subject.
	for h := range 600 {
		for p := 1; p <= 30; p++ {
			in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(p) * time.Second), Host: fmt.Sprintf("h%d", h), Src: "198.51.100.99", Dst: fmt.Sprintf("10.0.%d.%d", h/256, h%256), Port: p})
		}
	}
	// One real beacon after it, from another client.
	in.Flows = append(in.Flows, beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60)...)
	res := runAll(in, Baseline{})
	if len(findings(res, "beaconing")) != 1 {
		t.Fatalf("a flood of one detector blinded another: %d findings, %d beaconing", len(res.Findings), len(findings(res, "beaconing")))
	}
	if n := len(findings(res, "scanning")); n > DefaultLimits.MaxPerSubject {
		t.Fatalf("one subject made %d findings", n)
	}
	if !res.Truncated || len(res.Findings) > DefaultLimits.MaxFindings {
		t.Fatalf("limits: %d findings, truncated %v", len(res.Findings), res.Truncated)
	}
	// Many subjects past the overall limit: each detector keeps a share.
	in = Input{Flows: beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60)}
	for h := range 700 {
		for p := 1; p <= 30; p++ {
			in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(p) * time.Second), Host: "web-2", Src: fmt.Sprintf("198.51.%d.%d", h/256, h%256), Dst: "192.0.2.50", Port: p})
		}
	}
	res = runAll(in, Baseline{})
	if len(findings(res, "beaconing")) != 1 || len(res.Findings) != DefaultLimits.MaxFindings {
		t.Fatalf("fair share: %d findings, %d beaconing", len(res.Findings), len(findings(res, "beaconing")))
	}
}

// Group filtering happens before the limit: findings a detector would not
// keep for a host never use up the limit.
func TestReviewCoversBeforeCap(t *testing.T) {
	var in Input
	for h := range 600 {
		for p := 1; p <= 30; p++ {
			in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(p) * time.Second), Host: "outside", Src: fmt.Sprintf("198.51.%d.%d", h/256, h%256), Dst: "192.0.2.50", Port: p})
		}
	}
	for p := 1; p <= 30; p++ {
		in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(p) * time.Second), Host: "inside", Src: "203.0.113.9", Dst: "192.0.2.60", Port: p})
	}
	from, to := window()
	res := Run(in, Baseline{}, Config{On: map[string]bool{"scanning": true}, Limits: Limits{MaxFindings: 10},
		Covers: func(_, host string) bool { return host == "inside" }}, from, to)
	if len(res.Findings) != 1 || res.Findings[0].Host != "inside" {
		t.Fatalf("covers: %+v", res.Findings)
	}
}

// Beaconing keys carry the port; exfiltration a magnitude; privilege use
// the program.
func TestReviewFinerKeys(t *testing.T) {
	in := Input{Flows: append(beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60), beacon("web-1", "192.0.2.10", "198.51.100.7", 8443, 7*time.Minute, 60)...)}
	b := findings(runAll(in, Baseline{}), "beaconing")
	if len(b) != 2 || b[0].Key == b[1].Key || !strings.HasSuffix(b[0].Key, "|port 443") && !strings.HasSuffix(b[1].Key, "|port 443") {
		t.Fatalf("beacon keys: %+v", b)
	}
	usual := []int64{}
	for range 14 {
		usual = append(usual, 10<<20)
	}
	base := Baseline{Days: 14, OutBytes: map[string][]int64{"db-1": usual}}
	small := findings(runAll(Input{Flows: []Flow{{At: t0, Host: "db-1", Dst: "198.51.100.200", BytesOut: 600 << 20}}}, base), "exfiltration")
	big := findings(runAll(Input{Flows: []Flow{{At: t0, Host: "db-1", Dst: "198.51.100.200", BytesOut: 60 << 30}}}, base), "exfiltration")
	if len(small) != 1 || len(big) != 1 || small[0].Key == big[0].Key {
		t.Fatalf("exfiltration keys: %+v %+v", small, big)
	}
	var sys Input
	for i := range 30 {
		sys.Syslog = append(sys.Syslog, Syslog{At: t0.Add(time.Duration(i) * time.Minute), Host: "web-1", Program: "sudo", Message: "ops : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls"},
			Syslog{At: t0.Add(time.Duration(i) * time.Minute), Host: "web-1", Program: "su", Message: "ops : pam_unix(su:session): session opened for user root by ops(uid=1000) logname=ops"})
	}
	p := findings(runAll(sys, Baseline{}), "syslog-privilege")
	if len(p) != 2 || p[0].Key == p[1].Key {
		t.Fatalf("privilege keys: %+v", p)
	}
}

// Shared software is judged on the baseline: the same timer on many hosts
// in the window only is not hidden.
func TestReviewSharedJudgedOnBaseline(t *testing.T) {
	var in Input
	for _, h := range []string{"web-1", "web-2", "web-3", "web-4"} {
		in.Flows = append(in.Flows, beacon(h, "192.0.2."+h[4:], "198.51.100.66", 443, 5*time.Minute, 60)...)
	}
	if b := findings(runAll(in, Baseline{}), "beaconing"); len(b) != 4 {
		t.Fatalf("window-only popularity hid beacons: %d", len(b))
	}
}

// A partial baseline never corroborates, and raising a finding to high
// clears its cap.
func TestReviewPartialBaselineAndCap(t *testing.T) {
	in := Input{Flows: beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60)}
	base := Baseline{Days: 14, Destinations: map[string]bool{"web-1|203.0.113.9": true}, Processes: map[string]bool{"web-1|nginx": true}}
	b := findings(runAll(in, base), "beaconing")
	if b[0].Severity != High || b[0].Capped {
		t.Fatalf("raised but still capped: %+v", b[0])
	}
	base.Partial = true
	if b := findings(runAll(in, base), "beaconing"); b[0].Severity != Medium || len(b[0].Corroborated) != 0 {
		t.Fatalf("partial baseline corroborated: %+v", b[0])
	}
	// A read that hit its limit is reported.
	from, to := window()
	if res := Run(Input{Truncated: true}, Baseline{}, Config{}, from, to); !res.Truncated {
		t.Fatal("input truncation not reported")
	}
}

// Offline: records dated in the future are dropped, the window ends where
// it is told, long lines are skipped in chunks and file names are cleaned.
func TestReviewOfflineBounds(t *testing.T) {
	now := t0.Add(48 * time.Hour)
	in := Input{Flows: []Flow{{At: now.Add(-time.Hour)}, {At: now.Add(time.Hour * 24 * 365)}}}
	if n := DropAfter(&in, now.Add(5*time.Minute)); n != 1 || len(in.Flows) != 1 {
		t.Fatalf("drop: %d %d", n, len(in.Flows))
	}
	in = Input{Flows: []Flow{{At: t0.Add(-time.Hour), Host: "a"}, {At: t0.Add(time.Hour), Host: "a"}, {At: t0.Add(30 * time.Hour), Host: "a"}}}
	w, _ := Split(in, t0, t0.Add(24*time.Hour))
	if len(w.Flows) != 1 {
		t.Fatalf("window: %+v", w.Flows)
	}
	// Per-source quota.
	many := Input{}
	for i := range MaxSourceRecords + 5 {
		many.Syslog = append(many.Syslog, Syslog{At: t0.Add(time.Duration(i)), Host: "one"})
	}
	if !capSources(&many) || len(many.Syslog) != MaxSourceRecords {
		t.Fatalf("per source: %d", len(many.Syslog))
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "evil\x1b[2Jname.log")
	body := strings.Repeat("y", 3*MaxLine) + "\nDec 17 11:00:00 web-1 sshd[99]: Failed password for invalid user admin from 198.51.100.5 port 4000 ssh2\n"
	if err := os.WriteFile(filepath.Join(dir, "long.log"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, sources, _, err := ReadPath(dir, t0); err != nil || len(got.Auth) != 1 || sources[0].Skipped != 1 {
		t.Fatalf("long line: %v %+v", err, sources)
	}
	if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
		t.Skip("file system refuses the name:", err)
	}
	_ = os.Remove(filepath.Join(dir, "long.log"))
	got, sources, _, err := ReadPath(dir, t0)
	if err != nil || len(sources) != 1 || len(got.Auth) != 1 || sources[0].Skipped != 1 || strings.ContainsRune(sources[0].Path, 0x1b) {
		t.Fatalf("read: %v %+v %+v", err, sources, got.Auth)
	}
	var buf bytes.Buffer
	WriteText(&buf, Result{}, sources)
	if strings.ContainsRune(buf.String(), 0x1b) {
		t.Fatal("file name printed raw")
	}
}
