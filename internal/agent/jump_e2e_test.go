package agent_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
)

// testSSH is a small SSH server: one user with a password, a shell that
// greets and echoes what it is sent.
type testSSH struct {
	ln          net.Listener
	fingerprint string
	mu          sync.Mutex
	logins      int
}

func newTestSSH(t *testing.T, user, password string) *testSSH {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSSH{ln: ln, fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
	config := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == user && string(p) == password {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	config.AddHostKey(signer)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn, config)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return s
}

func (s *testSSH) serve(conn net.Conn, config *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		conn.Close()
		return
	}
	s.mu.Lock()
	s.logins++
	s.mu.Unlock()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		ch, requests, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range requests {
				switch req.Type {
				case "pty-req", "window-change", "env":
					req.Reply(true, nil)
				case "shell":
					req.Reply(true, nil)
					go func() {
						io.WriteString(ch, "jump-ok\r\n")
						io.Copy(ch, ch)
					}()
				default:
					req.Reply(false, nil)
				}
			}
		}()
	}
}

func (s *testSSH) loginCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

type jumpCore struct {
	t   *testing.T
	ctx context.Context
	srv *httptest.Server
}

func (j *jumpCore) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	c := *j.srv.Client()
	c.Jar = jar
	return &c
}

func (j *jumpCore) call(c *http.Client, method, path string, body any, want int) []byte {
	j.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(j.ctx, method, j.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		j.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		j.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	return data
}

func (j *jumpCore) object(c *http.Client, method, path string, body any, want int) map[string]any {
	j.t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(j.call(c, method, path, body, want), &out); err != nil {
		j.t.Fatal(err)
	}
	return out
}

// attach opens a terminal's WebSocket.
func (j *jumpCore) attach(c *http.Client, id string) (*websocket.Conn, int) {
	ctx, cancel := context.WithTimeout(j.ctx, 15*time.Second)
	defer cancel()
	conn, res, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(j.srv.URL, "https")+"/api/terminals/"+id+"/attach",
		&websocket.DialOptions{HTTPClient: c, HTTPHeader: http.Header{"Origin": {j.srv.URL}}, Subprotocols: []string{"wmi.terminal.v1"}})
	if err != nil {
		if res != nil {
			return nil, res.StatusCode
		}
		j.t.Fatal(err)
	}
	return conn, 101
}

// readUntil reads binary frames until the output holds want.
func readUntil(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var got []byte
	for !bytes.Contains(got, []byte(want)) {
		kind, b, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q (have %q): %v", want, got, err)
		}
		if kind == websocket.MessageBinary {
			got = append(got, b...)
		}
	}
}

