package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

type tenantFlow struct {
	ID          string
	Name        string
	Version     int
	WorkspaceID string
}

type tenantFlowRun struct {
	JobID string
	State string
	Error string
	Steps []struct{ ID, State, Error string }
}

func flowNode(id, typ string, params map[string]any) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	return map[string]any{"id": id, "name": id, "type": typ, "parameters": params}
}

// flowGraph links nodes one after another; triggers all lead to the first
// node that is none.
func flowGraph(nodes ...map[string]any) map[string]any {
	edges := []map[string]any{}
	from := []any{}
	for _, n := range nodes {
		if !strings.HasPrefix(n["type"].(string), "trigger.") {
			for _, id := range from {
				edges = append(edges, map[string]any{"id": "e" + strconv.Itoa(len(edges)), "source": id, "sourceHandle": "main", "target": n["id"], "targetHandle": "main"})
			}
			from = nil
		}
		from = append(from, n["id"])
	}
	return map[string]any{"nodes": nodes, "edges": edges}
}

func (f tenancyFixture) saveFlow(c *http.Client, name string, graph map[string]any) (out tenantFlow) {
	f.t.Helper()
	f.decode(f.expect(c, "POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": graph}, nil, 200, ""), &out)
	return out
}

// runFlow runs a Flow and waits for its end.
func (f tenancyFixture) runFlow(c *http.Client, w tenantFlow) tenantFlowRun {
	f.t.Helper()
	var job struct{ ID string }
	f.decode(f.expect(c, "POST", "/api/flows/"+w.ID+"/run", map[string]any{"version": w.Version, "input": map[string]any{}}, nil, 202, ""), &job)
	return f.flowEnd(c, job.ID)
}

func (f tenancyFixture) flowEnd(c *http.Client, job string) (r tenantFlowRun) {
	f.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		r = tenantFlowRun{}
		code, data := f.do(c, "GET", "/api/flow-runs/"+job, nil, nil)
		if code == 404 {
			continue // not started yet
		}
		if code != 200 {
			f.t.Fatalf("the run: %d %s", code, data)
		}
		f.decode(data, &r)
		switch r.State {
		case "succeeded", "failed", "cancelled":
			return r
		}
	}
	f.t.Fatalf("the run is still %q", r.State)
	return
}

