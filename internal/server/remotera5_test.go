package server

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// waitRunning waits for a terminal (or service session) to run.
func waitRunning(t *testing.T, f *incidentFixture, c *http.Client, terminal string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var x map[string]any
		f.decode(f.call(c, "GET", "/api/terminals/"+terminal, nil, 200), &x)
		if x["state"] == "running" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("terminal %s did not start", terminal)
}

// TestRemoteAccessRA5 covers RA5 against the full server: a port forward
// needs an approved request even with standing access, reaches only its
// host and port through the agent's jump, and only for the person who
// opened it; policies keep their RA5 settings and check them; Teleport
// sessions and Change Calendar windows are administrators'; shared typing
// is the owner's to give.
func TestRemoteAccessRA5(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx
	defer f.app.Terminals.Shutdown()
	const agentEnv = "7d4e3c2b-6a5f-4e41-9c0d-1f2a3b4c5d6f"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-05','agent://'||$1::text,'{}')`, agentEnv); err != nil {
		t.Fatal(err)
	}
	reached := make(chan string, 4)
	f.app.Remote.Jump = func(ctx context.Context, agentID, host string, port int) (net.Conn, error) {
		a, b := net.Pipe()
		reached <- host + ":" + strconv.Itoa(port)
		go func() {
			defer b.Close()
			buf := make([]byte, 64)
			n, err := b.Read(buf)
			if err != nil {
				return
			}
			b.Write(append([]byte("echo "), buf[:n]...))
		}()
		return a, nil
	}
	viewer := f.ids["inc-viewer"]
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewer, "kind": "server", "target": agentEnv,
		"level": "execute", "specific": []string{"terminal"}}, 200)
	folder := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "Databases"}, 201), &folder)
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": folder["id"], "principal": "user:" + viewer}, 201)

	// A port forward names its port and takes no Credential.
	f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Orders DB", "environmentId": agentEnv, "protocol": "tcp", "host": "db.example.com"}, 400)
	f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Orders DB", "environmentId": agentEnv, "protocol": "tcp", "host": "db.example.com", "port": 5432,
		"workspace": "w", "credential": "c"}, 400)
	f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Metadata", "environmentId": agentEnv, "protocol": "tcp", "host": "169.254.169.254", "port": 80}, 400)
	conn := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Orders DB", "environmentId": agentEnv, "protocol": "tcp", "host": "db.example.com",
		"port": 5432, "folderId": folder["id"]}, 201), &conn)
	id := conn["id"].(string)
	launch := map[string]any{"connectionId": id, "environmentId": agentEnv, "target": "server"}

	// Standing access, an administrator's too, lets a person ask, not open.
	if body := f.call(f.admin, "POST", "/api/terminals", launch, 403); !bytes.Contains(body, []byte("approved access request")) {
		t.Fatalf("admin forward %s", body)
	}
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)
	ws := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "Access"}, 200), &ws)
	f.call(f.admin, "PUT", "/api/remote/access-settings", map[string]any{"approvalWorkspace": ws["id"], "requestMaxMinutes": 240, "requestWaitHours": 24, "breakGlassMinutes": 60, "reviewDays": 90}, 200)
	req := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/remote/requests", map[string]any{"connectionId": id, "minutes": 30, "reason": "Check the orders table"}, 201), &req)
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)
	f.call(f.admin, "POST", "/api/approvals/"+req["approvalId"].(string)+"/approve", map[string]any{}, 200)
	term := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/terminals", launch, 201), &term)
	tid := term["id"].(string)
	waitRunning(t, f, f.viewer, tid)
	if term["service"] != "forward" {
		t.Fatalf("forward session %+v", term)
	}
	// It has no terminal to attach to.
	attach := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/api/terminals/" + tid + "/attach"
	if _, res, err := websocket.Dial(ctx, attach, &websocket.DialOptions{HTTPClient: f.viewer, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{"wmi.terminal.v1"}}); err == nil || res == nil || res.StatusCode != 409 {
		t.Fatalf("attach to a forward: %v", err)
	}
	fwd := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/api/remote/forwards/" + tid + "/connect"
	dial := func(c *http.Client, proto string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, fwd, &websocket.DialOptions{HTTPClient: c, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{proto}})
	}
	// Only the person who opened it, and only with its subprotocol.
	if _, res, err := dial(f.admin, "wmi.forward.v1"); err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("someone else's forward: %v", err)
	}
	if _, res, err := dial(f.viewer, "wmi.terminal.v1"); err == nil || res == nil || res.StatusCode != 400 {
		t.Fatalf("wrong subprotocol: %v", err)
	}
	c, _, err := dial(f.viewer, "wmi.forward.v1")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reached:
		if got != "db.example.com:5432" {
			t.Fatalf("the forward reached %s", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the forward did not reach its host")
	}
	if err := c.Write(ctx, websocket.MessageBinary, []byte("SELECT 1")); err != nil {
		t.Fatal(err)
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	_, data, err := c.Read(rctx)
	cancel()
	if err != nil || string(data) != "echo SELECT 1" {
		t.Fatalf("forwarded reply %q %v", data, err)
	}
	c.Close(websocket.StatusNormalClosure, "")
	// Revoking the request ends the forward.
	f.call(f.admin, "POST", "/api/remote/requests/"+req["id"].(string)+"/revoke", map[string]any{"reason": "Done"}, 200)
	waitEnded(t, f, tid)
	if _, _, err := dial(f.viewer, "wmi.forward.v1"); err == nil {
		t.Fatal("an ended forward still connects")
	}
	var launches int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.connection.launch' AND resource=$1`, "remote-connection:"+id).Scan(&launches); err != nil || launches == 0 {
		t.Fatalf("the forward's launch is not audited: %d %v", launches, err)
	}

	// Policies keep and check their RA5 settings.
	bad := []map[string]any{
		{"name": "x", "principals": []string{"user:" + viewer}, "commands": []map[string]any{{"pattern": "(", "action": "deny"}}},
		{"name": "x", "principals": []string{"user:" + viewer}, "commands": []map[string]any{{"pattern": "rm", "action": "block"}}},
		{"name": "x", "principals": []string{"user:" + viewer}, "blockedExtensions": []string{"a b"}},
		{"name": "x", "principals": []string{"user:" + viewer}, "changeWindows": []string{"00000000-0000-4000-8000-000000000009"}},
	}
	for _, in := range bad {
		f.call(f.admin, "POST", "/api/remote/policies", in, 400)
	}
	policy := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/policies", map[string]any{"name": "Guard Rails", "enabled": true, "principals": []string{"user:" + viewer},
		"folders": []string{folder["id"].(string)}, "sharedTyping": true, "commands": []map[string]any{{"pattern": "^drop\\s", "action": "deny"}},
		"blockedExtensions": []string{".EXE", "ps1"}, "scanFiles": true, "changeFreezes": true}, 201), &policy)
	var policies []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/policies", nil, 200), &policies)
	found := false
	for _, p := range policies {
		if p["name"] == "Guard Rails" {
			found = true
			exts, _ := p["blockedExtensions"].([]any)
			cmds, _ := p["commands"].([]any)
			if p["sharedTyping"] != true || p["scanFiles"] != true || p["changeFreezes"] != true || len(exts) != 2 || exts[0] != "exe" || len(cmds) != 1 {
				t.Fatalf("saved policy %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("policy not listed")
	}

	// Administrators' lists.
	f.call(f.viewer, "GET", "/api/remote/teleport-sessions", nil, 404)
	f.decode(f.call(f.admin, "GET", "/api/remote/teleport-sessions", nil, 200), &policies)
	f.call(f.viewer, "GET", "/api/remote/change-windows", nil, 403)
	f.call(f.admin, "GET", "/api/remote/change-windows", nil, 200)

	// Shared typing is the owner's to give, in a live session.
	f.call(f.viewer, "POST", "/api/remote/sessions/00000000-0000-4000-8000-000000000001/typists", map[string]any{"userId": f.ids["inc-operator"]}, 404)
	f.call(f.viewer, "DELETE", "/api/remote/sessions/00000000-0000-4000-8000-000000000001/typists/"+f.ids["inc-operator"], nil, 404)
	// Files and forwards of nobody's look missing.
	f.call(f.viewer, "GET", "/api/remote/files/nope", nil, 404)
	f.call(f.viewer, "GET", "/api/remote/files/"+tid+"/download?path=/etc/passwd", nil, 404)
}
