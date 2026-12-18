package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/workspaces"
)

// The AI2 security review (docs/MCP.md): approvers see and approve exactly
// what runs, AI approvals stay with their person, clients read only their
// own requests, workspace scopes keep to workspaces, losing the rights
// pauses clients, and OAuth cannot be filled or left to grow.
func TestAIClientsReview(t *testing.T) {
	f := newIncidentFixture(t)
	ctx := f.ctx
	db := f.app.AI.DB
	viewer, operator := f.ids["inc-viewer"], f.ids["inc-operator"]

	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/authentication/settings", nil, 200), &settings)
	base := strings.Replace(f.srv.URL, "127.0.0.1", "localhost", 1)
	settings["publicURL"] = base
	f.call(f.admin, "PUT", "/api/authentication/settings", settings, 200)

	send := func(token, method, path string, body any) (int, []byte) {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, f.srv.URL+path, r)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, data
	}
	type rpc struct {
		Result map[string]any
		Error  *struct {
			Code    int
			Message string
		}
	}
	mcp := func(token, method string, params any, want int) rpc {
		t.Helper()
		code, data := send(token, "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if code != want {
			t.Fatalf("%s: %d %s", method, code, data)
		}
		var out rpc
		_ = json.Unmarshal(data, &out)
		return out
	}
	names := func(token string) []string {
		t.Helper()
		var out []string
		tools, _ := mcp(token, "tools/list", nil, 200).Result["tools"].([]any)
		for _, x := range tools {
			out = append(out, x.(map[string]any)["name"].(string))
		}
		return out
	}
	call := func(token, tool string, args map[string]any) rpc {
		t.Helper()
		return mcp(token, "tools/call", map[string]any{"name": tool, "arguments": args}, 200)
	}
	text := func(r rpc) string {
		content, _ := r.Result["content"].([]any)
		if len(content) == 0 {
			return ""
		}
		s, _ := content[0].(map[string]any)["text"].(string)
		return s
	}
	type created struct{ ID, Key string }
	makeKey := func(body map[string]any) created {
		t.Helper()
		var k created
		f.decode(f.call(f.viewer, "POST", "/api/me/ai/keys", body, 201), &k)
		return k
	}
	type request struct {
		Request struct{ ID, ApprovalID, State string }
	}
	propose := func(token string, args map[string]any) request {
		t.Helper()
		r := call(token, "wmi_plans_propose", args)
		if r.Result["isError"] == true {
			t.Fatalf("propose: %s", text(r))
		}
		var req request
		_ = json.Unmarshal(mustJSON(r.Result["structuredContent"]), &req)
		return req
	}
	status := func(token, id string) (string, string) {
		t.Helper()
		var r rpc
		for range 50 {
			r = call(token, "wmi_requests_status", map[string]any{"request": id})
			sc, _ := r.Result["structuredContent"].(map[string]any)
			state, _ := sc["state"].(string)
			if state != "waiting" && state != "running" {
				e, _ := sc["error"].(string)
				return state, e + text(r)
			}
			time.Sleep(100 * time.Millisecond)
		}
		return "", text(r)
	}

	var role struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "AI clients", "rights": []string{"ai.use", "ai.connect"}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + viewer}, 200)
	f.call(f.admin, "POST", "/api/ai/permissions/preset", map[string]any{"layer": "instance", "preset": "operator", "apply": true, "reason": "Test", "version": rulesVersion(t, f)}, 200)
	pk := makeKey(map[string]any{"name": "Planner", "tier": "propose", "days": 1})

	// Item 1: a request too large to show in full is refused, naming the
	// limit; a normal one shows every argument, invisible characters made
	// visible.
	if r := call(pk.Key, "wmi_plans_propose", map[string]any{"title": "Big", "steps": "1. Big", "why": strings.Repeat("y", 33000)}); r.Result["isError"] != true || !strings.Contains(text(r), "32000") {
		t.Fatalf("an oversized request: %s", text(r))
	}
	req := propose(pk.Key, map[string]any{"title": "Rotate logs", "steps": "1. Rotate", "why": "Disk‮ full"})
	var ap struct{ Description, SourceName string }
	f.decode(f.call(f.viewer, "GET", "/api/approvals/"+req.Request.ApprovalID, nil, 200), &ap)
	if !strings.Contains(ap.Description, `"why": "Disk[U+202E] full"`) || strings.Contains(ap.Description, "‮") {
		t.Fatalf("the approval does not show the arguments as they run: %s", ap.Description)
	}

	// Item 8: another member of the workspace does not see an AI approval,
	// in lists or by ID; the person and administrators do.
	if _, err := db.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2::uuid,'admin','test') ON CONFLICT DO NOTHING`, workspaces.DefaultID, operator); err != nil {
		t.Fatal(err)
	}
	listed := func(c *http.Client) bool {
		var list []struct{ ID string }
		f.decode(f.call(c, "GET", "/api/approvals?state=all", nil, 200), &list)
		return slices.ContainsFunc(list, func(a struct{ ID string }) bool { return a.ID == req.Request.ApprovalID })
	}
	if listed(f.operator) || !listed(f.viewer) || !listed(f.admin) {
		t.Fatal("an AI approval is listed to the wrong people")
	}
	f.call(f.operator, "GET", "/api/approvals/"+req.Request.ApprovalID, nil, 404)

	// Item 10: another client of the same person cannot read the request.
	other := makeKey(map[string]any{"name": "Other", "tier": "read", "days": 1})
	if r := call(other.Key, "wmi_requests_status", map[string]any{"request": req.Request.ID}); r.Result["isError"] != true {
		t.Fatalf("another client read the request: %s", text(r))
	}

	// Item 1: the approval is checked against what was shown before it
	// runs: a changed description is refused.
	if _, err := db.Exec(ctx, `UPDATE approvals SET description=description||' ' WHERE id::text=$1`, req.Request.ApprovalID); err != nil {
		t.Fatal(err)
	}
	f.call(f.viewer, "POST", "/api/approvals/"+req.Request.ApprovalID+"/approve", map[string]any{}, 200)
	if state, msg := status(pk.Key, req.Request.ID); state != "failed" || !strings.Contains(msg, "shown") {
		t.Fatalf("a changed approval ran: %s %s", state, msg)
	}
	req = propose(pk.Key, map[string]any{"title": "Rotate logs", "steps": "1. Rotate", "why": "Disk"})
	f.call(f.viewer, "POST", "/api/approvals/"+req.Request.ApprovalID+"/approve", map[string]any{}, 200)
	if state, msg := status(pk.Key, req.Request.ID); state != "done" {
		t.Fatalf("an unchanged approval did not run: %s %s", state, msg)
	}

	// Item 11: a key limited to workspaces gets only workspace tools unless
	// Other Areas is on.
	scoped := makeKey(map[string]any{"name": "Scoped", "tier": "read", "days": 1, "workspaces": []string{workspaces.DefaultID}})
	got := names(scoped.Key)
	if slices.Contains(got, "wmi_alerts_list") || !slices.Contains(got, "wmi_requests_status") {
		t.Fatalf("workspace-limited key: %v", got)
	}
	wide := makeKey(map[string]any{"name": "Wide", "tier": "read", "days": 1, "workspaces": []string{workspaces.DefaultID}, "otherAreas": true})
	if !slices.Contains(names(wide.Key), "wmi_alerts_list") {
		t.Fatal("Other Areas on, but no alerts tool")
	}

	// Item 9: losing Connect AI Clients pauses the person's clients at the
	// next call; nothing is deleted, and they work again with the right.
	f.call(f.admin, "DELETE", "/api/iam/roles/"+role.ID+"/assignments/user:"+viewer, nil, 200)
	if code, data := send(other.Key, "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 403 || !strings.Contains(string(data), "paused") {
		t.Fatalf("a client worked without the rights: %d %s", code, data)
	}
	var view struct {
		Paused bool
		Keys   []struct{ ID string }
	}
	f.decode(f.call(f.viewer, "GET", "/api/ai/access", nil, 200), &view)
	if !view.Paused || len(view.Keys) == 0 {
		t.Fatalf("paused view: %+v", view)
	}
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + viewer}, 200)
	mcp(other.Key, "ping", nil, 200)

	// --- OAuth ---
	redirect := "http://127.0.0.1:9/callback"
	register := func(name string) (int, string) {
		code, data := send("", "POST", "/oauth/register", map[string]any{"client_name": name, "redirect_uris": []string{redirect}})
		var reg struct {
			ClientID string `json:"client_id"`
		}
		_ = json.Unmarshal(data, &reg)
		return code, reg.ClientID
	}
	code, clientID := register("Trusted Name")
	if code != 201 {
		t.Fatalf("register: %d", code)
	}
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authorize := func() *url.URL {
		t.Helper()
		q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "code_challenge": {challenge},
			"code_challenge_method": {"S256"}, "state": {"st"}, "scope": {"mcp:propose"}, "resource": {base + "/api/mcp"}}
		res, err := noFollow.Get(f.srv.URL + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		loc, _ := url.Parse(res.Header.Get("Location"))
		return loc
	}
	loc := authorize()
	var cr struct{ Client string }
	f.decode(f.call(f.viewer, "GET", "/api/me/ai/oauth/requests/"+loc.Query().Get("request"), nil, 200), &cr)
	if cr.Client != "Trusted Name (name chosen by the client)" {
		t.Fatalf("consent shows %q", cr.Client)
	}
	var back struct{ Redirect string }
	f.decode(f.call(f.viewer, "POST", "/api/me/ai/oauth/requests/"+loc.Query().Get("request")+"/approve", map[string]any{"tier": "propose"}, 200), &back)
	bu, _ := url.Parse(back.Redirect)
	res, err := http.PostForm(f.srv.URL+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {bu.Query().Get("code")}, "client_id": {clientID},
		"redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err != nil {
		t.Fatal(err)
	}
	var tok map[string]any
	_ = json.NewDecoder(res.Body).Decode(&tok)
	res.Body.Close()
	access, _ := tok["access_token"].(string)
	if access == "" {
		t.Fatalf("token: %v", tok)
	}
	// Item 13: the client's own name is marked wherever it appears.
	oreq := propose(access, map[string]any{"title": "From OAuth", "steps": "1. Look"})
	f.decode(f.call(f.viewer, "GET", "/api/approvals/"+oreq.Request.ApprovalID, nil, 200), &ap)
	if !strings.Contains(ap.SourceName, "(name chosen by the client)") || !strings.Contains(ap.Description, "(name chosen by the client)") {
		t.Fatalf("approval names the client as %q", ap.SourceName)
	}
	var audited string
	_ = db.QueryRow(ctx, `SELECT details::text FROM audit WHERE action='ai.mcp.call' ORDER BY id DESC LIMIT 1`).Scan(&audited)
	if !strings.Contains(audited, "name chosen by the client") {
		t.Fatalf("audit: %s", audited)
	}
	var grants struct {
		Grants []struct {
			Client      string
			ClientNamed bool
		}
	}
	f.decode(f.call(f.viewer, "GET", "/api/ai/access", nil, 200), &grants)
	if len(grants.Grants) == 0 || !grants.Grants[0].ClientNamed {
		t.Fatalf("access list: %+v", grants)
	}

	// Item 4: administrators list and delete OAuth clients; deleting one
	// revokes its grants at once.
	var all struct {
		Clients []struct{ ID, Kind string }
	}
	f.decode(f.call(f.admin, "GET", "/api/ai/access?all=1", nil, 200), &all)
	if !slices.ContainsFunc(all.Clients, func(c struct{ ID, Kind string }) bool { return c.ID == clientID }) {
		t.Fatal("the client is not listed")
	}
	f.call(f.viewer, "POST", "/api/ai/access/clients/"+clientID+"/delete", map[string]string{"reason": "Unknown"}, 403)
	f.call(f.admin, "POST", "/api/ai/access/clients/"+clientID+"/delete", map[string]string{}, 400)
	f.call(f.admin, "POST", "/api/ai/access/clients/"+clientID+"/delete", map[string]string{"reason": "Unknown client"}, 200)
	if code, _ := send(access, "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 401 {
		t.Fatalf("a deleted client's token: %d", code)
	}

	// Item 4: one address cannot fill the client or pending caps.
	for i := range 25 {
		if _, err := db.Exec(ctx, `INSERT INTO ai_oauth_clients(id,kind,name,address,created_at) VALUES($1,'registered','Filler','127.0.0.1',now())`, fmt.Sprintf("wmic_fill%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := register("One Too Many"); code != 429 {
		t.Fatalf("an address filled the client cap: %d", code)
	}
	_, live := db.Exec(ctx, `UPDATE ai_oauth_clients SET address='192.0.2.1' WHERE id LIKE 'wmic_fill%'`)
	if live != nil {
		t.Fatal(live)
	}
	code, clientID = register("Pending Test")
	if code != 201 {
		t.Fatalf("register: %d", code)
	}
	for i := range 30 {
		if _, err := db.Exec(ctx, `INSERT INTO ai_oauth_requests(id,client_id,redirect_uri,challenge,resource,expires_at,address) VALUES($1,$2,$3,'c','r',now()+interval '10 minutes','127.0.0.1')`,
			fmt.Sprintf("fill%02d", i), clientID, redirect); err != nil {
			t.Fatal(err)
		}
	}
	if loc := authorize(); loc.Query().Get("error") != "temporarily_unavailable" {
		t.Fatalf("an address filled the pending cap: %s", loc)
	}

	// Item 4: the sweep removes registered clients no one approved within
	// a day, expired requests, codes and tokens, and old revoked grants.
	if _, err := db.Exec(ctx, `UPDATE ai_oauth_clients SET created_at=now()-interval '25 hours' WHERE id LIKE 'wmic_fill%';
UPDATE ai_oauth_requests SET expires_at=now()-interval '2 days' WHERE id LIKE 'fill%';
UPDATE ai_oauth_grants SET revoked_at=now()-interval '31 days' WHERE revoked_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if err := f.app.AI.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	var fillers, pending, oldGrants int
	_ = db.QueryRow(ctx, `SELECT (SELECT count(*) FROM ai_oauth_clients WHERE id LIKE 'wmic_fill%'),(SELECT count(*) FROM ai_oauth_requests WHERE id LIKE 'fill%'),
 (SELECT count(*) FROM ai_oauth_grants WHERE revoked_at IS NOT NULL)`).Scan(&fillers, &pending, &oldGrants)
	if fillers != 0 || pending != 0 || oldGrants != 0 {
		t.Fatalf("after the sweep: %d unused clients, %d requests, %d old grants", fillers, pending, oldGrants)
	}
}
