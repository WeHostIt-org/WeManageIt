package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestFlowTriggers serves graph Flows' Webhook and Form nodes through the
// server: routes synced on save and read-only on the Routes API, path
// clashes as save problems, answering at once, with the result, or with a
// Respond to Webhook node while the run carries on; forms and their
// checked fields; test events; and routes going with their Flow.
func TestFlowTriggers(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "flowtrig_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{21}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	admin, anonymous := &http.Client{Jar: jar}, &http.Client{}
	call := func(c *http.Client, method, p string, body any, want int) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	decode := func(b []byte) map[string]any {
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		return v
	}
	edge := func(id, from, to string) map[string]any {
		return map[string]any{"id": id, "source": from, "target": to}
	}
	save := func(name string, nodes []map[string]any, edges []map[string]any, want int) map[string]any {
		t.Helper()
		return decode(call(admin, "POST", "/api/flows", map[string]any{"name": name, "kind": "graph",
			"graph": map[string]any{"nodes": nodes, "edges": edges}}, want))
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "trig-admin", "password": "trig-admin-password", "setupToken": "setup"}, 200)

	// Respond to Webhook answers while the run goes on to a wait.
	respondFlow := save("respond", []map[string]any{
		{"id": "hook", "name": "Hook", "type": "trigger.webhook", "parameters": map[string]any{"method": "POST", "path": "/orders/:id", "auth": "none", "respond": "respondNode"}},
		{"id": "code", "name": "Code", "type": "core.code", "parameters": map[string]any{"code": `return {id: $json.params.id, total: $json.body.qty * 2, agent: $json.headers["user-agent"] ? "set" : "none", auth: $json.headers.authorization || "hidden"};`}},
		{"id": "reply", "name": "Reply", "type": "core.respond", "parameters": map[string]any{"status": 201.0, "headers": []any{map[string]any{"name": "X-Order", "value": "{{ $json.id }}"}}}},
		{"id": "wait", "name": "Wait", "type": "core.wait", "parameters": map[string]any{"amount": 1.0, "unit": "seconds"}},
	}, []map[string]any{edge("e1", "hook", "code"), edge("e2", "code", "reply"), edge("e3", "reply", "wait")}, 200)
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/r/orders/7", strings.NewReader(`{"qty": 3}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret-value")
	started := time.Now()
	res, err := anonymous.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	got := decode(body)
	if res.StatusCode != 201 || res.Header.Get("X-Order") != "7" || got["id"] != "7" || got["total"] != 6.0 || got["auth"] != "hidden" {
		t.Fatalf("respond: %d %v %s", res.StatusCode, res.Header, body)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("the response waited for the run: %s", time.Since(started))
	}

	// The route is the Flow's: read-only on the Routes API.
	var routes []map[string]any
	_ = json.Unmarshal(call(admin, "GET", "/api/http-routes", nil, 200), &routes)
	if len(routes) != 1 || routes[0]["nodeId"] != "hook" || routes[0]["surface"] != "r" {
		t.Fatalf("routes: %v", routes)
	}
	routeID := routes[0]["id"].(string)
	call(admin, "PUT", "/api/http-routes/"+routeID, map[string]any{"name": "x", "method": "POST", "path": "/x", "flowId": respondFlow["id"], "version": 1}, 409)
	call(admin, "DELETE", "/api/http-routes/"+routeID, map[string]any{"version": 1}, 409)

	// Another Flow cannot take the path; the problem names the node.
	clash := decode(call(admin, "POST", "/api/flows", map[string]any{"name": "clash", "kind": "graph", "graph": map[string]any{"nodes": []map[string]any{
		{"id": "h", "name": "Other Hook", "type": "trigger.webhook", "parameters": map[string]any{"method": "ANY", "path": "/orders/:n", "auth": "none"}},
	}}}, 400))
	if !strings.Contains(clash["error"].(string), "Other Hook") {
		t.Fatalf("clash: %v", clash)
	}

	// Answering at once, with a token; and with the result.
	save("ping", []map[string]any{
		{"id": "hook", "name": "Hook", "type": "trigger.webhook", "parameters": map[string]any{"method": "GET", "path": "/ping", "auth": "token", "respond": "immediately", "responseCode": 200.0}},
	}, nil, 200)
	call(anonymous, "GET", "/r/ping", nil, 401)
	save("sum", []map[string]any{
		{"id": "hook", "name": "Hook", "type": "trigger.webhook", "parameters": map[string]any{"method": "POST", "path": "/sum", "auth": "none", "respond": "whenFinished"}},
		{"id": "code", "name": "Code", "type": "core.code", "parameters": map[string]any{"code": `return {sum: $json.body.a + $json.body.b};`}},
	}, []map[string]any{edge("e1", "hook", "code")}, 200)
	if out := string(call(anonymous, "POST", "/r/sum", map[string]any{"a": 2, "b": 3}, 200)); !strings.Contains(out, `"sum":5`) {
		t.Fatalf("when finished: %s", out)
	}

	// Forms: the page's definition, checked fields, the message.
	formFlow := save("access", []map[string]any{
		{"id": "form", "name": "Form", "type": "trigger.form", "parameters": map[string]any{"path": "/access-request", "title": "Request Access",
			"form":    map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "days": map[string]any{"type": "number", "default": 7}}, "required": []string{"name"}},
			"message": "Thanks; we will be in touch."}},
		{"id": "code", "name": "Code", "type": "core.code", "parameters": map[string]any{"code": `return {who: $json.name, days: $json.days, when: !!$json.submittedAt, extra: $json.extra || "dropped"};`}},
	}, []map[string]any{edge("e1", "form", "code")}, 200)
	info := decode(call(anonymous, "GET", "/hooks/forms/access-request", nil, 200))
	if info["title"] != "Request Access" || info["buttonLabel"] != "Submit" || info["signIn"] != false {
		t.Fatalf("form info: %v", info)
	}
	call(anonymous, "POST", "/form/access-request", map[string]any{"days": 3}, 400)
	sent := decode(call(anonymous, "POST", "/form/access-request", map[string]any{"name": "Ada", "extra": "x"}, 200))
	if sent["message"] != "Thanks; we will be in touch." || sent["flowRunId"] == "" {
		t.Fatalf("form submit: %v", sent)
	}
	job := sent["jobId"].(string)
	var state string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		db.QueryRow(ctx, `SELECT state FROM jobs WHERE id::text=$1`, job).Scan(&state)
		if state != "pending" && state != "running" {
			break
		}
	}
	runOut := string(call(admin, "GET", "/api/flow-runs/"+job+"/nodes/code", nil, 200))
	if state != "succeeded" || !strings.Contains(runOut, `"who":"Ada"`) || !strings.Contains(runOut, `"days":7`) || !strings.Contains(runOut, `"extra":"dropped"`) {
		t.Fatalf("form run %s: %s", state, runOut)
	}
	call(anonymous, "GET", "/hooks/forms/nowhere", nil, 404)

	// Test events: one request is kept for the Builder, and no run starts.
	before := 0
	db.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&before)
	call(anonymous, "POST", "/r/test/orders/5", map[string]any{"qty": 1}, 404)
	listen := decode(call(admin, "POST", "/api/flows/"+respondFlow["id"].(string)+"/nodes/hook/listen", nil, 200))
	if listen["listening"] != true || listen["testUrl"] != "/r/test/orders/:id" {
		t.Fatalf("listen: %v", listen)
	}
	call(anonymous, "POST", "/r/test/orders/5", map[string]any{"qty": 1}, 200)
	listen = decode(call(admin, "GET", "/api/flows/"+respondFlow["id"].(string)+"/nodes/hook/listen", nil, 200))
	item, _ := listen["item"].(map[string]any)
	if listen["listening"] != false || item == nil || item["params"].(map[string]any)["id"] != "5" {
		t.Fatalf("test event: %v", listen)
	}
	after := 0
	db.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&after)
	if after != before {
		t.Fatalf("a test event started a run: %d jobs, then %d", before, after)
	}

	// A Form node listens for a test submission from its test form.
	call(anonymous, "POST", "/form/access-request?test=1", map[string]any{"name": "Grace"}, 409)
	listen = decode(call(admin, "POST", "/api/flows/"+formFlow["id"].(string)+"/nodes/form/listen", nil, 200))
	if listen["listening"] != true || listen["testUrl"] != "/form/access-request?test=1" {
		t.Fatalf("form listen: %v", listen)
	}
	call(anonymous, "POST", "/form/access-request?test=1", map[string]any{"name": "Grace"}, 200)
	call(anonymous, "POST", "/form/access-request?test=1", map[string]any{"name": "Again"}, 409)
	formRaw := call(admin, "GET", "/api/flows/"+formFlow["id"].(string)+"/nodes/form/listen", nil, 200)
	if !strings.Contains(string(formRaw), `"Grace"`) || !strings.Contains(string(formRaw), `"listening":false`) {
		t.Fatalf("form test submission: %s", formRaw)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&after)
	if after != before {
		t.Fatalf("a test submission started a run: %d jobs, then %d", before, after)
	}

	// Deleting the Flow takes its routes; its form is gone.
	call(admin, "DELETE", "/api/flows/"+formFlow["id"].(string), map[string]any{"version": formFlow["version"]}, 200)
	call(anonymous, "GET", "/hooks/forms/access-request", nil, 404)
}
