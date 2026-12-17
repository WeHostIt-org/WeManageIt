package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// Tests for the DW3 security review, through a whole Core: each fails
// without its fix.

// docsPage makes an internal space and a page with body, as root.
func (f *sec16) docsPage(body string) string {
	f.t.Helper()
	space := f.id(f.call("root", "POST", "/api/docs/spaces", map[string]any{"name": "Ops " + strings.ReplaceAll(f.rootID()[:8], "-", ""), "visibility": "internal"}, 201))
	return f.id(f.call("root", "POST", "/api/docs/pages", map[string]any{"spaceId": space, "title": "Live", "body": body}, 201))
}

// TestRunCapsInProcess: a run token capped at its code's authors keeps the
// cap on calls Core makes in process for it: through Docs live blocks,
// MCP tools, and the Flow and Action runs it starts (whose nodes, steps and
// the AI Agent's WeManageIt tools call Core as the run).
func TestRunCapsInProcess(t *testing.T) {
	f := newSec16(t)
	f.person("dana")
	f.join(f.wsA, "dana", "developer")
	root := f.rootID()
	dana := f.ids["dana"]
	inA := f.id(f.call("dana", "POST", "/api/actions", map[string]any{"workspaceId": f.wsA, "name": "a-code", "script": "export function main() { return 1; }\n"}, 200))
	inB := f.id(f.call("root", "POST", "/api/actions", map[string]any{"workspaceId": f.wsB, "name": "b-code", "script": "export function main() { return 2; }\n"}, 200))
	blocks := map[string]any{"blocks": []map[string]string{{"kind": "action", "ref": inB}}}
	card := func(token string) map[string]any {
		t.Helper()
		status, data := f.send(token, "POST", "/api/docs/live", blocks)
		if status != 200 {
			t.Fatalf("live blocks: %d %s", status, data)
		}
		var cards []map[string]any
		json.Unmarshal(data, &cards)
		return cards[0]
	}

	// Docs: root's own run reads B's Action; capped at dana it does not.
	if c := card(f.runToken(root, "action:"+inA, nil)); c["available"] != true {
		t.Fatalf("uncapped run: %v", c)
	}
	if c := card(f.runToken(root, "action:"+inA, []string{dana})); c["available"] == true {
		t.Fatalf("a run capped at dana read workspace B through Docs: %v", c)
	}

	// MCP: listing B's Actions as a tool.
	rpc := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_items", "arguments": map[string]any{"workspace": f.wsB, "kind": "action"}}}
	status, data := f.send(f.runToken(root, "action:"+inA, nil), "POST", "/api/mcp?workspace="+f.wsA, rpc)
	if status != 200 || !strings.Contains(string(data), "b-code") {
		t.Fatalf("uncapped MCP: %d %s", status, data)
	}
	status, data = f.send(f.runToken(root, "action:"+inA, []string{dana}), "POST", "/api/mcp?workspace="+f.wsA, rpc)
	if strings.Contains(string(data), "b-code") {
		t.Fatalf("a run capped at dana listed workspace B through MCP: %d %s", status, data)
	}

	// Flows and Actions started by a capped run keep the cap for their own
	// calls and credentials.
	flow := f.id(f.call("dana", "POST", "/api/flows", map[string]any{"workspaceId": f.wsA, "name": "Capped", "kind": "graph",
		"graph": map[string]any{"nodes": []any{map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []float64{0, 0}}}, "edges": []any{}}}, 200))
	var fv struct{ Version int }
	json.Unmarshal(f.call("dana", "GET", "/api/flows/"+flow, nil, 200), &fv)
	var av struct{ Version int }
	json.Unmarshal(f.call("dana", "GET", "/api/actions/"+inA, nil, 200), &av)
	// The runs the tokens above stand for are over.
	if _, err := f.db.Exec(f.ctx, `UPDATE jobs SET state='succeeded' WHERE resource=$1`, "action:"+inA); err != nil {
		t.Fatal(err)
	}
	for _, start := range []struct{ path, kind string }{{"/api/flows/" + flow + "/run", "flow.run"}, {"/api/actions/" + inA + "/run", "action.run"}} {
		version := fv.Version
		if start.kind == "action.run" {
			version = av.Version
		}
		// The token's own run is of another resource, so this one may start.
		status, data := f.send(f.runToken(root, "action:"+inB, []string{dana}), "POST", start.path, map[string]any{"version": version})
		if status >= 300 {
			t.Fatalf("%s: %d %s", start.path, status, data)
		}
		var sealed string
		if err := f.db.QueryRow(f.ctx, `SELECT payload::text FROM jobs WHERE id::text=$1`, f.id(data)).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		payload, err := f.vault.Open(sealed)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(payload, `"caps"`) || !strings.Contains(payload, dana) {
			t.Fatalf("%s started by a capped run dropped the cap: %s", start.kind, payload)
		}
	}
}