// tenantFlows tries every open Flows route as alpha's members on what bravo
// and the platform wrote, and the platform's pages for tenants' rows.
func (f tenancyFixture) tenantFlows(cover func(...string), clean func(string, string, []byte), ann, otto, vera, ben *http.Client) {
	t := f.t
	graph := func(words string) map[string]any {
		return flowGraph(flowNode("start", "trigger.manual", nil), flowNode("hook", "trigger.webhook", map[string]any{"path": "/orders", "auth": "signature"}), flowNode("say", "core.code", map[string]any{"code": "return {said: '" + words + "'};"}))
	}
	bravo, alpha := f.saveFlow(ben, "Nightly", graph("bravo-secret")), f.saveFlow(ann, "Nightly", graph("alpha"))
	platform := f.saveFlow(f.admin, "Nightly", graph("platform-secret"))
	bravoRun, platformRun := f.runFlow(ben, bravo), f.runFlow(f.admin, platform)
	if bravoRun.State != "succeeded" || platformRun.State != "succeeded" {
		t.Fatalf("runs %+v %+v", bravoRun, platformRun)
	}
	cover("GET /api/flows", "POST /api/flows", "POST /api/flows/check", "POST /api/flows/test", "GET /api/flows/node-types", "GET /api/flows/expressions/helpers")
	for _, c := range []*http.Client{ann, otto, vera} {
		for _, p := range []string{"/api/flows", "/api/flows?workspace=" + platform.WorkspaceID, "/api/flows/node-types"} {
			clean("alpha", p, f.expect(c, "GET", p, nil, nil, 200, ""))
		}
	}
	for _, p := range []string{"/api/flows", "/api/http-routes", "/api/schedules"} {
		body := string(f.expect(f.admin, "GET", p, nil, nil, 200, ""))
		if strings.Contains(body, alpha.ID) || strings.Contains(body, bravo.ID) {
			t.Errorf("the platform's %s shows a tenant's: %s", p, body)
		}
	}
	f.expect(f.admin, "GET", "/api/flows/"+alpha.ID, nil, nil, 404, "")
	f.expect(f.admin, "GET", "/api/flow-runs/"+bravoRun.JobID, nil, nil, 404, "")

	// Another's answers exactly as one that was never made.
	missing := func(code int, data []byte, ask func(string) (int, []byte)) bool {
		same, none := ask("00000000-0000-4000-8000-0000000000ff")
		text := func(b []byte) string { return strings.Split(string(b), `"request_id"`)[0] }
		return code == same && text(data) == text(none) && (code >= 400 || strings.TrimSpace(string(data)) == "[]")
	}
	version := map[string]any{"version": 1}
	for _, b := range []tenantFlow{bravo, platform} {
		for pattern, body := range map[string]any{
			"GET /api/flows/{id}": nil, "PUT /api/flows/{id}": map[string]any{"name": "Taken", "kind": "graph", "graph": graph("x"), "version": 1}, "DELETE /api/flows/{id}": version,
			"POST /api/flows/{id}/run": version, "GET /api/flows/{id}/runs": nil, "GET /api/flows/{id}/graph": nil, "GET /api/flows/{id}/versions": nil,
			"GET /api/flows/{id}/versions/{version}": nil, "POST /api/flows/{id}/versions/{version}/restore": version, "GET /api/flows/{id}/expressions/context": nil,
			"POST /api/flows/{id}/expressions/evaluate": map[string]any{"template": "{{ 1 }}", "node": "say"},
			"GET /api/flows/{id}/nodes/{node}/webhook":  nil, "POST /api/flows/{id}/nodes/{node}/webhook/secret": nil,
		} {
			cover(pattern)
			method, path, _ := strings.Cut(pattern, " ")
			ask := func(id string) (int, []byte) {
				return f.do(ann, method, strings.NewReplacer("{id}", id, "{version}", "1", "{node}", "hook").Replace(path), body, nil)
			}
			code, data := ask(b.ID)
			clean("alpha", pattern, data)
			if !missing(code, data, ask) {
				t.Errorf("%s on another's Flow: %d %s", pattern, code, data)
			}
		}
	}
	for _, r := range []tenantFlowRun{bravoRun, platformRun} {
		for _, pattern := range []string{"GET /api/flow-runs/{job}", "GET /api/flow-runs/{job}/nodes/{path}", "POST /api/flow-runs/{job}/cancel", "POST /api/flow-runs/{job}/restart", "POST /api/flow-runs/{job}/cancel-retry"} {
			cover(pattern)
			method, path, _ := strings.Cut(pattern, " ")
			var body any
			if method == "POST" {
				body = map[string]any{}
			}
			ask := func(id string) (int, []byte) {
				return f.do(ann, method, strings.NewReplacer("{job}", id, "{path}", "say").Replace(path), body, nil)
			}
			code, data := ask(r.JobID)
			clean("alpha", pattern, data)
			if !missing(code, data, ask) {
				t.Errorf("%s on another's run: %d %s", pattern, code, data)
			}
		}
	}
	cover("POST /api/schedules/preview")
	f.expect(vera, "POST", "/api/schedules/preview", map[string]any{"expression": "0 3 * * *", "timezone": "UTC"}, nil, 200, "")
	// A viewer reads and changes nothing.
	f.expect(vera, "POST", "/api/flows", map[string]any{"name": "Vera's", "kind": "graph", "graph": graph("x")}, nil, 403, "")
	f.expect(vera, "POST", "/api/flows/"+alpha.ID+"/run", version, nil, 403, "")
	f.expect(vera, "GET", "/api/flows/"+alpha.ID, nil, nil, 200, "")
	// The rest of the Flows area does not exist there.
	for _, p := range []string{"/api/flows/languages", "/api/flows/insights", "/api/flows/settings", "/api/flows/work-rules", "/api/http-routes", "/api/schedules"} {
		f.expect(ann, "GET", p, nil, nil, 404, "")
	}
}

