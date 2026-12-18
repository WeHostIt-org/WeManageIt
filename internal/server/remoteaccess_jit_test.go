package server

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/terminal"
)

// TestRemoteAccessPolicies covers Remote Access RA3 against the full
// server: a policy that requires approval hides nothing it covers but
// refuses a launch until an approver answers a request; the approved
// access opens the connection and ends when it is revoked or expires;
// break-glass is loud, audited and reviewed by someone else; anything a
// policy does not let a person ask for stays hidden; and the request
// endpoints never show a Credential.
func TestRemoteAccessPolicies(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx
	f.app.Terminals.Agent = func(ctx context.Context, id string, spec terminal.Spec) (terminal.Session, error) {
		a, b := net.Pipe()
		go func() { <-ctx.Done(); b.Close() }()
		return pipeSession{a}, nil
	}
	defer f.app.Terminals.Shutdown()
	const agentEnv = "8e5f4b4f-7b8c-4d62-8e1f-2a3b4c5d6e7f"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-02','agent://'||$1::text,'{}')`, agentEnv); err != nil {
		t.Fatal(err)
	}
	viewer := f.ids["inc-viewer"]
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	for _, who := range []string{viewer, f.ids["inc-operator"]} {
		f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + who, "kind": "server", "target": agentEnv,
			"level": "execute", "specific": []string{"terminal"}}, 200)
	}
	folder := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "Payments"}, 201), &folder)
	conn := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Payments Shell", "environmentId": agentEnv, "folderId": folder["id"]}, 201), &conn)
	id := conn["id"].(string)
	launch := map[string]any{"connectionId": id, "environmentId": agentEnv, "target": "server"}

	// Validation.
	bad := []map[string]any{
		{"name": "x"}, // nobody named
		{"name": "x", "principals": []string{"user:" + viewer}, "days": []int{7}},
		{"name": "x", "principals": []string{"user:" + viewer}, "days": []int{1}, "start": "25:00"},
		{"name": "x", "principals": []string{"user:" + viewer}, "timeZone": "../../etc/passwd", "days": []int{1}},
		{"name": "x", "principals": []string{"user:" + viewer}, "protocols": []string{"http"}},
		{"name": "x", "principals": []string{"user:" + viewer}, "clipboard": true},
		{"name": "x", "principals": []string{"user:" + viewer}, "maxMinutes": 5000},
		{"name": "x", "principals": []string{"user:" + viewer}, "folders": []string{"00000000-0000-4000-8000-000000000001"}},
		{"name": "x", "principals": []string{"user:" + viewer}, "approverGroups": []string{"ops"}}, // no approval workspace yet
		{"name": "x‮", "principals": []string{"user:" + viewer}},
	}
	for _, in := range bad {
		f.call(f.admin, "POST", "/api/remote/policies", in, 400)
	}
	f.call(f.viewer, "POST", "/api/remote/policies", map[string]any{"name": "x", "principals": []string{"user:" + viewer}}, 403)
	f.call(f.viewer, "GET", "/api/remote/policies", nil, 403)

	// Approval Required: the viewer sees the connection, cannot open it and
	// may ask for it; the operator, not named, sees nothing.
	policy := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "Payments JIT", "enabled": true, "principals": []string{"user:" + viewer},
		"folders": []string{folder["id"].(string)}, "approvalRequired": true}, 201), &policy)
	type catalogue struct {
		Connections []map[string]any `json:"connections"`
	}
	var cat catalogue
	f.decode(f.call(f.viewer, "GET", "/api/remote/connections", nil, 200), &cat)
	if len(cat.Connections) != 1 || cat.Connections[0]["access"] != "request" || cat.Connections[0]["canRequest"] != true {
		t.Fatalf("viewer catalogue %+v", cat.Connections)
	}
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)
	f.decode(f.call(f.operator, "GET", "/api/remote/connections", nil, 200), &cat)
	if len(cat.Connections) != 0 {
		t.Fatalf("operator sees %+v", cat.Connections)
	}
	ask := map[string]any{"connectionId": id, "minutes": 30, "reason": "Rotate the payment keys"}
	f.call(f.operator, "POST", "/api/remote/requests", ask, 404)
	f.call(f.operator, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "reason": "Emergency at the payment gateway", "breakGlass": true}, 404)

	// Requests wait for an approval workspace.
	f.call(f.viewer, "POST", "/api/remote/requests", ask, 409)
	ws := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "Access"}, 200), &ws)
	f.call(f.admin, "PUT", "/api/remote/access-settings", map[string]any{"approvalWorkspace": "not-a-workspace", "requestMaxMinutes": 240, "requestWaitHours": 24, "breakGlassMinutes": 60, "reviewDays": 90}, 400)
	f.call(f.admin, "PUT", "/api/remote/access-settings", map[string]any{"approvalWorkspace": ws["id"], "requestMaxMinutes": 240, "requestWaitHours": 24, "breakGlassMinutes": 60, "reviewDays": 90}, 200)
	f.call(f.viewer, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "minutes": 30, "reason": "short"}, 400)
	f.call(f.viewer, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "minutes": 9999, "reason": "Rotate the payment keys"}, 400)
	req := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/remote/requests", ask, 201), &req)
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)

	// The person asking cannot answer it (outside the approval workspace it
	// looks missing; DisallowSelf and permitApproval refuse it inside); an
	// administrator can.
	approval := req["approvalId"].(string)
	f.call(f.viewer, "POST", "/api/approvals/"+approval+"/approve", map[string]any{}, 404)
	f.call(f.admin, "POST", "/api/approvals/"+approval+"/approve", map[string]any{}, 200)
	var mine []map[string]any
	f.decode(f.call(f.viewer, "GET", "/api/remote/requests", nil, 200), &mine)
	if len(mine) != 1 || mine[0]["state"] != "approved" || mine[0]["active"] != true || mine[0]["canCancel"] != true {
		t.Fatalf("requests %+v", mine)
	}
	f.call(f.viewer, "GET", "/api/remote/requests?scope=all", nil, 403)
	term := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/terminals", launch, 201), &term)

	// Revoking the access ends the session at once.
	f.call(f.viewer, "POST", "/api/remote/requests/"+req["id"].(string)+"/revoke", map[string]any{"reason": "x"}, 403)
	f.call(f.admin, "POST", "/api/remote/requests/"+req["id"].(string)+"/revoke", map[string]any{"reason": "Done"}, 200)
	waitEnded(t, f, term["id"].(string))
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)

	// Expiry: an approved request past its time no longer opens anything.
	f.decode(f.call(f.viewer, "POST", "/api/remote/requests", ask, 201), &req)
	f.call(f.admin, "POST", "/api/approvals/"+req["approvalId"].(string)+"/approve", map[string]any{}, 200)
	f.decode(f.call(f.viewer, "POST", "/api/terminals", launch, 201), &term)
	if _, err := db.Exec(ctx, `UPDATE remote_access_requests SET expires_at=now()-interval '1 second' WHERE id::text=$1`, req["id"]); err != nil {
		t.Fatal(err)
	}
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)

	// Break-glass: refused until a policy allows it, then loud.
	f.call(f.viewer, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "reason": "Emergency at the payment gateway", "breakGlass": true}, 404)
	policy["breakGlass"] = true
	policy["principals"] = []string{"user:" + viewer}
	policy["folders"] = []string{folder["id"].(string)}
	policy["name"], policy["enabled"], policy["approvalRequired"] = "Payments JIT", true, true
	f.call(f.admin, "PUT", "/api/remote/policies/"+policy["id"].(string), policy, 200)
	// Break-glass needs a recent sign-in.
	if _, err := db.Exec(ctx, `UPDATE sessions SET authenticated_at=now()`); err != nil {
		t.Fatal(err)
	}
	f.call(f.viewer, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "reason": "too short", "breakGlass": true}, 400)
	glass := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "reason": "Emergency at the payment gateway", "breakGlass": true}, 201), &glass)
	f.decode(f.call(f.viewer, "POST", "/api/terminals", launch, 201), &term)
	var audited int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.breakglass' AND outcome='success'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("break-glass audited %d times: %v", audited, err)
	}
	f.call(f.viewer, "POST", "/api/remote/requests/"+glass["id"].(string)+"/review", map[string]any{"note": "fine"}, 403)
	var reviews map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/reviews", nil, 200), &reviews)
	if list, _ := reviews["breakGlass"].([]any); len(list) != 1 {
		t.Fatalf("reviews %+v", reviews)
	}
	f.call(f.admin, "POST", "/api/remote/requests/"+glass["id"].(string)+"/review", map[string]any{"note": "Checked the replay"}, 200)
	f.call(f.admin, "POST", "/api/remote/requests/"+glass["id"].(string)+"/review", map[string]any{"note": "again"}, 404)

	// A policy that does not allow the protocol refuses even break-glass.
	policy["protocols"] = []string{"rdp"}
	f.call(f.admin, "PUT", "/api/remote/policies/"+policy["id"].(string), policy, 200)
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)
	f.call(f.admin, "DELETE", "/api/remote/policies/"+policy["id"].(string), nil, 200)

	// Nothing here holds a secret, and every change is audited.
	for _, path := range []string{"/api/remote/requests?scope=all", "/api/remote/policies", "/api/remote/reviews", "/api/remote/access-settings"} {
		body := f.call(f.admin, "GET", path, nil, 200)
		for _, word := range []string{"password", "privatekey", "passphrase"} {
			if bytes.Contains(bytes.ToLower(body), []byte(word)) {
				t.Fatalf("%s mentions %s", path, word)
			}
		}
	}
	for _, action := range []string{"remote.policy.create", "remote.policy.update", "remote.policy.delete", "remote.access.settings", "remote.request.create",
		"remote.request.approve", "remote.request.revoke", "remote.breakglass.review"} {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil || n == 0 {
			t.Fatalf("%s not audited (%d, %v)", action, n, err)
		}
	}
}

// waitEnded waits for a terminal to stop running.
func waitEnded(t *testing.T, f *incidentFixture, terminal string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var list []map[string]any
		f.decode(f.call(f.admin, "GET", "/api/terminals", nil, 200), &list)
		running := false
		for _, x := range list {
			if x["id"] == terminal && strings.EqualFold(x["state"].(string), "running") {
				running = true
			}
		}
		if !running {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("terminal %s still runs", terminal)
}
