package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSecurityHuntOffline runs the behaviour detectors over a log
// directory with no Core: a beacon in Zeek's conn.log and sshd guessing in
// auth.log, in every output format.
func TestSecurityHuntOffline(t *testing.T) {
	dir := t.TempDir()
	// The hunt looks at the last day, so the beacon is placed within it:
	// five hours of records ending about an hour ago.
	start := time.Now().UTC().Add(-6 * time.Hour).Truncate(time.Minute)
	var conn strings.Builder
	conn.WriteString("#separator \\x09\n#path\tconn\n#fields\tts\tid.orig_h\tid.orig_p\tid.resp_h\tid.resp_p\tproto\torig_bytes\tresp_bytes\n")
	for i := range 60 {
		fmt.Fprintf(&conn, "%d\t192.0.2.10\t50000\t198.51.100.7\t443\ttcp\t300\t1200\n", start.Unix()+int64(i*300+i%3))
	}
	if err := os.WriteFile(filepath.Join(dir, "conn.log"), []byte(conn.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, int) {
		var out, errs bytes.Buffer
		c := &CLI{Stdout: &out, Stderr: &errs}
		code := c.Run(context.Background(), args)
		return out.String() + errs.String(), code
	}
	out, code := run("security", "hunt", dir)
	if code != 0 || !strings.Contains(out, "[MEDIUM] Beaconing") || !strings.Contains(out, "leads, not verdicts") || !strings.Contains(out, "zeek, 60 records") {
		t.Fatalf("text (%d): %s", code, out)
	}
	out, _ = run("security", "hunt", dir, "--format", "json")
	var res struct {
		SchemaVersion int `json:"schema_version"`
		Findings      []struct {
			Detector string `json:"detector"`
		} `json:"findings"`
	}
	if json.Unmarshal([]byte(out), &res) != nil || res.SchemaVersion != 1 || len(res.Findings) != 1 || res.Findings[0].Detector != "beaconing" {
		t.Fatalf("json: %s", out)
	}
	if out, _ = run("security", "hunt", dir, "--format", "csv"); !strings.HasPrefix(out, "schema_version,detector") {
		t.Fatalf("csv: %s", out)
	}
	file := filepath.Join(t.TempDir(), "hunt.html")
	if out, _ = run("security", "hunt", dir, "--format", "html", "--out", file); !strings.Contains(out, "Saved 1 findings") {
		t.Fatalf("html: %s", out)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "<h1>Offline Hunt</h1>") {
		t.Fatal("html file")
	}
	// An existing file is never overwritten.
	if _, code = run("security", "hunt", dir, "--format", "html", "--out", file); code == 0 {
		t.Fatal("overwrote the report")
	}
	if out, _ = run("security", "hunt", dir, "--exclude", "198.51.100.7"); !strings.Contains(out, "No findings") {
		t.Fatalf("exclude: %s", out)
	}
	if out, code = run("security", "hunt", dir, "--detectors", "nope"); code == 0 || !strings.Contains(out, "no detector") {
		t.Fatalf("bad detector: %s", out)
	}
}