// TestJumpEndToEnd runs Core with a real agent that allows jumps and an
// SSH server standing in for a host on the server's network, and opens a
// live terminal to it through the agent: success, a refused port, a
// refused network, a wrong host key, and a session that ends when its
// Connect access is revoked. Only the agent's final dial is redirected to
// the loopback SSH server; the guard, Core's SSH login with the
// Credential and the terminal path are the real ones.
func TestJumpEndToEnd(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	target := newTestSSH(t, "svc", "jump-test-password")
	// 10.99.0.5:22 is the host on the server's network; the agent's dial
	// of it reaches the test server.
	var dialMu sync.Mutex
	var dialed []string
	restore := agent.SetJumpNetworkForTest(func(ctx context.Context, address string) (net.Conn, error) {
		dialMu.Lock()
		dialed = append(dialed, address)
		dialMu.Unlock()
		if address != "10.99.0.5:22" {
			return nil, fmt.Errorf("no route to %s", address)
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", target.ln.Addr().String())
	}, []netip.Addr{netip.MustParseAddr("10.99.0.1")})
	t.Cleanup(restore)

	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	docker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/version") {
			json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.45"})
			return
		}
		w.Write([]byte("[]"))
	})}
	go docker.Serve(listener)
	t.Cleanup(func() { docker.Close() })

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "jumpe2e_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{47}, 32))
	app, err := server.New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(app)
	j := &jumpCore{t: t, ctx: ctx, srv: srv}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	t.Cleanup(func() {
		app.Terminals.Shutdown()
		stopAgent()
		select {
		case <-agentDone:
		case <-time.After(15 * time.Second):
		}
		srv.Close()
		app.Close()
		db.Close()
		rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		rootDB.Close()
	})
	admin := j.client()
	j.call(admin, "POST", "/api/auth/setup", map[string]string{"username": "jump-admin", "password": "jump-admin-password", "setupToken": "setup"}, 200)
	key := j.object(admin, "POST", "/api/agent-keys", map[string]any{"name": "jump", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key["key"].(string)), 0o600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	networks, _ := agent.ParseJumpNetworks("10.99.0.0/16")
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "bastion-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"),
		Socket: socket, CAFile: filepath.Join(dir, "ca.pem"), Jump: true, JumpPorts: []int{22}, JumpNetworks: networks})
	if err != nil {
		t.Fatal(err)
	}
	go func() { agentDone <- worker.Run(agentCtx) }()
	var bastion string
	for deadline := time.Now().Add(30 * time.Second); bastion == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(j.call(admin, "GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			bastion = servers[0].ID
		}
	}
	if bastion == "" {
		t.Fatal("agent did not enroll")
	}

	// The catalogue shows that this server's agent allows jumps.
	var cat struct{ Connections []map[string]any }
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		json.Unmarshal(j.call(admin, "GET", "/api/remote/connections", nil, 200), &cat)
		if len(cat.Connections) == 1 && cat.Connections[0]["jump"] == "allowed" || time.Now().After(deadline) {
			break
		}
	}
	if len(cat.Connections) != 1 || cat.Connections[0]["jump"] != "allowed" {
		t.Fatalf("catalogue %+v", cat.Connections)
	}

	const ws = "00000000-0000-4000-8000-000000000001"
	credential := func(name, fingerprint string) string {
		return j.object(admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": name, "type": "ssh",
			"value": map[string]any{"user": "svc", "password": "jump-test-password", "hostKeys": fingerprint, "allowedHosts": "10.99.0.5, 10.98.0.5"}}, 200)["id"].(string)
	}
	good := credential("jump-login", target.fingerprint)
	wrong := credential("jump-wrong-key", "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	folder := j.object(admin, "POST", "/api/remote/folders", map[string]any{"name": "Inside"}, 201)["id"].(string)
	connection := func(name, host string, port int, cred string) string {
		return j.object(admin, "POST", "/api/remote/connections", map[string]any{"name": name, "environmentId": bastion, "folderId": folder,
			"host": host, "port": port, "workspace": ws, "credential": cred}, 201)["id"].(string)
	}
	inside := connection("Inside Host", "10.99.0.5", 22, good)
	otherPort := connection("Inside Other Port", "10.99.0.5", 2222, good)
	otherNet := connection("Other Network", "10.98.0.5", 22, good)
	wrongKey := connection("Inside Wrong Key", "10.99.0.5", 22, wrong)
	launch := func(c *http.Client, id string, want int) map[string]any {
		return j.object(c, "POST", "/api/terminals", map[string]any{"connectionId": id, "environmentId": bastion, "target": "server", "cols": 80, "rows": 24}, want)
	}

	// Success: a live shell on the host behind the server.
	term := launch(admin, inside, 201)
	conn, status := j.attach(admin, term["id"].(string))
	if status != 101 {
		t.Fatalf("attach: %d", status)
	}
	readUntil(t, conn, "jump-ok")
	conn.Write(ctx, websocket.MessageBinary, []byte("echo-through-jump\n"))
	readUntil(t, conn, "echo-through-jump")
	conn.Close(websocket.StatusNormalClosure, "")
	j.call(admin, "DELETE", "/api/terminals/"+term["id"].(string), nil, 200)

	// Refusals from the agent's guard, and Core's host key check. None of
	// them reaches the SSH server.
	logins := target.loginCount()
	for _, c := range []struct{ id, want string }{
		{otherPort, "-jump-ports"},
		{otherNet, "-jump-networks"},
		{wrongKey, "not pinned"},
	} {
		body := string(j.call(admin, "POST", "/api/terminals", map[string]any{"connectionId": c.id, "environmentId": bastion, "target": "server"}, 502))
		if !strings.Contains(body, c.want) {
			t.Errorf("launch %s: %s, want %q", c.id, body, c.want)
		}
	}
	if target.loginCount() != logins {
		t.Fatal("a refused launch logged in")
	}
	dialMu.Lock()
	for _, a := range dialed {
		if a != "10.99.0.5:22" {
			t.Errorf("the agent dialed %s", a)
		}
	}
	dialMu.Unlock()

	// Revoked during the session: a person with the Terminal permission,
	// Connect access and use of the Credential loses Connect access, and
	// the live check ends the shell and the attachment.
	person := j.client()
	user := j.object(admin, "POST", "/api/users", map[string]string{"username": "jump-person", "password": "jump-person-password", "role": "viewer"}, 201)["id"].(string)
	j.call(person, "POST", "/api/auth/login", map[string]string{"username": "jump-person", "password": "jump-person-password"}, 200)
	settings := j.object(admin, "GET", "/api/iam/settings", nil, 200)
	settings["mode"] = "resources"
	j.call(admin, "PUT", "/api/iam/settings", settings, 200)
	j.call(admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + user, "kind": "server", "target": bastion, "level": "execute", "specific": []string{"terminal"}}, 200)
	exec(`INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2::uuid,'operator','test') ON CONFLICT DO NOTHING`, ws, user)
	grant := j.object(admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": folder, "principal": "user:" + user}, 201)["id"].(string)
	// Which Credential a connection uses, and its workspace, are for
	// administrators only.
	if body := j.call(person, "GET", "/api/remote/connections", nil, 200); !bytes.Contains(body, []byte(inside)) ||
		bytes.Contains(body, []byte(good)) || bytes.Contains(body, []byte(ws)) || bytes.Contains(body, []byte("jump-login")) {
		t.Fatalf("catalogue for a non-administrator: %s", body)
	}
	if body := j.call(person, "GET", "/api/remote/connections/"+inside, nil, 200); bytes.Contains(body, []byte(good)) || bytes.Contains(body, []byte("credential")) {
		t.Fatalf("connection for a non-administrator: %s", body)
	}
	term = launch(person, inside, 201)
	conn, status = j.attach(person, term["id"].(string))
	if status != 101 {
		t.Fatalf("attach: %d", status)
	}
	readUntil(t, conn, "jump-ok")

	// The attach right on the server does not reach the host behind it:
	// someone holding it neither lists nor uses this terminal.
	watcher := j.client()
	watcherID := j.object(admin, "POST", "/api/users", map[string]string{"username": "jump-watcher", "password": "jump-watcher-password", "role": "viewer"}, 201)["id"].(string)
	j.call(watcher, "POST", "/api/auth/login", map[string]string{"username": "jump-watcher", "password": "jump-watcher-password"}, 200)
	j.call(admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + watcherID, "kind": "server", "target": bastion, "level": "execute", "specific": []string{"attach"}}, 200)
	if body := j.call(watcher, "GET", "/api/terminals", nil, 200); bytes.Contains(body, []byte(term["id"].(string))) {
		t.Fatalf("the watcher lists the jump terminal: %s", body)
	}
	id := term["id"].(string)
	j.call(watcher, "GET", "/api/terminals/"+id, nil, 404)
	if _, status := j.attach(watcher, id); status != 404 {
		t.Fatalf("the watcher attached: %d", status)
	}
	j.call(watcher, "POST", "/api/terminals/"+id+"/execute", map[string]any{"command": "id", "timeoutSeconds": 5}, 404)
	j.call(watcher, "DELETE", "/api/terminals/"+id, nil, 404)
	if body := j.call(person, "GET", "/api/terminals", nil, 200); !bytes.Contains(body, []byte(id)) {
		t.Fatalf("the owner does not list their terminal: %s", body)
	}

	// A refused jump tells someone who is not an administrator only that
	// it failed; the audit entry keeps the reason. A launch's audit entry
	// names the user the Credential logged in as.
	if body := string(j.call(person, "POST", "/api/terminals", map[string]any{"connectionId": otherPort, "environmentId": bastion, "target": "server"}, 502)); strings.Contains(body, "jump") || !strings.Contains(body, "audit log") {
		t.Fatalf("refused jump for a non-administrator: %s", body)
	}
	var reason, used string
	if err := db.QueryRow(ctx, `SELECT details->>'reason' FROM audit WHERE action='remote.connection.launch' AND resource=$1 ORDER BY id DESC LIMIT 1`, "remote-connection:"+otherPort).Scan(&reason); err != nil || !strings.Contains(reason, "-jump-ports") {
		t.Fatalf("audited reason %q: %v", reason, err)
	}
	if err := db.QueryRow(ctx, `SELECT details->>'user' FROM audit WHERE action='remote.connection.launch' AND resource=$1 AND outcome='success' ORDER BY id DESC LIMIT 1`, "remote-connection:"+inside).Scan(&used); err != nil || used != "svc" {
		t.Fatalf("audited user %q: %v", used, err)
	}

	live := app.Terminals.Live
	if live == nil {
		live = platform.Live
	}
	// endsAfter makes a change, runs the live check and expects the shell
	// and its attachment to end.
	endsAfter := func(what string, conn *websocket.Conn, id string, change func()) {
		t.Helper()
		change()
		live.Revalidate(ctx)
		rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
		defer rcancel()
		for {
			if _, _, err := conn.Read(rctx); err != nil {
				if rctx.Err() != nil {
					t.Fatalf("the attachment stayed open after %s", what)
				}
				break
			}
		}
		j.call(admin, "GET", "/api/terminals/"+id, nil, 404)
	}
	open := func(c *http.Client, connection string) (*websocket.Conn, string) {
		t.Helper()
		id := launch(c, connection, 201)["id"].(string)
		conn, status := j.attach(c, id)
		if status != 101 {
			t.Fatalf("attach: %d", status)
		}
		readUntil(t, conn, "jump-ok")
		return conn, id
	}
	endsAfter("Connect access was revoked", conn, term["id"].(string), func() {
		j.call(admin, "DELETE", "/api/remote/access/"+grant, nil, 200)
	})
	// Use of the Credential taken away.
	j.call(admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": folder, "principal": "user:" + user}, 201)
	conn, id = open(person, inside)
	endsAfter("use of the Credential was taken away", conn, id, func() {
		exec(`DELETE FROM workspace_members WHERE workspace_id=$1::uuid AND user_id=$2::uuid`, ws, user)
	})
	// The connection now reaches another host, logs in with another
	// Credential, or is deleted.
	edit := func(id string, change map[string]any) func() {
		return func() {
			c := j.object(admin, "GET", "/api/remote/connections/"+id, nil, 200)
			in := map[string]any{"name": c["name"], "environmentId": c["environmentId"], "folderId": c["folderId"], "host": c["host"], "port": c["port"],
				"workspace": c["workspace"], "credential": c["credential"]}
			for k, v := range change {
				in[k] = v
			}
			j.call(admin, "PUT", "/api/remote/connections/"+id, in, 200)
		}
	}
	conn, id = open(admin, inside)
	endsAfter("its host changed", conn, id, edit(inside, map[string]any{"host": "10.99.0.6"}))
	j.call(admin, "PUT", "/api/remote/connections/"+inside, map[string]any{"name": "Inside Host", "environmentId": bastion, "folderId": folder, "host": "10.99.0.5", "port": 22, "workspace": ws, "credential": good}, 200)
	conn, id = open(admin, inside)
	endsAfter("its Credential changed", conn, id, edit(inside, map[string]any{"credential": wrong}))
	j.call(admin, "PUT", "/api/remote/connections/"+inside, map[string]any{"name": "Inside Host", "environmentId": bastion, "folderId": folder, "host": "10.99.0.5", "port": 22, "workspace": ws, "credential": good}, 200)
	conn, id = open(admin, inside)
	endsAfter("it was deleted", conn, id, func() { j.call(admin, "DELETE", "/api/remote/connections/"+inside, nil, 200) })
}