// TestDocsRunsThroughRealActions: running an Action from a page reaches
// the Actions handler with the page as its source and starts it; a step-up
// rule on the Action's run applies to the run from the page too, with the
// normal step-up answer.
func TestDocsRunsThroughRealActions(t *testing.T) {
	f := newSec16(t)
	id := f.id(f.call("root", "POST", "/api/actions", map[string]any{"workspaceId": f.wsA, "name": "page-run", "script": "export function main() { return 1; }\n"}, 200))
	var a struct{ Version int }
	json.Unmarshal(f.call("root", "GET", "/api/actions/"+id, nil, 200), &a)
	page := f.docsPage("```live\naction " + id + "\n```\n")
	run := map[string]any{"page": page, "kind": "action", "ref": id, "version": a.Version, "confirm": true}
	var res struct {
		Status int
		Result json.RawMessage
	}
	json.Unmarshal(f.call("root", "POST", "/api/docs/live/run", run, 200), &res)
	if res.Status >= 300 {
		t.Fatalf("the Actions handler refused a run from a page: %d %s", res.Status, res.Result)
	}
	var audited bool
	f.db.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM audit WHERE action='action.run.page' AND resource=$1)`, id+" docs:"+page).Scan(&audited)
	if !audited {
		t.Fatal("the run does not name its page")
	}

	// Step-up on the Action's run, and a session signed in a while ago.
	var policy map[string]any
	json.Unmarshal(f.call("root", "GET", "/api/authentication/policy", nil, 200), &policy)
	policy["stepUpOperations"] = []string{"POST /api/actions/{id}/run"}
	f.call("root", "PUT", "/api/authentication/policy", policy, 200)
	if _, err := f.db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()-interval '1 hour' WHERE user_id::text=$1`, f.rootID()); err != nil {
		t.Fatal(err)
	}
	status, data := f.send("root", "POST", "/api/docs/live/run", run)
	var asked struct {
		StepUp    bool
		Operation string
	}
	json.Unmarshal(data, &asked)
	if status != 403 || !asked.StepUp || asked.Operation != "POST /api/actions/"+id+"/run" {
		t.Fatalf("a step-up operation ran from a page without step-up: %d %s", status, data)
	}
}

// TestRunbookRunTakesConfirmedVersion: a run names the published version
// the person confirmed, and is refused when another is published now.
func TestRunbookRunTakesConfirmedVersion(t *testing.T) {
	f := newSec16(t)
	steps := []map[string]any{{"id": "look", "kind": "instruction", "title": "Look"}}
	var b struct {
		ID                 string
		Version, Published int
	}
	json.Unmarshal(f.call("root", "POST", "/api/runbooks", map[string]any{"name": "Confirmed", "draft": map[string]any{"steps": steps}}, 201), &b)
	json.Unmarshal(f.call("root", "POST", "/api/runbooks/"+b.ID+"/publish", map[string]any{"version": b.Version}, 200), &b)
	json.Unmarshal(f.call("root", "PUT", "/api/runbooks/"+b.ID, map[string]any{"name": "Confirmed", "version": b.Version, "draft": map[string]any{"steps": steps}}, 200), &b)
	json.Unmarshal(f.call("root", "POST", "/api/runbooks/"+b.ID+"/publish", map[string]any{"version": b.Version}, 200), &b)
	if b.Published != 2 {
		t.Fatalf("published %+v", b)
	}
	f.call("root", "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{"version": 1}, 409)
	f.call("root", "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{"version": 2}, 201)
}