// TestTenantFlows covers Flows inside a tenant: each route on another's
// rows, what a node may be, and that whatever starts a run (a button, a
// signed webhook, a Schedule, an Error Flow) it acts as its member in its
// tenant, for as long as they may.
func TestTenantFlows(t *testing.T) {
	f, alphaID, _, ann, ben := ownServersFixture(t, "tenantflows")
	db := f.app.Auth.DB
	otto, vera := f.join(ann, "operator", "otto"), f.join(ann, "viewer", "vera")
	f.tenantFlows(func(...string) {}, func(_, what string, body []byte) {
		if strings.Contains(string(body), "secret'") || strings.Contains(string(body), "platform-secret") || strings.Contains(string(body), "bravo-secret") {
			t.Errorf("%s shows %s", what, body)
		}
	}, ann, otto, vera, ben)
	scalar := func(q string, args ...any) (out string) {
		t.Helper()
		if err := db.QueryRow(f.ctx, q, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return
	}

	// What does not exist in a tenant is refused when it is saved, tested
	// and restored.
	start := flowNode("start", "trigger.manual", nil)
	for name, n := range map[string]map[string]any{
		"an Action":       flowNode("n", "wmi.action", map[string]any{"action": "x"}),
		"a Stack node":    flowNode("n", "wmi.stack", nil),
		"a Python script": flowNode("n", "core.code", map[string]any{"mode": "script", "language": "python3", "script": "print(1)"}),
		"a credential":    flowNode("n", "core.http", map[string]any{"url": "https://example.com", "authentication": "credential"}),
		"a loose secret":  flowNode("n", "core.http", map[string]any{"url": "https://{{ $json.host }}/", "headers": []any{map[string]any{"name": "X-Key", "value": "${secret:TOKEN}"}}}),
		"a plain secret":  flowNode("n", "core.http", map[string]any{"url": "http://example.com/", "headers": []any{map[string]any{"name": "X-Key", "value": "${secret:TOKEN}"}}}),
	} {
		in := map[string]any{"name": "Reach", "kind": "graph", "graph": flowGraph(start, n)}
		for _, p := range []string{"/api/flows", "/api/flows/test"} {
			if code, data := f.do(ann, "POST", p, in, nil); code != 400 {
				t.Errorf("%s on %s: %d %s", name, p, code, data)
			}
		}
	}
	if code, data := f.do(ann, "POST", "/api/flows", map[string]any{"name": "Open", "definition": map[string]any{"value": map[string]any{"modules": []any{}}}}, nil); code != 400 {
		t.Errorf("an OpenFlow definition: %d %s", code, data)
	}
	var types []struct{ Type string }
	f.decode(f.expect(vera, "GET", "/api/flows/node-types", nil, nil, 200, ""), &types)
	for _, n := range types {
		if n.Type == "wmi.action" || n.Type == "core.approval" || strings.HasPrefix(n.Type, "ai.") || strings.HasPrefix(n.Type, "plugin.") {
			t.Errorf("a tenant is offered %s", n.Type)
		}
	}
	var all []struct{ Type string }
	f.decode(f.expect(f.admin, "GET", "/api/flows/node-types", nil, nil, 200, ""), &all)
	for _, n := range all {
		if n.Type == "tenant.workload" {
			t.Error("the platform is offered the tenants' node")
		}
	}

	// A run acts as its member: an incident is alpha's, and otto's own.
	failed := func(r tenantFlowRun) string { b, _ := json.Marshal(r); return string(b) }
	incident := f.saveFlow(otto, "Page", flowGraph(start, flowNode("inc", "wmi.incident", map[string]any{"operation": "create", "title": "Made by a Flow", "severity": 3})))
	if r := f.runFlow(otto, incident); r.State != "succeeded" {
		t.Fatalf("the incident run: %s", failed(r))
	}
	if got := scalar(`SELECT tenant_id::text FROM incidents WHERE title='Made by a Flow'`); got != strconv.FormatInt(alphaID, 10) {
		t.Fatalf("the incident is tenant %s's", got)
	}
	if got := scalar(`SELECT string_agg(DISTINCT tenant_id::text,',') FROM jobs WHERE id IN (SELECT job_id FROM flow_runs WHERE flow_id::text=$1)`, incident.ID); got != strconv.FormatInt(alphaID, 10) {
		t.Fatalf("the run is tenant %s's", got)
	}

	// A Flow of the platform's shared values reads none of them here.
	f.expect(f.admin, "PUT", "/api/stack-values/PLATFORM_ONLY", map[string]any{"value": "platform-secret-value"}, nil, 200, "")
	vars := f.saveFlow(ann, "Vars", flowGraph(start, flowNode("v", "core.code", map[string]any{"code": "return {v: String($vars.PLATFORM_ONLY)};"})))
	r := f.runFlow(ann, vars)
	if body := f.expect(ann, "GET", "/api/flow-runs/"+r.JobID+"/nodes/v", nil, nil, 200, ""); strings.Contains(string(body), "platform-secret-value") {
		t.Fatalf("a tenant's Flow read a Shared Value: %s", body)
	}

	// Requests go to public addresses only, whatever the platform allows.
	f.expect(f.admin, "PUT", "/api/flows/settings", map[string]any{"privateHosts": []string{"127.0.0.1"}}, nil, 200, "")
	reach := f.saveFlow(ann, "Reach in", flowGraph(start, flowNode("get", "core.http", map[string]any{"url": f.srv.URL + "/api/me"})))
	if r := f.runFlow(ann, reach); r.State != "failed" {
		t.Fatalf("a tenant's request reached Core's own network: %s", failed(r))
	}
	if n := scalar(`SELECT count(*)::text FROM user_notifications WHERE tenant_id=$1 AND title='Flow failed: Reach in'`, alphaID); n != "1" {
		t.Fatalf("%s notes of the failed Flow", n)
	}

	// A webhook: its own address, signed with its own secret, once.
	hook := f.saveFlow(ann, "Orders", flowGraph(flowNode("hook", "trigger.webhook", map[string]any{"path": "/orders/:id", "auth": "signature", "respond": "respondNode"}),
		flowNode("reply", "core.respond", map[string]any{"status": 200.0})))
	var info struct {
		Path, Secret string
		SecretSet    bool
	}
	f.decode(f.expect(ann, "GET", "/api/flows/"+hook.ID+"/nodes/hook/webhook", nil, nil, 200, ""), &info)
	if info.Path != "/r/t/alpha/orders/:id" || info.SecretSet {
		t.Fatalf("the webhook %+v", info)
	}
	f.expect(vera, "GET", "/api/flows/"+hook.ID+"/nodes/hook/webhook", nil, nil, 403, "")
	f.decode(f.expect(ann, "POST", "/api/flows/"+hook.ID+"/nodes/hook/webhook/secret", nil, nil, 200, ""), &info)
	send := func(secret, delivery string) (int, string) {
		t.Helper()
		body, ts := `{"qty":3}`, strconv.FormatInt(time.Now().Unix(), 10)
		h := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(h, "%s.%s.POST./r/t/alpha/orders/7.%s", ts, delivery, body)
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/r/t/alpha/orders/7", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-WMI-Timestamp", ts)
		req.Header.Set("X-WMI-Delivery", delivery)
		req.Header.Set("X-WMI-Signature", "sha256="+hex.EncodeToString(h.Sum(nil)))
		res, err := anonymous().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := send("wrong", "delivery-0001"); code != 401 {
		t.Fatalf("a wrong signature: %d %s", code, body)
	}
	if code, body := send(info.Secret, "delivery-0002"); code != 200 || !strings.Contains(body, `"7"`) {
		t.Fatalf("the webhook: %d %s", code, body)
	}
	if code, body := send(info.Secret, "delivery-0002"); code != 409 {
		t.Fatalf("the webhook again: %d %s", code, body)
	}

	// A Schedule runs in the tenant as whoever saved it, and an Error Flow
	// follows a failure.
	onError := f.saveFlow(ann, "On Error", flowGraph(start, flowNode("ok", "core.noop", nil)))
	broken := flowGraph(flowNode("cron", "trigger.schedule", map[string]any{"mode": "cron", "cron": "* * * * *"}), flowNode("bad", "core.stopAndError", map[string]any{"message": "stopped here"}))
	broken["settings"] = map[string]any{"errorFlow": onError.ID}
	timed := f.saveFlow(otto, "Timed", broken)
	tick := func() {
		t.Helper()
		if _, err := db.Exec(f.ctx, `UPDATE schedules SET next_run=now()-interval '5 seconds' WHERE flow_id::text=$1`, timed.ID); err != nil {
			t.Fatal(err)
		}
		if err := f.app.Schedules.Tick(f.ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	runs := func(flow string) string {
		return scalar(`SELECT count(*)::text FROM jobs WHERE label LIKE 'Flow: '||$1||' (%' AND tenant_id=$2`, flow, alphaID)
	}
	tick()
	if n := runs("Timed"); n != "1" {
		t.Fatalf("%s scheduled runs: %s", n, scalar(`SELECT COALESCE(string_agg(outcome||' '||detail,';'),'') FROM schedule_occurrences`))
	}
	f.flowEnd(ann, scalar(`SELECT id::text FROM jobs WHERE label LIKE 'Flow: Timed (%'`))
	for i := 0; runs("On Error") == "0"; i++ {
		if i > 100 {
			t.Fatalf("the Error Flow did not start: %s", f.expect(f.admin, "GET", "/api/jobs/"+scalar(`SELECT id::text FROM jobs WHERE label LIKE 'Flow: Timed (%'`), nil, nil, 200, ""))
		}
		time.Sleep(50 * time.Millisecond)
	}

	// The page can be withheld, and a member who left starts nothing more.
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alphaID), map[string]any{"withheld": []string{"tenant/flows"}}, nil, 200, "")
	f.expect(ann, "GET", "/api/flows", nil, nil, 404, "")
	tick()
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alphaID), map[string]any{"withheld": []string{}}, nil, 200, "")
	f.expect(ann, "DELETE", "/api/tenant/members/"+scalar(`SELECT id::text FROM users WHERE username='otto'`), nil, nil, 200, "")
	tick()
	if n := runs("Timed"); n != "1" {
		t.Fatalf("%s runs after the page was withheld and otto left", n)
	}
	if f.app.Tenancy.Operates(f.ctx, tenant.ID(alphaID), scalar(`SELECT id::text FROM users WHERE username='vera'`), "tenant/flows") {
		t.Error("a viewer may run Flows")
	}

	// Deleting takes the Flow's Schedule and address with it.
	f.expect(ann, "DELETE", "/api/flows/"+hook.ID, map[string]any{"version": hook.Version}, nil, 200, "")
	if n := scalar(`SELECT count(*)::text FROM http_routes WHERE flow_id::text=$1`, hook.ID); n != "0" {
		t.Fatalf("%s routes are left", n)
	}
}

