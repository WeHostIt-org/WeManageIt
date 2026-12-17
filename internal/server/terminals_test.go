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

	"github.com/coder/websocket"
	"wemanageit/internal/cli"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
	"wemanageit/internal/terminal/dockertest"
)

// TestTerminals drives the terminals API and attach WebSocket against the
// full server, with container sessions on a fake engine running a real sh.
func TestTerminals(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	engine := dockertest.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "terminals_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Terminals.Direct = func(ctx context.Context, _ environments.Environment, _ *environments.TLSCredentials, spec terminal.Spec) (terminal.Session, error) {
		return terminal.DockerExec(ctx, &http.Client{}, engine.URL, spec)
	}
	startLeader(t, app)
	srv := httptest.NewServer(app)
	defer srv.Close()
	defer app.Terminals.Shutdown()

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	call := func(client *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	object := func(b []byte) map[string]any {
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return out
	}
	call(browser, "POST", "/api/auth/setup", map[string]string{"username": "term-admin", "password": "term-long-password", "setupToken": "setup"}, 200)
	key := object(call(browser, "POST", "/api/me/api-keys", map[string]any{"name": "cli", "role": "admin", "days": 1}, 201))["key"].(string)
	call(browser, "POST", "/api/users", map[string]string{"username": "term-viewer", "password": "viewer-long-password", "role": "viewer"}, 201)
	viewerJar, _ := cookiejar.New(nil)
	viewer := &http.Client{Jar: viewerJar}
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "term-viewer", "password": "viewer-long-password"}, 200)
	env := object(call(browser, "POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200))["id"].(string)

	// Validation and access.
	call(viewer, "GET", "/api/terminals", nil, 403)
	call(viewer, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web"}, 403)
	call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "server"}, 400)
	call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "../etc"}, 400)
	call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web", "shell": "bash -x"}, 400)
	call(browser, "POST", "/api/terminals", map[string]any{"environmentId": "00000000-0000-4000-8000-000000000000", "target": "container", "container": "web"}, 404)
	if msg := string(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "missing"}, 502)); !strings.Contains(msg, "No such container") {
		t.Fatal(msg)
	}

	// Named sessions; names are made unique.
	first := object(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "/web", "shell": "/bin/sh", "cols": 100, "rows": 30}, 201))
	second := object(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web"}, 201))
	if first["name"] != "web" || second["name"] != "web 2" || first["state"] != "running" || first["owner"] != "term-admin" || first["environment"] != "local" || second["shell"] != "auto" {
		t.Fatalf("sessions %v %v", first, second)
	}
	if cmd := engine.Last().Cmd; cmd[0] != "/bin/sh" || !strings.Contains(cmd[2], "exec bash;") {
		t.Fatalf("auto shell command %v", cmd)
	}
	id := first["id"].(string)

	// Programmatic execution in the session's shell.
	execute := func(command string, timeout int, want int) map[string]any {
		t.Helper()
		return object(call(browser, "POST", "/api/terminals/"+id+"/execute", map[string]any{"command": command, "timeoutSeconds": timeout}, want))
	}
	r := execute("cd /; echo hello; echo oops >&2", 0, 200)
	if r["output"] != "hello\noops\n" || r["exitCode"] != float64(0) || r["timedOut"] != false {
		t.Fatalf("execute: %#v", r)
	}
	if r = execute("pwd; false", 10, 200); r["output"] != "/\n" || r["exitCode"] != float64(1) {
		t.Fatalf("state and status: %#v", r)
	}
	if r = execute("sh -c 'exit 7'", 10, 200); r["exitCode"] != float64(7) {
		t.Fatalf("exit 7: %#v", r)
	}
	execute("echo one\necho two", 10, 400)
	execute("echo x", 601, 400)
	if r = execute("sleep 2; echo late", 1, 200); r["timedOut"] != true || r["exitCode"] != nil {
		t.Fatalf("timeout: %#v", r)
	}
	if r = execute("echo after", 10, 200); r["output"] != "after\n" {
		t.Fatalf("after timeout: %#v", r)
	}

	// Attach over WebSocket: browsers need a matching Origin, CLIs a bearer key.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/terminals/" + id + "/attach"
	cookies := func() string {
		var parts []string
		for _, c := range jar.Cookies(&url.URL{Scheme: "http", Host: strings.TrimPrefix(srv.URL, "http://"), Path: "/"}) {
			parts = append(parts, c.Name+"="+c.Value)
		}
		return strings.Join(parts, "; ")
	}
	dial := func(header http.Header, protocols []string, want int) *websocket.Conn {
		t.Helper()
		conn, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header, Subprotocols: protocols})
		if want == 101 {
			if err != nil {
				t.Fatal(err)
			}
			return conn
		}
		if err == nil || res == nil || res.StatusCode != want {
			t.Fatalf("attach: want %d, got %v %v", want, res, err)
		}
		return nil
	}
	browserHeader := http.Header{"Cookie": {cookies()}, "Origin": {srv.URL}}
	dial(http.Header{"Cookie": {cookies()}, "Origin": {"http://evil.example"}}, []string{"wmi.terminal.v1"}, 403)
	dial(http.Header{"Cookie": {cookies()}}, []string{"wmi.terminal.v1"}, 403)
	dial(browserHeader, nil, 400)
	read := func(conn *websocket.Conn, want string) string {
		t.Helper()
		var got strings.Builder
		readCtx, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		for !strings.Contains(got.String(), want) {
			kind, data, err := conn.Read(readCtx)
			if err != nil {
				t.Fatalf("waiting for %q: %v; got %q", want, err, got.String())
			}
			if kind == websocket.MessageBinary {
				got.Write(data)
			} else {
				got.WriteString("<control>" + string(data))
			}
		}
		return got.String()
	}
	one := dial(browserHeader, []string{"wmi.terminal.v1"}, 101)
	// The scrollback replays earlier output, including executed commands.
	read(one, "hello")
	two := dial(http.Header{"Authorization": {"Bearer " + key}}, []string{"wmi.terminal.v1"}, 101)
	read(two, "after")
	if info := object(call(browser, "GET", "/api/terminals/"+id, nil, 200)); info["attached"] != float64(2) {
		t.Fatalf("attached %v", info["attached"])
	}
	// Shared: input from one viewer reaches every viewer.
	one.Write(ctx, websocket.MessageBinary, []byte("echo shared-$((6*7))\n"))
	read(one, "shared-42")
	read(two, "shared-42")
	one.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":132,"rows":43}`))
	two.Close(websocket.StatusNormalClosure, "")
	deadline := time.Now().Add(5 * time.Second)
	for object(call(browser, "GET", "/api/terminals/"+id, nil, 200))["attached"] != float64(1) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(engine.Resizes, ","), "132x43") {
		t.Fatalf("resize not forwarded: %v", engine.Resizes)
	}

	// Detaching keeps the session; reattaching shows what happened meanwhile.
	one.Close(websocket.StatusNormalClosure, "")
	execute("echo while-away", 10, 200)
	three := dial(browserHeader, []string{"wmi.terminal.v1"}, 101)
	read(three, "while-away")
	three.Write(ctx, websocket.MessageBinary, []byte("exit 5\n"))
	if out := read(three, `"type":"exit"`); !strings.Contains(out, `"code":5`) {
		t.Fatalf("exit control: %s", out)
	}
	info := object(call(browser, "GET", "/api/terminals/"+id, nil, 200))
	if info["state"] != "exited" || info["exitCode"] != float64(5) {
		t.Fatalf("ended session %v", info)
	}
	execute("echo x", 10, 409)
	ended := dial(browserHeader, []string{"wmi.terminal.v1"}, 101)
	read(ended, "while-away")
	read(ended, `"code":5`)

	// Closing a session ends it for everyone.
	secondID := second["id"].(string)
	call(browser, "DELETE", "/api/terminals/"+secondID, nil, 200)
	call(browser, "DELETE", "/api/terminals/"+secondID, nil, 404)
	call(browser, "GET", "/api/terminals/"+secondID, nil, 404)

	// Settings: disabling container terminals closes them and blocks new ones.
	settings := object(call(browser, "GET", "/api/terminals/settings", nil, 200))
	if settings["serverEnabled"] != true || settings["containerEnabled"] != true || settings["idleMinutes"] != float64(480) {
		t.Fatalf("defaults %v", settings)
	}
	call(browser, "PUT", "/api/terminals/settings", map[string]any{"serverEnabled": true, "containerEnabled": true, "defaultShell": "sh -c", "idleMinutes": 60}, 400)
	call(browser, "PUT", "/api/terminals/settings", map[string]any{"serverEnabled": true, "containerEnabled": true, "defaultShell": "", "idleMinutes": 1}, 400)
	open := object(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web"}, 201))["id"].(string)
	call(browser, "PUT", "/api/terminals/settings", map[string]any{"serverEnabled": false, "containerEnabled": false, "defaultShell": "/bin/sh", "idleMinutes": 60}, 200)
	call(browser, "GET", "/api/terminals/"+open, nil, 404)
	if msg := string(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web"}, 403)); !strings.Contains(msg, "disabled container terminals") {
		t.Fatal(msg)
	}
	call(browser, "PUT", "/api/terminals/settings", map[string]any{"serverEnabled": true, "containerEnabled": true, "defaultShell": "/bin/sh", "idleMinutes": 60}, 200)
	idle := object(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web"}, 201))
	if idle["shell"] != "/bin/sh" {
		t.Fatalf("default shell not applied: %v", idle["shell"])
	}

	// The wmi CLI: one-shot and interactive exec, detaching, listing, closing.
	wmi := func(stdin string, args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string {
			return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": key, "WMI_CONFIG": t.TempDir() + "/cli.json"}[k]
		}}
		code := c.Run(ctx, args)
		return code, stdout.String(), stderr.String()
	}
	if code, out, errOut := wmi("", "exec", "local", "web", "--", "echo", "hi there", "it's"); code != 0 || out != "hi there it's\n" {
		t.Fatalf("exec: %d %q %q", code, out, errOut)
	}
	if code, _, _ := wmi("", "exec", "local", "web", "--", "sh", "-c", "exit 4"); code != 4 {
		t.Fatalf("exec exit status %d", code)
	}
	if code, out, errOut := wmi("echo interactive-$((2+3))\nexit 3\n", "exec", "local", "web"); code != 3 || !strings.Contains(out, "interactive-5") || !strings.Contains(errOut, "ended with exit code 3") {
		t.Fatalf("interactive exec: %d %q %q", code, out, errOut)
	}
	if strings.Contains(string(call(browser, "GET", "/api/terminals", nil, 200)), "web exec") {
		t.Fatal("exec terminals were not closed")
	}
	if code, _, errOut := wmi("", "ssh", "local"); code != 1 || !strings.Contains(errOut, "agent-managed server") {
		t.Fatalf("ssh to a direct engine: %d %q", code, errOut)
	}
	idleName := idle["name"].(string)
	if code, out, _ := wmi("", "terminals", "list"); code != 0 || !strings.Contains(out, idleName) || !strings.Contains(out, "container web") {
		t.Fatalf("list: %d %q", code, out)
	}
	if code, _, errOut := wmi("echo before-detach\n\x1d", "terminals", "attach", idleName); code != 0 || !strings.Contains(errOut, "Detached") {
		t.Fatalf("detach: %d %q", code, errOut)
	}
	if r := object(call(browser, "POST", "/api/terminals/"+idle["id"].(string)+"/execute", map[string]any{"command": "echo still-running"}, 200)); r["output"] != "still-running\n" {
		t.Fatalf("session after detach: %v", r)
	}
	scratch := object(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web", "name": "scratch"}, 201))["id"].(string)
	if code, out, _ := wmi("", "terminals", "rm", "scratch"); code != 0 || !strings.Contains(out, "Closed scratch") {
		t.Fatalf("rm: %d %q", code, out)
	}
	call(browser, "GET", "/api/terminals/"+scratch, nil, 404)
	// The reaper closes unattached idle sessions and forgets ended ones.
	short := object(call(browser, "POST", "/api/terminals", map[string]any{"environmentId": env, "target": "container", "container": "web"}, 201))["id"].(string)
	call(browser, "POST", "/api/terminals/"+short+"/execute", map[string]any{"command": "exit 2"}, 409)
	if info := object(call(browser, "GET", "/api/terminals/"+short, nil, 200)); info["state"] != "exited" || info["exitCode"] != float64(2) {
		t.Fatalf("ended by command: %v", info)
	}
	app.Terminals.Reap(ctx, time.Now().Add(5*time.Minute))
	call(browser, "GET", "/api/terminals/"+idle["id"].(string), nil, 200)
	call(browser, "GET", "/api/terminals/"+short, nil, 200)
	app.Terminals.Reap(ctx, time.Now().Add(30*time.Minute))
	call(browser, "GET", "/api/terminals/"+idle["id"].(string), nil, 200)
	call(browser, "GET", "/api/terminals/"+short, nil, 404)
	app.Terminals.Reap(ctx, time.Now().Add(61*time.Minute))
	call(browser, "GET", "/api/terminals/"+idle["id"].(string), nil, 404)

	var events []string
	rows, _ := db.Query(ctx, `SELECT action||':'||outcome FROM audit WHERE action LIKE 'terminal.%' ORDER BY id`)
	for rows.Next() {
		var e string
		rows.Scan(&e)
		events = append(events, e)
	}
	rows.Close()
	joined := strings.Join(events, ",")
	for _, want := range []string{"terminal.create:failure", "terminal.create:success", "terminal.execute:success", "terminal.attach:success", "terminal.close:success", "terminal.settings:success"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("audit lacks %s: %s", want, joined)
		}
	}
}
