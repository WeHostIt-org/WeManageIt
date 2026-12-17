package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/terminal"
)

// rawCall makes a request and returns its status and body, for checks that
// run at once or accept more than one status.
func rawCall(f *incidentFixture, c *http.Client, method, path string, body any) (int, string) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, bytes.NewReader(b))
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

// TestRemoteAccessReviewFixes holds the fixes from the RA3 security review
// against the full server: a policy on the Servers folder holds terminals
// opened from the Terminals page; break-glass and waiting requests keep
// their limits when sent at once; break-glass needs a recent sign-in and is
// refused for Everyone or without a scope; every set of approvers must
// answer; approver groups are chosen by ID and a missing one refuses the
// request; approved access ends when its connection changes; an
// administrator may cancel a waiting request; and the alert leaves the
// outbox.
func TestRemoteAccessReviewFixes(t *testing.T) {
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
	var admin string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewer, "kind": "server", "target": agentEnv,
		"level": "execute", "specific": []string{"terminal"}}, 200)
	page := map[string]any{"environmentId": agentEnv, "target": "server"}
	term := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/terminals", page, 201), &term)

	// 1. A policy on the Servers folder holds the Terminals page too: the
	// refusal names the connection to request, and the open terminal ends.
	servers := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "Servers JIT", "enabled": true, "principals": []string{"user:" + viewer},
		"folders": []string{"servers"}, "approvalRequired": true, "breakGlass": true}, 201), &servers)
	st, body := rawCall(f, f.viewer, "POST", "/api/terminals", page)
	if st != 403 || !strings.Contains(body, `"requestConnection":"server:`+agentEnv+`"`) {
		t.Fatalf("Terminals page under an approval policy: %d %s", st, body)
	}
	f.app.Terminals.Live.Revalidate(ctx)
	waitEnded(t, f, term["id"].(string))

	// 7. Break-glass needs a recent sign-in.
	glass := map[string]any{"connectionId": "server:" + agentEnv, "reason": "Emergency at the payment gateway", "breakGlass": true}
	if _, err := db.Exec(ctx, `UPDATE sessions SET authenticated_at=now()-interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if st, body := rawCall(f, f.viewer, "POST", "/api/remote/requests", glass); st != 403 || !strings.Contains(body, `"stepUp":true`) {
		t.Fatalf("break-glass without a recent sign-in: %d %s", st, body)
	}
	if _, err := db.Exec(ctx, `UPDATE sessions SET authenticated_at=now()`); err != nil {
		t.Fatal(err)
	}

	// 2. Twelve break-glass uses at once: exactly the daily limit of three.
	var wg sync.WaitGroup
	codes := make([]int, 12)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = rawCall(f, f.viewer, "POST", "/api/remote/requests", glass)
		}()
	}
	wg.Wait()
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM remote_access_requests WHERE break_glass`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("break-glass uses after 12 at once: %d (%v), statuses %v", n, err, codes)
	}
	// The terminal opens on break-glass, and the alert leaves the outbox.
	f.decode(f.call(f.viewer, "POST", "/api/terminals", page, 201), &term)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var waiting int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM remote_access_requests WHERE break_glass AND alert_sent_at IS NULL`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d break-glass alerts still in the outbox", waiting)
		}
		time.Sleep(200 * time.Millisecond)
	}
	f.call(f.admin, "DELETE", "/api/remote/policies/"+servers["id"].(string), nil, 200)

	// 8. Break-glass is not saved for Everyone or without a scope.
	var everyone string
	if err := db.QueryRow(ctx, `SELECT id::text FROM iam_groups WHERE everyone`).Scan(&everyone); err == nil {
		f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "All", "principals": []string{"group:" + everyone}, "folders": []string{"servers"}, "breakGlass": true}, 400)
	}
	f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "No scope", "principals": []string{"user:" + viewer}, "breakGlass": true}, 400)

	// 6. Approver groups are chosen by ID in the approval workspace.
	ws := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "Access"}, 200), &ws)
	wsID := ws["id"].(string)
	f.call(f.admin, "PUT", "/api/remote/access-settings", map[string]any{"approvalWorkspace": wsID, "requestMaxMinutes": 240, "requestWaitHours": 24, "breakGlassMinutes": 60, "reviewDays": 90}, 200)
	if _, err := db.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2::uuid,'admin','inc-admin') ON CONFLICT DO NOTHING`, wsID, admin); err != nil {
		t.Fatal(err)
	}
	group := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/workspaces/"+wsID+"/groups", map[string]any{"name": "DBA", "members": []string{admin}}, 200), &group)
	folder := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "Payments"}, 201), &folder)
	conn := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Payments Shell", "environmentId": agentEnv, "folderId": folder["id"]}, 201), &conn)
	id := conn["id"].(string)
	launch := map[string]any{"connectionId": id, "environmentId": agentEnv, "target": "server"}
	scope := []string{folder["id"].(string)}
	f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "By name", "principals": []string{"user:" + viewer}, "folders": scope, "approvalRequired": true, "approverGroups": []string{"DBA"}}, 400)
	byGroup := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "DBA approves", "enabled": true, "principals": []string{"user:" + viewer},
		"folders": scope, "approvalRequired": true, "approverGroups": []string{group["id"].(string)}}, 201), &byGroup)
	f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "Admins approve", "enabled": true, "principals": []string{"user:" + viewer},
		"folders": scope, "approvalRequired": true}, 201)

	// 3. Each set of approvers answers: one answer is not enough.
	ask := map[string]any{"connectionId": id, "minutes": 30, "reason": "Rotate the payment keys"}
	req := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/remote/requests", ask, 201), &req)
	ids, _ := req["approvalIds"].([]any)
	if len(ids) != 2 {
		t.Fatalf("approvals %+v", req)
	}
	f.call(f.admin, "POST", "/api/approvals/"+ids[0].(string)+"/approve", map[string]any{}, 200)
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)
	f.call(f.admin, "POST", "/api/approvals/"+ids[1].(string)+"/approve", map[string]any{}, 200)
	f.decode(f.call(f.viewer, "POST", "/api/terminals", launch, 201), &term)

	// 5. The connection changes after approval: the access no longer counts
	// and the open session ends.
	if _, err := db.Exec(ctx, `UPDATE remote_connections SET login='root' WHERE id::text=$1`, id); err != nil {
		t.Fatal(err)
	}
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)
	f.app.Terminals.Live.Revalidate(ctx)
	waitEnded(t, f, term["id"].(string))

	// 12. An administrator cancels someone's waiting request.
	f.decode(f.call(f.viewer, "POST", "/api/remote/requests", ask, 201), &req)
	f.call(f.admin, "POST", "/api/remote/requests/"+req["id"].(string)+"/cancel", map[string]any{"reason": "Not needed"}, 200)
	var state string
	if err := db.QueryRow(ctx, `SELECT state FROM remote_access_requests WHERE id::text=$1`, req["id"]).Scan(&state); err != nil || state != "cancelled" {
		t.Fatalf("cancelled request is %q (%v)", state, err)
	}

	// 2. Waiting requests keep their limit when sent at once.
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = rawCall(f, f.viewer, "POST", "/api/remote/requests", ask)
		}()
	}
	wg.Wait()
	if err := db.QueryRow(ctx, `SELECT count(*) FROM remote_access_requests WHERE state='pending' AND NOT break_glass`).Scan(&n); err != nil || n > 5 {
		t.Fatalf("waiting requests after 12 at once: %d (%v), statuses %v", n, err, codes)
	}

	// 6. A missing approver group refuses the request: no fallback, and the
	// policy shows it.
	if _, err := db.Exec(ctx, `DELETE FROM workspace_groups WHERE id::text=$1`, group["id"]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE remote_access_requests SET state='cancelled' WHERE state='pending'`); err != nil {
		t.Fatal(err)
	}
	f.call(f.viewer, "POST", "/api/remote/requests", ask, 409)
	var policies []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/policies", nil, 200), &policies)
	found := false
	for _, p := range policies {
		if p["id"] == byGroup["id"] {
			missing, _ := p["missing"].([]any)
			found = len(missing) > 0
		}
	}
	if !found {
		t.Fatalf("the policy with a missing group does not show it: %+v", policies)
	}
}