// TestTenantFlowWorkloads covers the Stack or Container node: only what the
// tenant runs, with its own checks.
func TestTenantFlowWorkloads(t *testing.T) {
	f, alphaID, _, ann, ben := ownServersFixture(t, "tenantflowwork")
	agent := f.startFakeAgent("flow-work")
	server := agent.identity.ID
	if _, err := f.app.Auth.DB.Exec(f.ctx, `INSERT INTO tenant_nodes(environment_id,mode) VALUES($1::uuid,'shared')`, server); err != nil {
		t.Fatal(err)
	}
	f.expect(f.admin, "PUT", "/api/tenancy/nodes/"+server, map[string]any{"mode": "shared", "share": true, "version": 1}, nil, 200, "")
	make := func(c *http.Client, name string) string {
		var made struct{ ID string }
		f.decode(f.expect(c, "POST", "/api/tenant/servers/"+server+"/containers", map[string]any{"name": name, "image": "nginx:1.27", "memoryMb": 64, "cpus": 0.1, "pids": 10}, nil, 201, ""), &made)
		return made.ID
	}
	web := make(ann, "web")
	make(ben, "db")
	state := func(id string) string {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return agent.containers[id].State
	}
	do := func(action, name string) tenantFlowRun {
		w := f.saveFlow(ann, action+" "+name, flowGraph(flowNode("start", "trigger.manual", nil), flowNode("w", "tenant.workload", map[string]any{"kind": "container", "action": action, "name": name})))
		return f.runFlow(ann, w)
	}
	names := string(f.expect(ann, "GET", "/api/tenant/servers/"+server+"/containers", nil, nil, 200, ""))
	name := "web"
	if strings.Contains(names, fmt.Sprintf("t%d-web", alphaID)) {
		name = fmt.Sprintf("t%d-web", alphaID)
	}
	if r := do("stop", name); r.State != "succeeded" || state(web) == "running" {
		t.Fatalf("stop: %+v, %s (%s)", r, state(web), names)
	}
	if r := do("stop", "db"); r.State != "failed" {
		t.Fatalf("bravo's container: %+v", r)
	}
	if r := do("list", ""); r.State != "succeeded" {
		t.Fatalf("list: %+v", r)
	}
	if r := do("start", web); r.State != "succeeded" || state(web) != "running" {
		t.Fatalf("start: %+v %s", r, state(web))
	}
}
