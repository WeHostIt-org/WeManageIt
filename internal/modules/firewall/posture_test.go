package firewall

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// TestScorePosture takes points off for the setup, never for attacks.
func TestScorePosture(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	fresh, old := now.Add(-time.Minute), now.Add(-25*time.Hour)
	drops := []agentprotocol.FirewallEngine{{ID: "ufw", State: agentprotocol.FirewallOK, Policies: []agentprotocol.FirewallPolicy{{Direction: "in", Policy: "deny"}}}}
	dockerOnly := []agentprotocol.FirewallEngine{{ID: agentprotocol.EngineDocker, State: agentprotocol.FirewallOK, Policies: []agentprotocol.FirewallPolicy{{Direction: "in", Policy: "drop"}}}}
	for name, c := range map[string]struct {
		in    postureInput
		score int
		first string
	}{
		"closed":               {postureInput{engines: drops, okAt: &fresh}, 100, ""},
		"a last rule drops":    {postureInput{dropsRest: true, okAt: &fresh}, 100, ""},
		"open":                 {postureInput{okAt: &fresh}, 70, "open_default"},
		"Docker is no default": {postureInput{engines: dockerOnly, okAt: &fresh}, 70, "open_default"},
		"drifted":              {postureInput{engines: drops, okAt: &fresh, drift: DriftDrifted}, 90, "drifted"},
		"findings are capped":  {postureInput{engines: drops, okAt: &fresh, high: 9, medium: 9, low: 9}, 35, "high_findings"},
		"stale":                {postureInput{engines: drops, okAt: &old}, 90, "stale"},
		"never below zero":     {postureInput{okAt: &old, drift: DriftMissing, conflicts: 2, high: 5, medium: 5, low: 5}, 0, "open_default"},
	} {
		score, reasons := scorePosture(c.in, now)
		if score != c.score || (c.first == "") != (len(reasons) == 0) || c.first != "" && reasons[0].Kind != c.first {
			t.Errorf("%s: %d %+v", name, score, reasons)
		}
	}
}

// TestPostureOverview scores readable Servers only; one never read has no
// score.
func TestPostureOverview(t *testing.T) {
	f := newFixture(t)
	f.state = baseState()
	if code, body := f.call("admin", "POST", "/api/environments/"+f.env+"/firewall/refresh", nil); code >= 300 {
		t.Fatalf("read %d %s", code, body)
	}
	other := platform.ID()
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'db-1','agent://agent-2')`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, other); err != nil {
		t.Fatal(err)
	}
	var o Overview
	code, body := f.call("admin", "GET", "/api/firewall", nil)
	json.Unmarshal(body, &o)
	// UFW says no default policy, and there is one conflict: 100 - 30 - 10.
	if code != 200 || o.Posture.Score == nil || *o.Posture.Score != 60 || o.Posture.Unscored != 1 || len(o.Posture.Servers) != 1 || len(o.Posture.Servers[0].Reasons) != 2 {
		t.Fatalf("admin %d %+v", code, o.Posture)
	}
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	o = Overview{}
	_, body = f.call("viewer", "GET", "/api/firewall", nil)
	json.Unmarshal(body, &o)
	if o.Posture.Score != nil || len(o.Posture.Servers) != 0 || o.Posture.Unscored != 0 {
		t.Fatalf("viewer without access %+v", o.Posture)
	}
}
