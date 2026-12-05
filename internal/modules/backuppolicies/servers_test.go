package backuppolicies

import (
	"testing"
	"time"
)

// TestServerStatus rolls a Server's enabled policies up into one status,
// worst first: no enabled policy, never run, failed, partial, running,
// overdue, protected.
func TestServerStatus(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	stale := 48 * time.Hour
	recent, old := now.Add(-2*time.Hour), now.Add(-72*time.Hour)
	run := func(status string) *ServerRun { return &ServerRun{Status: status, StartedAt: recent} }
	for _, c := range []struct {
		name        string
		enabled     int
		last        *ServerRun
		lastSuccess *time.Time
		want        string
	}{
		{"no policy", 0, run("succeeded"), &recent, "unprotected"},
		{"never run", 1, nil, nil, "never"},
		{"failed", 2, run("failed"), &recent, "failed"},
		{"interrupted", 1, run("interrupted"), &recent, "failed"},
		{"cancelled", 1, run("cancelled"), nil, "failed"},
		{"partial", 1, run("partial"), &recent, "partial"},
		{"first run running", 1, run("running"), nil, "running"},
		{"succeeded long ago", 1, run("succeeded"), &old, "overdue"},
		{"protected", 1, run("succeeded"), &recent, "protected"},
	} {
		if got := serverStatus(c.enabled, c.last, c.lastSuccess, now, stale); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestRollUp takes a Server's last run, last success and next run from its
// enabled policies only: a disabled policy's failure does not fail it.
func TestRollUp(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { v := now.Add(time.Duration(h) * time.Hour); return &v }
	s := ServerBackup{Policies: []ServerPolicy{
		{ID: "a", Name: "Nightly Files", Enabled: true, NextRun: at(14), LastSuccess: at(-30),
			LastRun: &ServerRun{Policy: "Nightly Files", Status: "failed", StartedAt: *at(-10)}},
		{ID: "b", Name: "Weekly Image", Enabled: true, NextRun: at(40), LastSuccess: at(-20),
			LastRun: &ServerRun{Policy: "Weekly Image", Status: "succeeded", StartedAt: *at(-20)}},
		{ID: "c", Name: "Old", Enabled: false, NextRun: at(1), LastSuccess: at(-1),
			LastRun: &ServerRun{Policy: "Old", Status: "failed", StartedAt: *at(-1)}},
	}}
	rollUp(&s, now)
	if s.Status != "failed" || s.LastRun == nil || s.LastRun.Policy != "Nightly Files" || !s.LastSuccess.Equal(*at(-20)) ||
		!s.NextRun.Equal(*at(14)) || s.StaleHours != 48 {
		t.Fatalf("rolled up %+v", s)
	}
	// Without enabled policies nothing is due and the Server is unprotected.
	s = ServerBackup{Policies: []ServerPolicy{{Name: "Old", Enabled: false, NextRun: at(1)}}}
	rollUp(&s, now)
	if s.Status != "unprotected" || s.NextRun != nil || s.LastRun != nil {
		t.Fatalf("disabled only %+v", s)
	}
}
