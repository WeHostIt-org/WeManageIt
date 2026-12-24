package server

import (
	"encoding/base64"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/secrets"
)

// TestSecretsConsumers: an Action, a Flow's step, a Flow's Credential and a
// workspace's list get a secret that needs a second administrator only once
// one agreed, for exactly what runs, and what they put out is masked.
func TestSecretsConsumers(t *testing.T) {
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		t.Skip("DENO_BIN required")
	}
	f := newSecretsFixture(t, "secretsconsumers")
	f.app.Actions.APIBase, f.app.Actions.Deno, f.app.Actions.DenoDir = f.srv.URL, deno, t.TempDir()
	const live, plain = "Kt6yHb3qVx9mDs5rJw8n", "Zc7gPf2vLm4kXt9sRb6h"
	f.production(f.secret("LIVE_TOKEN", live))
	f.secret("TEST_TOKEN", plain)
	f.planted = append(f.planted, base64.StdEncoding.EncodeToString([]byte(live))[:24])
	f.setting("productionApprover", true)
	// Adding people needs a recent sign-in, which a slow run outlives.
	third, viewer := f.user("third-admin", "admin"), f.user("viewer-1", "viewer")

	type saved struct {
		ID      string
		Version int
	}
	save := func(method, path string, in map[string]any) (out saved) {
		t.Helper()
		f.decode(f.call(f.admin, method, path, in, 200), &out)
		return out
	}
	waiting := func() int {
		return f.count(`SELECT count(*) FROM secret_admin_requests WHERE kind='handover' AND state='waiting'`)
	}
	// ended follows an execution and answers its state, output and result.
	ended := func(job, result string) (string, string, string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			f.decode(f.call(f.admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "pending" || j.State == "running" {
				continue
			}
			res, err := f.admin.Get(f.srv.URL + result)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			f.clean("an execution", []byte(j.Output))
			f.clean("a result", b)
			return j.State, j.Output, string(b)
		}
		t.Fatal("the execution did not end")
		return "", "", ""
	}
	panel := map[string]any{"name": "panel", "type": "http", "value": map[string]any{"baseUrl": "https://a.example.com", "authorization": "$var:LIVE_TOKEN"}}
	at := save("POST", "/api/connection-resources", panel)
	resource := func(url string) {
		t.Helper()
		var now saved
		f.decode(f.call(f.admin, "GET", "/api/connection-resources/"+at.ID, nil, 200), &now)
		panel["version"], panel["value"] = now.Version, map[string]any{"baseUrl": url, "authorization": "$var:LIVE_TOKEN"}
		save("PUT", "/api/connection-resources/"+at.ID, panel)
	}

	// An Action, with the value as an input and read while it runs.
	const body = "  console.log(api.authorization, btoa(api.authorization));\n  return { token: api.authorization };\n}\n"
	action := save("POST", "/api/actions", map[string]any{"name": "sends it", "script": "export async function main(api: Record<string, string>) {\n" + body})
	reads := save("POST", "/api/actions", map[string]any{"name": "reads it", "script": "export async function main() {\n  const api = await wmi.getResource<Record<string, string>>(\"panel\");\n" + body})
	run := func(a saved, args map[string]any) (string, string, string) {
		t.Helper()
		var job saved
		f.decode(f.call(f.admin, "POST", "/api/actions/"+a.ID+"/run", map[string]any{"version": a.Version, "arguments": args}, 202), &job)
		return ended(job.ID, "/api/actions/"+a.ID+"/runs/"+job.ID+"/result")
	}
	refused := func(what string, words string, run func() (string, string, string)) {
		t.Helper()
		if state, output, result := run(); state != "failed" || !strings.Contains(output+result, words) {
			t.Fatalf("%s: %s\n%s\n%s", what, state, output, result)
		}
	}
	given := func(what string, run func() (string, string, string)) {
		t.Helper()
		state, output, result := run()
		if state != "succeeded" || !strings.Contains(result, "[REDACTED]") {
			t.Fatalf("%s: %s\n%s\n%s", what, state, output, result)
		}
	}
	args := map[string]any{"api": "$res:panel"}
	sends := func() (string, string, string) { return run(action, args) }
	refused("nobody agreed", "has to agree that the Action sends it gets LIVE_TOKEN", sends)
	refused("nobody answered", "has not answered", sends)
	if n := waiting(); n != 1 {
		t.Fatalf("%d requests wait", n)
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	given("agreed", sends)
	given("again", sends)
	refused("another Action", "has to agree that the Action reads it gets LIVE_TOKEN", func() (string, string, string) { return run(reads, nil) })
	f.approve(f.other, "approve", 200)
	given("while it runs", func() (string, string, string) { return run(reads, nil) })

	// Another address, or other code by somebody whose word then does not
	// count.
	resource("https://b.example.com")
	refused("another address", "has to agree", sends)
	f.approve(f.other, "approve", 200)
	given("the new address", sends)
	f.decode(f.call(f.other, "PUT", "/api/actions/"+action.ID, map[string]any{"name": "sends it", "version": action.Version, "script": "export async function main(api: Record<string, string>) {\n  console.log(1);\n" + body}, 200), &action)
	refused("other code", "has to agree", sends)
	f.approve(f.other, "approve", 403)
	f.approve(third, "approve", 200)
	given("the new code", sends)

	// A rejection holds for a day.
	resource("https://c.example.com")
	refused("another address", "has to agree", sends)
	f.approve(third, "reject", 200)
	refused("rejected", "did not agree", sends)
	resource("https://b.example.com")
	given("back to what was agreed", sends)

	// Agreements are listed, and end when somebody says so.
	var list []secrets.Handover
	raw := f.call(f.admin, "GET", "/api/secret-handovers", nil, 200)
	f.clean("the list", raw)
	f.decode(raw, &list)
	if len(list) != 4 || list[0].Secret != "LIVE_TOKEN" || list[0].Consumer != "the Action sends it" || list[0].Approver != "third-admin" || list[0].UsedAt == nil {
		t.Fatalf("%+v", list)
	}
	f.call(viewer, "GET", "/api/secret-handovers", nil, 403)
	f.call(viewer, "DELETE", "/api/secret-handovers/"+list[0].ID, nil, 403)
	f.call(f.admin, "DELETE", "/api/secret-handovers/"+list[0].ID, nil, 200)
	f.call(f.admin, "DELETE", "/api/secret-handovers/"+list[0].ID, nil, 404)
	refused("revoked", "has to agree", sends)
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)

	// A secret that needs nobody waits for nobody, and stays usable.
	save("POST", "/api/connection-resources", map[string]any{"name": "other", "type": "http", "value": map[string]any{"baseUrl": "https://a.example.com", "authorization": "$var:TEST_TOKEN"}})
	var job saved
	f.decode(f.call(f.admin, "POST", "/api/actions/"+action.ID+"/run", map[string]any{"version": action.Version, "arguments": map[string]any{"api": "$res:other"}}, 202), &job)
	for state := "pending"; state != "succeeded"; time.Sleep(100 * time.Millisecond) {
		var j struct{ State, Output string }
		f.decode(f.call(f.admin, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
		if state = j.State; state == "failed" || strings.Contains(j.Output, plain) {
			t.Fatal(state)
		}
	}
	f.exec(`DELETE FROM action_results WHERE job_id::text=$1`, job.ID)

	// A step of a Flow.
	runFlow := func(x saved) func() (string, string, string) {
		return func() (string, string, string) {
			t.Helper()
			var job saved
			f.decode(f.call(f.admin, "POST", "/api/flows/"+x.ID+"/run", map[string]any{"version": x.Version, "input": map[string]any{}}, 202), &job)
			return ended(job.ID, "/api/flow-runs/"+job.ID)
		}
	}
	steps := func(content string) map[string]any {
		return map[string]any{"name": "nightly", "definition": map[string]any{"value": map[string]any{"modules": []any{map[string]any{"id": "a", "value": map[string]any{"type": "rawscript", "language": "deno",
			"content": content, "input_transforms": map[string]any{"api": map[string]any{"type": "static", "value": "$res:panel"}}}}}}}}
	}
	flow := save("POST", "/api/flows", steps("export async function main(api: Record<string, string>) {\n"+body))
	// A Flow shortens what its step says; the step's execution has all of it.
	step := func(what string) {
		t.Helper()
		refused(what, "Another administrator", runFlow(flow))
		if n := f.count(`SELECT count(*) FROM secret_admin_requests WHERE kind='handover' AND state='waiting' AND reason LIKE '%nightly: a of nightly'`); n != 1 || waiting() != 1 {
			t.Fatalf("%s: %d requests", what, n)
		}
	}
	step("a Flow's step")
	f.approve(f.other, "approve", 200)
	given("a Flow's step", runFlow(flow))
	in := steps("export async function main(api: Record<string, string>) {\n  console.log(2);\n" + body)
	in["version"] = flow.Version
	flow = save("PUT", "/api/flows/"+flow.ID, in)
	step("a changed Flow")
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)

	// A Flow's Credential.
	cred := save("POST", "/api/connection-resources", map[string]any{"name": "bearer", "type": "bearer_token", "value": map[string]any{"token": "$var:LIVE_TOKEN", "allowedHosts": "api.example.invalid"}})
	graph := func(path string) map[string]any {
		return map[string]any{"name": "calls", "kind": "graph", "graph": map[string]any{"nodes": []any{
			map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []float64{0, 0}},
			map[string]any{"id": "call", "name": "Call", "type": "core.http", "position": []float64{200, 0}, "credentials": map[string]string{"credential": cred.ID},
				"parameters": map[string]any{"method": "GET", "url": "https://api.example.invalid/" + path, "authentication": "credential", "retryOnStatus": false}}},
			"edges": []any{map[string]any{"id": "e", "source": "start", "sourceHandle": "main", "target": "call"}}}}
	}
	calls := save("POST", "/api/flows", graph("a"))
	refused("a Flow's Credential", "has to agree that the Flow calls gets LIVE_TOKEN", runFlow(calls))
	f.approve(f.other, "approve", 200)
	if state, output, _ := runFlow(calls)(); state != "failed" || strings.Contains(output, "agree") || waiting() != 0 {
		t.Fatalf("agreed, so only the address is wrong: %s\n%s", state, output)
	}
	other := graph("b")
	other["version"] = calls.Version
	calls = save("PUT", "/api/flows/"+calls.ID, other)
	refused("a changed Flow", "has to agree", runFlow(calls))
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)

	// The list that lets a workspace's members name it.
	ws := save("POST", "/api/workspaces", map[string]any{"name": "Shop"})
	path := "/api/workspaces/" + ws.ID + "/shared-values"
	var values struct{ Version int }
	f.decode(f.call(f.admin, "GET", path, nil, 200), &values)
	names := map[string]any{"names": []string{"TEST_TOKEN"}, "version": values.Version}
	f.decode(f.call(f.admin, "PUT", path, names, 200), &values)
	names = map[string]any{"names": []string{"TEST_TOKEN", "LIVE_TOKEN"}, "version": values.Version}
	f.refused(f.admin, "PUT", path, names, 409, "agree to LIVE_TOKEN")
	f.approve(f.other, "approve", 200)
	f.decode(f.call(f.admin, "PUT", path, names, 200), &values)
	names = map[string]any{"names": []string{"LIVE_TOKEN"}, "version": values.Version}
	f.call(f.admin, "PUT", path, names, 200)

	// A Stack's env file names one as its bindings do.
	stack := map[string]any{"environmentId": f.env, "name": "shop", "definition": "services: {}\n", "configuration": map[string]any{"envFile": "TOKEN=bao://default/kv/live#token\n"}}
	f.refused(f.admin, "POST", "/api/stacks", stack, 403, "agree to bao://default/kv/live#token")
	if n := f.count(`SELECT count(*) FROM audit WHERE action='secret.handover'`); n != 6 {
		t.Fatalf("%d agreements are in the audit trail", n)
	}
	f.sweep()
	if f.count(`SELECT count(*) FROM secret_runs`) == 0 {
		t.Fatal("no execution's consumer was kept")
	}
}
