package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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

	// Ban Without an Approval: within its limits a ban runs at once; past
	// any of them the node asks as before.
	graph := func(params map[string]any) map[string]any {
		return map[string]any{"nodes": []any{map[string]any{"id": "start", "name": "start", "type": "trigger.manual", "position": []float64{0, 0}},
			map[string]any{"id": "ban", "name": "ban", "type": "wmi.crowdsec.ban", "position": []float64{0, 0}, "parameters": params}},
			"edges": []any{map[string]any{"id": "e", "source": "start", "sourceHandle": "", "target": "ban"}}}
	}
	limits := map[string]any{"address": "{{ $json.address }}", "connections": []string{"Edge", "Core"}, "duration": "{{ $json.duration }}", "unattended": true, "maxBansPerHour": 2,
		"maxDuration": "4h", "approverNotStarter": false}
	type flowRef struct {
		ID      string
		Version int
	}
	var flow flowRef
	f.decode(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": "Unattended", "kind": "graph", "graph": graph(limits)}, 200), &flow)
	f.decode(f.call(f.admin, "GET", "/api/flows/"+flow.ID, nil, 200), &flow)
	run2 := func(address, duration string) string {
		t.Helper()
		var j flowRef
		f.decode(f.call(f.admin, "POST", "/api/flows/"+flow.ID+"/run", map[string]any{"version": flow.Version, "input": map[string]any{"address": address, "duration": duration}}, 202), &j)
		return j.ID
	}
	banned := func(address string) (n int) {
		f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM crowdsec_requests WHERE value=$1 AND state='done'`, address).Scan(&n)
		return n
	}
	asks := func(why, address, duration string) {
		t.Helper()
		run := run2(address, duration)
		if state, n := wait(run, "waiting", "succeeded", "failed"); state != "waiting" || len(waiting(run)) != 1 || banned(address) != 0 {
			t.Fatalf("%s: %s %+v", why, state, n)
		}
	}
	straight := func(address string) {
		t.Helper()
		run := run2(address, "1h")
		if state, n := wait(run, "succeeded", "failed", "waiting"); state != "succeeded" || len(waiting(run)) != 0 || banned(address) != 1 {
			t.Fatalf("%s: %s %+v", address, state, n)
		}
	}
	straight("203.0.113.21")
	asks("too long", "203.0.113.22", "5h")
	asks("a range", "203.0.113.32/28", "1h")
	run = run2("198.51.100.9", "1h")
	if state, n = wait(run, "failed", "succeeded", "waiting"); state != "failed" || !strings.Contains(n.Error, "protected") {
		t.Fatalf("protected: %s %+v", state, n)
	}
	straight("203.0.113.23")
	asks("a third in the hour", "203.0.113.24", "1h")
	audits := func(where string) (n int) {
		t.Helper()
		if err := f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := audits(`action='flow.node.crowdsec.ban' AND details::jsonb->>'unattended'='true' AND details::jsonb->>'allowedBy'<>'' AND details::jsonb->>'approvedBy'=''`); n != 2 {
		t.Fatalf("%d unattended bans audited", n)
	}
	// Saving again keeps the count, and records only a change of settings.
	save := func(params map[string]any, want int) string {
		t.Helper()
		body := f.call(f.admin, "PUT", "/api/flows/"+flow.ID, map[string]any{"name": "Unattended", "kind": "graph", "version": flow.Version, "graph": graph(params)}, want)
		if want == 200 {
			f.decode(body, &flow)
		}
		return fmt.Sprintf("%s", body)
	}
	save(limits, 200)
	asks("saved again", "203.0.113.25", "1h")
	limits["maxBansPerHour"] = 50
	save(limits, 200)
	straight("203.0.113.26")
	if n := audits(`action='flow.crowdsec.unattended.allow'`); n != 2 {
		t.Fatalf("%d allowances audited", n)
	}
	// CrowdSec's own approval policy holds what the node lets through.
	setHeld := func(held bool) {
		t.Helper()
		var s map[string]any
		f.decode(f.call(f.admin, "GET", "/api/crowdsec/settings", nil, 200), &s)
		mode := "none"
		if held {
			mode = "all"
		}
		s["approval"].(map[string]any)["mode"] = mode
		f.call(f.admin, "PUT", "/api/crowdsec/settings", s, 200)
	}
	setHeld(true)
	run = run2("203.0.113.27", "1h")
	if state, n = wait(run, "succeeded", "failed", "waiting"); state != "succeeded" || banned("203.0.113.27") != 0 {
		t.Fatalf("policy: %s %+v", state, n)
	}
	setHeld(false)
	// Whoever allowed it no longer may; then nobody who may not can save it.
	may := f.app.Flows.WMI.MayBan
	f.app.Flows.WMI.MayBan = func(context.Context, string) bool { return false }
	asks("the right is gone", "203.0.113.28", "1h")
	if msg := save(limits, 403); !strings.Contains(msg, "in their own right") {
		t.Fatal(msg)
	}
	limits["unattended"] = false
	save(limits, 200)
	f.app.Flows.WMI.MayBan = may
	asks("turned off", "203.0.113.29", "1h")
	if n := audits(`action='flow.crowdsec.unattended.stop'`); n != 1 {
		t.Fatalf("%d stops audited", n)
	}
	// An Approval covers exactly the bans it was asked for, whatever its
	// text says.
	run = run2("203.0.113.30", "1h")
	if state, n = wait(run, "waiting", "succeeded", "failed"); state != "waiting" {
		t.Fatalf("bound: %s %+v", state, n)
	}
	if tag, err := f.app.Proxmox.DB.Exec(f.ctx, `UPDATE approvals SET binding=reverse(binding) WHERE run_id=$1 AND binding<>''`, run); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("no binding kept: %v", err)
	}
	f.call(f.admin, "POST", "/api/approvals/"+waiting(run)[0].ID+"/approve", map[string]any{}, 200)
	if state, n = wait(run, "succeeded", "failed"); state != "failed" || !strings.Contains(n.Error, "changed since it asked") || banned("203.0.113.30") != 0 {
		t.Fatalf("bound: %s %+v", state, n)
	}
	// A recent sign-in is needed to turn it on and to change any part of the
	// Flow while it is, but not to save the same graph.
	stepUp, asked2 := f.app.Flows.StepUp, 0
	f.app.Flows.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		asked2++
		http.Error(w, "{}", 403)
		return false
	}
	save(limits, 200)
	limits["unattended"] = true
	save(limits, 403)
	f.app.Flows.StepUp = nil
	save(limits, 403)
	refuses := func(w http.ResponseWriter, _ *http.Request) bool {
		asked2++
		http.Error(w, "{}", 403)
		return false
	}
	f.app.Flows.StepUp = stepUp
	save(limits, 200)
	f.app.Flows.StepUp = refuses
	save(limits, 200)
	other := graph(limits)
	other["nodes"].([]any)[0].(map[string]any)["name"] = "begin"
	f.call(f.admin, "PUT", "/api/flows/"+flow.ID, map[string]any{"name": "Unattended", "kind": "graph", "version": flow.Version, "graph": other}, 403)
	f.app.Flows.StepUp = stepUp
	if asked2 != 2 {
		t.Fatalf("asked for a sign-in %d times", asked2)
	}
	// Nothing of it is left once the Flow is deleted.
	f.call(f.admin, "DELETE", "/api/flows/"+flow.ID, map[string]any{"version": flow.Version}, 200)
	var left int
	if err := f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM flow_unattended_bans)+(SELECT count(*) FROM flow_unattended_grants)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left: %v", left, err)
	}
}
