package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

// TestHTTPRoutes serves HTTP routes through the server with real Deno:
// sync, async and streaming routes; webhook tokens scoped to a route,
// signatures and signed-in users; path parameters, query and body mapped
// to arguments, a preprocessor, the whole request as one argument and a
// raw response; static files in a sandbox; the webhook endpoints of an
// Action and a Flow with input checks; and the event streams of an
// execution and a Flow run.
func TestHTTPRoutes(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "routes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{18}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	admin, anonymous := &http.Client{Jar: jar}, &http.Client{}
	send := func(c *http.Client, method, p string, body []byte, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(body))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res, data
	}
	call := func(c *http.Client, method, p string, body any, want int, headers ...map[string]string) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		h := map[string]string{}
		if len(headers) > 0 {
			h = headers[0]
		}
		res, data := send(c, method, p, b, h)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	action := func(name, script string) string {
		return id(call(admin, "POST", "/api/actions", map[string]any{"name": name, "script": script}, 200))
	}
	route := func(in map[string]any, want int) string {
		t.Helper()
		if _, ok := in["enabled"]; !ok {
			in["enabled"] = true
		}
		return id(call(admin, "POST", "/api/http-routes", in, want))
	}
	token := func(name string, scopes ...string) string {
		var tk struct{ Token string }
		json.Unmarshal(call(admin, "POST", "/api/webhook-tokens", map[string]any{"name": name, "scopes": scopes}, 201), &tk)
		return tk.Token
	}
	bearer := func(tk string) map[string]string { return map[string]string{"Authorization": "Bearer " + tk} }
	jobState := func(job string) string {
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var state string
			db.QueryRow(ctx, `SELECT state FROM jobs WHERE id::text=$1`, job).Scan(&state)
			if state != "pending" && state != "running" {
				return state
			}
		}
		return "timeout"
	}

	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "route-admin", "password": "route-admin-password", "setupToken": "setup"}, 200)
	echo := action("echo", "export function main(name: string, id: string = \"none\", page: string = \"1\") {\n  return { hello: name, id, page };\n}\n")
	pre := action("pre", "export function main(request: { headers: Record<string, string>; params: Record<string, string> }) {\n  return { name: request.headers[\"x-user\"], id: request.params.id };\n}\n")
	whole := action("whole", "export function main(req: { method: string; query: Record<string, string> }) {\n  return req.method + \" \" + req.query.q;\n}\n")
	raws := action("raw", "export function main() {\n  return { status: 201, headers: { \"x-made\": \"yes\" }, body: \"made\" };\n}\n")
	streamer := action("streamer", "export function main() {\n  console.log(\"thinking\");\n  console.log('WMI_EVENT {\"type\":\"token\",\"text\":\"Hel\"}');\n  console.log('WMI_EVENT {\"type\":\"tool\",\"name\":\"search\"}');\n  return { done: true };\n}\n")
	flow := id(call(admin, "POST", "/api/flows", map[string]any{"name": "sum", "definition": map[string]any{
		"schema": map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number"}}, "required": []string{"a"}},
		"value": map[string]any{"modules": []any{
			map[string]any{"id": "add", "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main(a: number) { return a + 1; }",
				"input_transforms": map[string]any{"a": map[string]any{"type": "javascript", "expr": "flow_input.a"}}}},
		}},
	}}, 200))

	// Paths are checked, and a method and path belong to one route.
	route(map[string]any{"name": "bad", "method": "POST", "path": "/a/../b", "actionId": echo}, 400)
	route(map[string]any{"name": "bad", "method": "POST", "path": "/a", "actionId": echo, "flowId": flow}, 400)
	orders := route(map[string]any{"name": "orders", "method": "POST", "path": "/orders/:id", "actionId": echo, "mode": "sync", "auth": "token"}, 200)
	route(map[string]any{"name": "again", "method": "POST", "path": "/Orders/:id", "actionId": echo}, 409)

	// A token scoped to the route; query, path and body become arguments.
	scoped, other := token("orders", "route:"+orders), token("other", "action:"+echo)
	call(anonymous, "POST", "/r/orders/7", map[string]any{"name": "Ada"}, 401)
	call(anonymous, "POST", "/r/orders/7", map[string]any{"name": "Ada"}, 401, bearer(other))
	var got map[string]any
	json.Unmarshal(call(anonymous, "POST", "/r/orders/7?page=2", map[string]any{"name": "Ada"}, 200, bearer(scoped)), &got)
	if got["hello"] != "Ada" || got["id"] != "7" || got["page"] != "2" {
		t.Fatalf("orders route returned %v", got)
	}
	call(anonymous, "POST", "/r/orders/7?token="+scoped, map[string]any{"name": 5}, 400)
	call(anonymous, "POST", "/r/nowhere", nil, 404)

	// A preprocessor maps the request; the whole request as one argument.
	route(map[string]any{"name": "hello", "method": "GET", "path": "/hello/:id", "actionId": echo, "mode": "sync", "auth": "none", "preprocessorId": pre}, 200)
	json.Unmarshal(call(anonymous, "GET", "/r/hello/9", nil, 200, map[string]string{"X-User": "Grace"}), &got)
	if got["hello"] != "Grace" || got["id"] != "9" {
		t.Fatalf("preprocessed route returned %v", got)
	}
	route(map[string]any{"name": "whole", "method": "ANY", "path": "/whole", "actionId": whole, "mode": "sync", "auth": "none", "requestArg": "req"}, 200)
	if s := string(call(anonymous, "PATCH", "/r/whole?q=x", nil, 200)); s != `"PATCH x"` {
		t.Fatalf("whole request route returned %s", s)
	}
	route(map[string]any{"name": "raw", "method": "GET", "path": "/raw", "actionId": raws, "mode": "sync", "auth": "none", "rawResponse": true}, 200)
	res, body := send(anonymous, "GET", "/r/raw", nil, nil)
	if res.StatusCode != 201 || res.Header.Get("X-Made") != "yes" || string(body) != "made" {
		t.Fatalf("raw response %d %v %s", res.StatusCode, res.Header, body)
	}

	// A signed, asynchronous route.
	hook := route(map[string]any{"name": "signed", "method": "POST", "path": "/signed", "actionId": echo, "mode": "async", "auth": "signature"}, 200)
	var sec struct{ Secret string }
	json.Unmarshal(call(admin, "POST", "/api/http-routes/"+hook+"/secret", nil, 200), &sec)
	payload := []byte(`{"name":"Linus"}`)
	mac := hmac.New(sha256.New, []byte(sec.Secret))
	mac.Write(payload)
	if r, _ := send(anonymous, "POST", "/r/signed", payload, map[string]string{"X-Hub-Signature-256": "sha256=00"}); r.StatusCode != 401 {
		t.Fatalf("bad signature: %d", r.StatusCode)
	}
	res, body = send(anonymous, "POST", "/r/signed", payload, map[string]string{"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))})
	var acc struct{ JobID string }
	json.Unmarshal(body, &acc)
	if res.StatusCode != 202 || acc.JobID == "" || jobState(acc.JobID) != "succeeded" {
		t.Fatalf("signed route %d %s", res.StatusCode, body)
	}

	// Signed-in users only.
	route(map[string]any{"name": "mine", "method": "POST", "path": "/mine", "actionId": echo, "mode": "sync", "auth": "user"}, 200)
	call(anonymous, "POST", "/r/mine", map[string]any{"name": "x"}, 401)
	call(admin, "POST", "/r/mine", map[string]any{"name": "me"}, 200)

	// Streaming: output, structured events and the result.
	route(map[string]any{"name": "stream", "method": "GET", "path": "/stream", "actionId": streamer, "mode": "stream", "auth": "none"}, 200)
	res, body = send(anonymous, "GET", "/r/stream", nil, nil)
	stream := string(body)
	if res.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(stream, "event: output") || !strings.Contains(stream, `"text":"Hel"`) ||
		!strings.Contains(stream, `event: event`+"\n"+`data: {"name":"search","type":"tool"}`) || !strings.Contains(stream, `event: result`+"\n"+`data: {"result":{"done":true},"state":"succeeded"}`) {
		t.Fatalf("stream %s", stream)
	}

	// Static files, sandboxed.
	site := route(map[string]any{"name": "site", "method": "GET", "path": "/site", "kind": "static", "auth": "none"}, 200)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	call(admin, "PUT", "/api/http-routes/"+site+"/files", map[string]any{"files": []map[string]any{{"path": "../x", "content": b64("x")}}}, 400)
	call(admin, "PUT", "/api/http-routes/"+site+"/files", map[string]any{"files": []map[string]any{
		{"path": "index.html", "content": b64("<h1>Site</h1>")}, {"path": "js/app.js", "content": b64("console.log(1)")}}}, 200)
	res, body = send(anonymous, "GET", "/r/site", nil, nil)
	if res.StatusCode != 200 || string(body) != "<h1>Site</h1>" || !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("static index %d %s %v", res.StatusCode, body, res.Header)
	}
	if res, _ = send(anonymous, "GET", "/r/site/js/app.js", nil, nil); !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("static script %v", res.Header)
	}
	call(anonymous, "GET", "/r/site/missing.css", nil, 404)

	// Webhook endpoints of an Action and a Flow, with input checks.
	call(anonymous, "POST", "/hooks/actions/"+echo+"/wait", map[string]any{"name": "Ken"}, 401, bearer(scoped))
	json.Unmarshal(call(anonymous, "POST", "/hooks/actions/"+echo+"/wait", map[string]any{"name": "Ken"}, 200, bearer(other)), &got)
	if got["hello"] != "Ken" {
		t.Fatalf("action endpoint returned %v", got)
	}
	call(anonymous, "POST", "/hooks/actions/"+echo, map[string]any{}, 400, bearer(other))
	all := token("all", "*")
	call(anonymous, "POST", "/hooks/flows/"+flow, map[string]any{}, 400, bearer(all))
	var started struct{ JobID, FlowRunID string }
	json.Unmarshal(call(anonymous, "POST", "/hooks/flows/"+flow, map[string]any{"a": 41}, 202, bearer(all)), &started)
	if started.FlowRunID == "" || jobState(started.JobID) != "succeeded" {
		t.Fatalf("flow endpoint %+v", started)
	}
	if s := string(call(anonymous, "POST", "/hooks/flows/"+flow+"/wait", map[string]any{"a": 1}, 200, bearer(all))); s != "2" {
		t.Fatalf("flow endpoint result %s", s)
	}

	// Event streams of an execution and a Flow run.
	res, body = send(admin, "GET", "/api/jobs/"+acc.JobID+"/events", nil, nil)
	if !strings.Contains(string(body), "event: result") || !strings.Contains(string(body), `"hello":"Linus"`) {
		t.Fatalf("job events %s", body)
	}
	res, body = send(admin, "GET", "/api/flow-runs/"+started.JobID+"/events", nil, nil)
	if !strings.Contains(string(body), "event: step") || !strings.Contains(string(body), `"path":"add"`) || !strings.Contains(string(body), `"result":42`) {
		t.Fatalf("flow events %s", body)
	}
	call(anonymous, "GET", "/api/jobs/"+acc.JobID+"/events", nil, 401)

	var tokens []struct {
		ID       string
		LastUsed *time.Time
	}
	json.Unmarshal(call(admin, "GET", "/api/webhook-tokens", nil, 200), &tokens)
	if len(tokens) != 3 || tokens[0].LastUsed == nil {
		t.Fatalf("tokens %+v", tokens)
	}
	call(admin, "DELETE", "/api/webhook-tokens/"+tokens[0].ID, nil, 200)
	call(anonymous, "POST", "/hooks/flows/"+flow, map[string]any{"a": 1}, 401, bearer(all))
}
