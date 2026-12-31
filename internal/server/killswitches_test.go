package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/killswitches"
	"wemanageit/internal/platform"
)

// TestKillSwitches covers Kill All (docs/KILL-SWITCHES.md): only
// administrators, everything it covers stopped at once and the rest left
// alone, the reason afterwards, a reason needed to turn anything back on,
// and a log that also has uses from the features' own pages.
func TestKillSwitches(t *testing.T) {
	f := newIncidentFixture(t)
	ctx := context.Background()
	stop, resume := "/api/kill-switches/stop", "/api/kill-switches/resume"
	f.call(f.operator, "POST", stop, map[string]any{"all": true}, 403)
	f.call(f.operator, "GET", "/api/kill-switches", nil, 403)
	f.call(f.admin, "POST", stop, map[string]any{}, 400)
	f.call(f.admin, "POST", stop, map[string]any{"switches": []string{"nothing"}}, 400)
	on := func(v killswitches.View) string {
		out := []string{}
		for _, s := range v.Switches {
			if s.Stopped {
				out = append(out, s.ID)
			}
		}
		return strings.Join(out, " ")
	}
	var v killswitches.View
	f.decode(f.call(f.admin, "GET", "/api/kill-switches", nil, 200), &v)
	if on(v) != "" || len(v.Switches) != 7 || v.Current != nil {
		t.Fatalf("at first %+v", v)
	}
	f.decode(f.call(f.admin, "POST", stop, map[string]any{"all": true}, 200), &v)
	if on(v) != "ai automations jobs" || !v.AllStopped || v.Current == nil || !v.Current.Whole || v.Current.Reason != "" || v.Current.Actor != "inc-admin" {
		t.Fatalf("after Kill All %q %+v", on(v), v.Current)
	}
	if err := f.app.AI.Stopped(ctx); err == nil {
		t.Fatal("AI still runs")
	}
	admin := platform.User{Username: "inc-admin", Role: "admin"}
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&admin.ID)
	var refused *jobs.StoppedError
	for _, kind := range []string{"flow.run", "compliance.drift"} {
		if _, err := f.app.Jobs.Enqueue(ctx, admin, kind, "kill:"+kind, "x", struct{}{}); !errors.As(err, &refused) {
			t.Fatalf("%s was not refused: %v", kind, err)
		}
	}
	// Everyone sees the banner; the AI policy shows the same switch.
	var st killswitches.Status
	f.decode(f.call(f.viewer, "GET", "/api/kill-switches/status", nil, 200), &st)
	if !st.All || len(st.Stopped) != 3 || st.By != "inc-admin" {
		t.Fatalf("status %+v", st)
	}
	// Pressed twice is one entry.
	f.decode(f.call(f.admin, "POST", stop, map[string]any{"all": true}, 200), &v)
	if len(v.Log) != 1 {
		t.Fatalf("log %+v", v.Log)
	}
	f.call(f.admin, "POST", resume, map[string]any{"switches": []string{"ai"}}, 400)
	f.call(f.operator, "PUT", "/api/kill-switches/events/"+v.Log[0].ID+"/reason", map[string]any{"reason": "x"}, 403)
	f.decode(f.call(f.admin, "PUT", "/api/kill-switches/events/"+v.Log[0].ID+"/reason", map[string]any{"reason": "=Odd restarts"}, 200), &v)
	var pol ai.PolicyView
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	if v.Current.Reason != "=Odd restarts" || !pol.KillSwitch || pol.KillReason != "=Odd restarts" {
		t.Fatalf("reason %+v, policy %q", v.Current.Event, pol.KillReason)
	}
	// One by one, then the rest.
	f.decode(f.call(f.admin, "POST", resume, map[string]any{"switches": []string{"jobs"}, "reason": "Fixed"}, 200), &v)
	if on(v) != "ai automations" || v.AllStopped || v.Current == nil {
		t.Fatalf("after one %q", on(v))
	}
	if _, err := f.app.Jobs.Enqueue(ctx, admin, "compliance.drift", "kill:again", "x", struct{}{}); err != nil {
		t.Fatalf("agent jobs are back on: %v", err)
	}
	f.decode(f.call(f.admin, "POST", resume, map[string]any{"all": true, "reason": "Fixed"}, 200), &v)
	if on(v) != "" || v.Current != nil {
		t.Fatalf("after all %q", on(v))
	}
	f.call(f.admin, "POST", resume, map[string]any{"all": true, "reason": "Fixed"}, 409)
	// A feature's own switch, and its own page's use, are logged as well.
	f.decode(f.call(f.admin, "POST", stop, map[string]any{"switches": []string{"cloud", "fim", "assessments"}, "reason": "Drill"}, 200), &v)
	if on(v) != "cloud fim assessments" || v.Current != nil {
		t.Fatalf("own switches %q %+v", on(v), v.Current)
	}
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": true, "reason": "Own page"}, 200)
	f.decode(f.call(f.admin, "GET", "/api/kill-switches", nil, 200), &v)
	if v.Log[0].Reason != "Own page" || strings.Join(v.Log[0].Switches, "") != "ai" || v.AllStopped {
		t.Fatalf("own page %+v", v.Log[0])
	}
	res := f.call(f.admin, "GET", "/api/kill-switches/log.csv", nil, 200)
	if raw := string(res); !strings.Contains(raw, "'=Odd restarts") || !strings.Contains(raw, "Kill All Turned On") {
		t.Fatalf("export %s", raw)
	}
}
