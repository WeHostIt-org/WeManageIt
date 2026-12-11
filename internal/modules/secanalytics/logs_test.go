package secanalytics

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestLogRules runs the starter SSH rule over Observe's logs, read in the
// engine's scope, with the address taken from the line.
func TestLogRules(t *testing.T) {
	f := newFixture(t)
	var lines []LogLine
	var asked []bool
	f.m.Logs = func(_ context.Context, envs []string, all bool, from, to time.Time, limit int) ([]LogLine, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		asked = append(asked, all)
		var out []LogLine
		for _, l := range lines {
			if !l.At.Before(from) && (to.IsZero() || l.At.Before(to)) {
				out = append(out, l)
			}
		}
		return out, false, nil
	}
	var rules []Rule
	f.admin("GET", "/api/detections/rules", nil, &rules)
	var ssh Rule
	for _, r := range rules {
		if r.Name == "SSH Brute Force" {
			ssh = r
		}
	}
	if ssh.ID == "" || !ssh.Available {
		t.Fatalf("starter SSH rule %+v", ssh)
	}
	f.admin("POST", "/api/detections/rules/"+ssh.ID+"/status", StatusInput{Status: "enabled", Version: ssh.Version}, &ssh)
	f.run()
	f.mu.Lock()
	for i := 0; i < 12; i++ {
		lines = append(lines, LogLine{At: f.now.Add(-time.Duration(i+1) * time.Second), Env: f.envA, Key: fmt.Sprint("l", i),
			Body: "sshd[811]: Failed password for root from 203.0.113.66 port 52144 ssh2"})
	}
	lines = append(lines, LogLine{At: f.now.Add(-time.Second), Env: f.envB, Key: "other", Body: "sshd[9]: Accepted publickey for deploy from 198.51.100.2 port 1 ssh2"})
	f.mu.Unlock()
	f.run()
	got := f.hits("admin-1", "admin", "")
	if len(got) != 1 || got[0].Group["bodyIp"] != "203.0.113.66" || got[0].Count != 12 || got[0].EnvironmentID != f.envA {
		t.Fatalf("ssh hits %+v", got)
	}
	for _, all := range asked {
		if !all {
			t.Fatal("the engine read logs in a reader's scope")
		}
	}
	// Without Observe the rule says why it waits.
	f.m.Logs = nil
	f.advance(time.Minute)
	f.run()
	f.admin("GET", "/api/detections/rules/"+ssh.ID, nil, &ssh)
	if ssh.Available || ssh.LastError == "" {
		t.Fatalf("without logs %+v", ssh)
	}
}
