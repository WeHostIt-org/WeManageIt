package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/crowdsec/lapitest"
)

// TestFlowCrowdSecBan runs a Flow with CrowdSec: Ban Address against a fake
// Local API: it asks for one Approval naming the ban, then bans through two
// connections with the page's request and audit; a protected address and an
// unknown place fail before anyone is asked.
func TestFlowCrowdSecBan(t *testing.T) {
	f := newIncidentFixture(t)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stop := context.WithCancel(context.Background())
	workerDone, resumeDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(workerDone); _ = f.app.Jobs.Run(workerCtx) }()
	go func() { defer close(resumeDone); f.app.Flows.RunResumes(workerCtx) }()
	defer func() { stop(); <-workerDone; <-resumeDone }()
	const password = "machine-password-fedcba9876543210"
	l := lapitest.New("key", "wmi", password)
	defer l.Close()
	for _, name := range []string{"Edge", "Core"} {
		f.call(f.admin, "POST", "/api/crowdsec/connections", map[string]any{"name": name, "url": l.URL, "auth": "machine", "machineId": "wmi", "secret": password}, 201)
	}
	var overview struct{ NeverBanVersion int }
	f.decode(f.call(f.admin, "GET", "/api/intrusion", nil, 200), &overview)
	f.call(f.admin, "PUT", "/api/intrusion/never-ban", map[string]any{"neverBan": []string{"198.51.100.0/24"}, "version": overview.NeverBanVersion}, 200)
	start := func(name string, params map[string]any) string {
		t.Helper()
		params["approverNotStarter"] = false
		node := func(id, typ string, p map[string]any) map[string]any {
			return map[string]any{"id": id, "name": id, "type": typ, "position": []float64{0, 0}, "parameters": p}
		}
		var flow, run struct {
			ID      string
			Version int
		}
		f.decode(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": map[string]any{
			"nodes": []any{node("start", "trigger.manual", nil), node("ban", "wmi.crowdsec.ban", params)},
			"edges": []any{map[string]any{"id": "e", "source": "start", "sourceHandle": "", "target": "ban"}}}}, 200), &flow)
		f.decode(f.call(f.admin, "GET", "/api/flows/"+flow.ID, nil, 200), &flow)
		f.decode(f.call(f.admin, "POST", "/api/flows/"+flow.ID+"/run", map[string]any{"version": flow.Version, "input": map[string]any{}}, 202), &run)
		return run.ID
	}
	type nodeRun struct{ Path, State, Error string }
	wait := func(run string, states ...string) (string, nodeRun) {
		t.Helper()
		var r struct {
			State string
			Nodes []nodeRun
		}
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			// The run is listed once a worker takes it.
			res, err := f.admin.Get(f.srv.URL + "/api/flow-runs/" + run)
			if err != nil {
				t.Fatal(err)
			}
			_ = json.NewDecoder(res.Body).Decode(&r)
			res.Body.Close()
			for _, s := range states {
				if r.State == s {
					for _, n := range r.Nodes {
						if n.Path == "ban" {
							return r.State, n
						}
					}
					return r.State, nodeRun{}
				}
			}
		}
		t.Fatalf("run %s is %s: %+v", run, r.State, r.Nodes)
		return "", nodeRun{}
	}
	type approval struct{ ID, RunID, Title, Description string }
	waiting := func(run string) (out []approval) {
		var all []approval
		f.decode(f.call(f.admin, "GET", "/api/approvals", nil, 200), &all)
		for _, a := range all {
			if a.RunID == run {
				out = append(out, a)
			}
		}
		return out
	}
	for name, tc := range map[string]struct {
		params map[string]any
		want   string
	}{
		"protected": {map[string]any{"address": "198.51.100.7", "connections": "Edge"}, "protected"},
		"nowhere":   {map[string]any{"address": "203.0.113.7", "connections": "Nowhere"}, "no CrowdSec connection Nowhere"},
		"not there": {map[string]any{"address": "203.0.113.7", "servers": f.env}, "None of the chosen Servers"},
	} {
		run := start(name, tc.params)
		if state, n := wait(run, "failed", "succeeded", "waiting"); state != "failed" || !strings.Contains(n.Error, tc.want) || len(waiting(run)) != 0 {
			t.Fatalf("%s: %s %+v", name, state, n)
		}
	}

	run := start("ban", map[string]any{"address": "203.0.113.7", "connections": []string{"Edge", "Core"}, "duration": "2h", "reason": "Rule 5712"})
	state, n := wait(run, "waiting", "failed")
	open := waiting(run)
	if state != "waiting" || len(open) != 1 || open[0].Title != "Ban 203.0.113.7 with CrowdSec" || !strings.Contains(open[0].Description, "Ban 203.0.113.7 for 2h0m0s on connection Core, connection Edge (reason: Rule 5712)") {
		t.Fatalf("gate %s %+v %+v", state, n, open)
	}
	var asked int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM crowdsec_requests`).Scan(&asked)
	if asked != 0 {
		t.Fatal("banned before the Approval")
	}
	f.call(f.admin, "POST", "/api/approvals/"+open[0].ID+"/approve", map[string]any{}, 200)
	if state, n = wait(run, "succeeded", "failed"); state != "succeeded" {
		t.Fatalf("ban %s %+v", state, n)
	}
	var requests []struct {
		Value, State string
		Steps        []struct{ State string }
	}
	f.decode(f.call(f.admin, "GET", "/api/crowdsec/requests", nil, 200), &requests)
	if len(requests) != 1 || requests[0].Value != "203.0.113.7" || requests[0].State != "done" || len(requests[0].Steps) != 2 {
		t.Fatalf("requests %+v", requests)
	}
}
