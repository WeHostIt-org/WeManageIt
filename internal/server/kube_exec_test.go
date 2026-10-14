package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestKubernetesExec covers consoles in pod containers: the exec role,
// the terminal settings, the bridge to the Kubernetes exec stream (input,
// output, resize, exit codes), impersonation and audit.
func TestKubernetesExec(t *testing.T) {
	f := newInfraFixture(t, "kubeexec", nil)
	k := newKubeAPI(f)
	var mu sync.Mutex
	seen := []http.Header{}
	queries := []string{}
	k.Handle = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/exec") {
			return false
		}
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"v5.channel.k8s.io"}})
		if err != nil {
			return true
		}
		defer conn.CloseNow()
		ctx := context.Background()
		conn.Write(ctx, websocket.MessageBinary, append([]byte{1}, "$ "...))
		for {
			_, data, err := conn.Read(ctx)
			if err != nil || len(data) == 0 {
				return true
			}
			switch data[0] {
			case 0:
				if strings.Contains(string(data[1:]), "exit") {
					conn.Write(ctx, websocket.MessageBinary, append([]byte{3}, `{"status":"Failure","details":{"causes":[{"reason":"ExitCode","message":"3"}]}}`...))
					conn.Close(websocket.StatusNormalClosure, "")
					return true
				}
				conn.Write(ctx, websocket.MessageBinary, append([]byte{1}, data[1:]...))
			case 4:
				var size struct{ Width, Height int }
				json.Unmarshal(data[1:], &size)
				conn.Write(ctx, websocket.MessageBinary, append([]byte{1}, []byte("resized "+strconv.Itoa(size.Width)+"x"+strconv.Itoa(size.Height))...))
			}
		}
	}
	cluster := f.addCluster("exec", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("exec-dev", "viewer")
	viewer := f.user("exec-viewer", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "exec-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}
	open := func(c *http.Client, body map[string]any, want int) string {
		t.Helper()
		var ticket struct{ Path string }
		raw := f.call(c, "POST", base+"/namespaces/shop/pods/web-1/exec", body, want)
		if want == 201 {
			f.decode(raw, &ticket)
		}
		return "ws" + strings.TrimPrefix(f.srv.URL, "http") + ticket.Path
	}
	dial := func(c *http.Client, url string) (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
		defer cancel()
		h := http.Header{"Origin": {f.srv.URL}}
		return websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: c, HTTPHeader: h, Subprotocols: []string{"wmi.terminal.v1"}})
	}
	console := map[string]any{"container": "web", "cols": 120, "rows": 40}
	// Helpdesk roles cannot open consoles; odd names and shells are refused.
	open(viewer, console, 403)
	open(dev, map[string]any{"container": "Web"}, 400)
	open(dev, map[string]any{"container": "web", "shell": "bash;rm"}, 400)
	// Tickets are single-use and personal.
	wsURL := open(dev, console, 201)
	if _, res, err := dial(viewer, wsURL); err == nil || res.StatusCode != 404 {
		t.Fatalf("someone else's ticket: %v", err)
	}
	if _, res, err := dial(dev, wsURL+"?x=1"); err == nil || res.StatusCode != 403 {
		t.Fatalf("query string: %v", err)
	}
	wsURL = open(dev, console, 201)

	read := func(conn *websocket.Conn, want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
		defer cancel()
		got := ""
		for !strings.Contains(got, want) {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("reading %q, got %q: %v", want, got, err)
			}
			got += string(data)
		}
	}
	conn, _, err := dial(dev, wsURL)
	if err != nil {
		t.Fatal(err)
	}
	read(conn, "resized 120x40")
	conn.Write(f.ctx, websocket.MessageBinary, []byte("ls -la\n"))
	read(conn, "ls -la")
	conn.Write(f.ctx, websocket.MessageText, []byte(`{"type":"resize","cols":100,"rows":30}`))
	read(conn, "resized 100x30")
	conn.Write(f.ctx, websocket.MessageBinary, []byte("exit\n"))
	read(conn, `"code":3`)
	conn.CloseNow()
	if _, res, err := dial(dev, wsURL); err == nil || res.StatusCode != 404 {
		t.Fatalf("ticket reused: %v", err)
	}
	mu.Lock()
	if !strings.Contains(queries[0], "container=web") || !strings.Contains(queries[0], "tty=true") || !strings.Contains(queries[0], "command=%2Fbin%2Fsh") || seen[0].Get("Impersonate-User") != "" {
		t.Fatalf("exec request %q %v", queries[0], seen[0])
	}
	mu.Unlock()

	// With role bindings kept, consoles run as the person in the cluster.
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"bindings": true, "version": m.Settings.Version}, 200)
	conn, _, err = dial(dev, open(dev, map[string]any{"container": "web", "shell": "/bin/zsh"}, 201))
	if err != nil {
		t.Fatal(err)
	}
	read(conn, "$ ")
	conn.CloseNow()
	mu.Lock()
	last := seen[len(seen)-1]
	if last.Get("Impersonate-User") != "wemanageit:exec-dev" || !strings.Contains(strings.Join(last.Values("Impersonate-Group"), ","), "wemanageit:ns:shop:user") || !strings.Contains(queries[len(queries)-1], "command=%2Fbin%2Fzsh") {
		t.Fatalf("impersonation %v %q", last, queries[len(queries)-1])
	}
	mu.Unlock()

	// Administrators can switch container terminals off.
	wsURL = open(dev, console, 201)
	f.app.Audit.DB.Exec(f.ctx, `UPDATE terminal_settings SET container_enabled=false`)
	open(dev, console, 403)
	if _, res, err := dial(dev, wsURL); err == nil || res.StatusCode != 403 {
		t.Fatalf("disabled terminals: %v", err)
	}
	f.app.Audit.DB.Exec(f.ctx, `UPDATE terminal_settings SET container_enabled=true`)
	wsURL = open(dev, console, 201)
	// Cross-origin connections are refused.
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	if _, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: dev, HTTPHeader: http.Header{"Origin": {"https://evil.example.com"}}, Subprotocols: []string{"wmi.terminal.v1"}}); err == nil || res.StatusCode != 403 {
		t.Fatalf("cross origin: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	var starts, ends int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='kubernetes.exec' AND outcome='success'`).Scan(&starts)
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='kubernetes.exec.end' AND details->>'exitCode'='3'`).Scan(&ends)
	if starts != 2 || ends != 1 {
		t.Fatalf("audit starts %d ends %d", starts, ends)
	}
}
