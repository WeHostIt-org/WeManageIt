package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/guac"
	"wemanageit/internal/modules/remote"
)

// fakeGuacd answers one Guacamole handshake like guacd: it records the
// values Core sent, connects to the relay Core named as the desktop,
// says ready, then draws and offers clipboard text and a credential
// prompt the browser must never see.
func fakeGuacd(t *testing.T, got chan<- map[string]string, fromBrowser chan<- string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	names := []string{"VERSION_1_5_0", "hostname", "port", "username", "password", "domain", "disable-copy", "disable-paste", "enable-drive", "disable-audio", "security", "ignore-cert", "cert-fingerprints", "read-only"}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := guac.NewReader(c)
				joining := false
				for {
					ins, _, err := rd.Read()
					if err != nil {
						return
					}
					switch ins.Opcode {
					case "select":
						joining = len(ins.Args) > 0 && ins.Args[0] == "$fake"
						c.Write(guac.New("args", names...).Bytes())
					case "connect":
						values := map[string]string{}
						for n, v := range ins.Args {
							values[names[n]] = v
						}
						if joining {
							// A watcher joining the running connection: it
							// gets the screen, and says whether it is read only.
							fromBrowser <- "join read-only=" + values["read-only"] + " password=" + values["password"]
							c.Write([]byte(guac.New("ready", "$fake").String() + guac.New("size", "0", "1024", "768").String() +
								guac.New("rect", "0", "0", "0", "64", "64").String() + guac.New("sync", "2000").String()))
							continue
						}
						got <- values
						desk, err := net.Dial("tcp", net.JoinHostPort(values["hostname"], values["port"]))
						if err != nil {
							c.Write(guac.New("error", "could not reach "+values["hostname"], "519").Bytes())
							return
						}
						defer desk.Close()
						desk.Write([]byte("RDP hello"))
						c.Write(guac.New("ready", "$fake").Bytes())
						c.Write([]byte(guac.New("required", "password").String() + guac.New("size", "0", "1024", "768").String() +
							guac.New("rect", "0", "0", "0", "64", "64").String() +
							guac.New("img", "3", "14", "0", "image/png", "0", "0").String() + guac.New("blob", "3", "iVBORw0KGgo=").String() + guac.New("end", "3").String() +
							guac.New("clipboard", "5", "text/plain").String() +
							guac.New("blob", "5", "c2VjcmV0IGNsaXA=").String() + guac.New("end", "5").String() + guac.New("sync", "1000").String()))
					default:
						if ins.Opcode != "disconnect" {
							fromBrowser <- ins.Opcode
						}
					}
				}
			}(c)
		}
	}()
	return l.Addr().String()
}

// TestRemoteAccessGraphical covers RA4 against the full server: the
// graphical gateway settings are administrators' and checked; an RDP
// connection opens through guacd with its Credential given to guacd only;
// guacd reaches the desktop through Core's relay and the agent's jump;
// the browser never sees the Credential, a credential prompt or clipboard
// text it has no right to; refused transfers are audited; the recording
// keeps the drawing only; a second tab is refused and closing the tab
// ends the session.
func TestRemoteAccessGraphical(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx
	defer f.app.Terminals.Shutdown()
	const agentEnv = "6c3e2b1d-5a6b-4c40-8d0e-0f1a2b3c4d5e"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-03','agent://'||$1::text,'{}')`, agentEnv); err != nil {
		t.Fatal(err)
	}
	desktops := make(chan string, 2)
	f.app.Remote.Jump = func(ctx context.Context, agentID, host string, port int) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			buf := make([]byte, 9)
			if _, err := io.ReadFull(b, buf); err == nil {
				desktops <- host + ":" + strconv.Itoa(port) + " " + string(buf)
			}
			io.Copy(io.Discard, b)
		}()
		return a, nil
	}
	values := make(chan map[string]string, 2)
	browser := make(chan string, 16)
	addr := fakeGuacd(t, values, browser)
	f.app.Remote.Gateways = func(context.Context) ([]remote.Gateway, error) {
		return []remote.Gateway{{Installation: "gw-1", Name: "guacd", Environment: "edge-03", Address: addr, Local: true, Status: "running"}}, nil
	}

	// Settings: administrators only, checked.
	f.call(f.viewer, "GET", "/api/remote/gateway", nil, 403)
	f.call(f.viewer, "PUT", "/api/remote/gateway", map[string]any{"installation": "gw-1"}, 403)
	var view map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/gateway", nil, 200), &view)
	if view["ready"] != false || !strings.Contains(view["problem"].(string), "off") {
		t.Fatalf("view before %+v", view)
	}
	for _, bad := range []map[string]any{
		{"installation": "gw-9"},
		{"installation": "gw-1", "relayAddress": "0.0.0.0"},
		{"installation": "gw-1", "relayAddress": "203.0.113.9"},
		{"installation": "gw-1", "sourceAddress": "10.0.0.0/8"},
		{"installation": "gw-1", "sourceAddress": "198.51.100.4"},
		{"installation": "gw-1", "fingerprint": "abc"},
	} {
		f.call(f.admin, "PUT", "/api/remote/gateway", bad, 400)
	}

	// An RDP connection with a Remote Desktop Credential.
	const password = "Desk-Pass-7f3a9c"
	ws := idOf(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "Desktops"}, 200))
	sshCred := idOf(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "ops-ssh", "type": "basic_auth",
		"value": map[string]any{"user": "svc", "password": "x", "allowedHosts": "10.20.0.15"}}, 200))
	cred := idOf(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "office-desktop", "type": "remote_desktop",
		"value": map[string]any{"user": "ops", "password": password, "domain": "EXAMPLE", "allowedHosts": "10.20.0.15"}}, 200))
	f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Wrong Credential", "environmentId": agentEnv, "protocol": "rdp", "host": "10.20.0.15",
		"workspace": ws, "credential": sshCred}, 400)
	conn := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Office Desktop", "environmentId": agentEnv, "protocol": "rdp",
		"host": "10.20.0.15", "workspace": ws, "credential": cred, "recording": "required"}, 201), &conn)
	launch := map[string]any{"connectionId": conn["id"], "environmentId": agentEnv, "target": "server", "width": 1280, "height": 720}
	// Off until a gateway is chosen.
	f.call(f.admin, "POST", "/api/terminals", launch, 409)
	f.call(f.admin, "PUT", "/api/remote/recording-settings", map[string]any{"mode": "on", "retentionDays": 30, "maxSizeMb": 16, "maxHours": 4, "storageGb": 5}, 200)
	f.decode(f.call(f.admin, "PUT", "/api/remote/gateway", map[string]any{"installation": "gw-1"}, 200), &view)
	if view["ready"] != true {
		t.Fatalf("view after %+v", view)
	}

	body := f.call(f.admin, "POST", "/api/terminals", launch, 201)
	if strings.Contains(string(body), password) {
		t.Fatal("the launch answer shows the password")
	}
	var term map[string]any
	termID := ""
	var list []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/terminals", nil, 200), &list)
	for _, x := range list {
		if x["connectionId"] == conn["id"] {
			term, termID = x, x["id"].(string)
		}
	}
	if termID == "" || term["graphical"] != "rdp" || term["recorded"] != true {
		t.Fatalf("terminal %+v", list)
	}
	v := <-values
	if v["password"] != password || v["username"] != "ops" || v["domain"] != "EXAMPLE" || v["hostname"] != "127.0.0.1" || v["port"] == "3389" ||
		v["disable-copy"] != "true" || v["enable-drive"] != "" || v["disable-audio"] != "true" ||
		v["security"] != "nla" || v["ignore-cert"] != "" || v["cert-fingerprints"] != "" {
		v["password"] = "(hidden)"
		t.Fatalf("guacd values %+v", v)
	}
	select {
	case d := <-desktops:
		if d != "10.20.0.15:3389 RDP hello" {
			t.Fatalf("desktop got %q", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("guacd did not reach the desktop through the relay")
	}

	// A server's own desktop goes through its agent's tunnel, not a jump, and
	// its Credential allows it by the server's name.
	f.app.Remote.Tunnel = func(ctx context.Context, agentID string, port int) (net.Conn, error) {
		return f.app.Remote.Jump(ctx, agentID, "itself", port)
	}
	own := map[string]any{"name": "Own Desktop", "environmentId": agentEnv, "protocol": "rdp", "workspace": ws, "credential": sshCred}
	f.call(f.admin, "POST", "/api/remote/connections", own, 400)
	own["credential"] = cred
	var ownConn map[string]any
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", own, 201), &ownConn)
	ownLaunch := map[string]any{"connectionId": ownConn["id"], "environmentId": agentEnv, "target": "server", "width": 1280, "height": 720}
	if out := f.call(f.admin, "POST", "/api/terminals", ownLaunch, 502); !strings.Contains(string(out), "edge-03:3389") {
		t.Fatalf("another host's Credential: %s", out)
	}
	ownCred := idOf(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "edge-desktop", "type": "remote_desktop",
		"value": map[string]any{"user": "ops", "password": password, "allowedHosts": "edge-03"}}, 200))
	own["credential"], own["name"] = ownCred, "Own Desktop 2"
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", own, 201), &ownConn)
	ownLaunch["connectionId"] = ownConn["id"]
	var ownTerm map[string]any
	f.decode(f.call(f.admin, "POST", "/api/terminals", ownLaunch, 201), &ownTerm)
	<-values
	select {
	case d := <-desktops:
		if d != "itself:3389 RDP hello" {
			t.Fatalf("own desktop got %q", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("guacd did not reach the server's own desktop")
	}
	f.call(f.admin, "DELETE", "/api/terminals/"+ownTerm["id"].(string), nil, 200)

	// The browser.
	wsURL := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/api/terminals/" + termID + "/attach"
	dial := func() (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: f.admin, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{"wmi.terminal.v1"}})
	}
	// Two tabs at once: exactly one opens the desktop.
	type result struct {
		c   *websocket.Conn
		err error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() { c, _, err := dial(); results <- result{c, err} }()
	}
	var c *websocket.Conn
	for i := 0; i < 2; i++ {
		r := <-results
		if r.err == nil {
			if c != nil {
				t.Fatal("two tabs opened the desktop")
			}
			c = r.c
		}
	}
	if c == nil {
		t.Fatal("no tab opened the desktop")
	}
	c.Write(ctx, websocket.MessageBinary, []byte(guac.New("nop").String()+guac.New("clipboard", "1", "text/plain").String()+guac.New("key", "65", "1").String()))
	seen := ""
	deadline := time.Now().Add(10 * time.Second)
	// The drawing and the refusal of the clipboard copy, in either order.
	for !(strings.Contains(seen, "4.sync") && strings.Contains(seen, "Clipboard is not allowed")) && time.Now().Before(deadline) {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, data, err := c.Read(rctx)
		cancel()
		if err != nil {
			break
		}
		seen += string(data)
	}
	// The desktop's image reaches the page whole: img, its data and end.
	if !strings.Contains(seen, guac.New("img", "3", "14", "0", "image/png", "0", "0").String()+guac.New("blob", "3", "iVBORw0KGgo=").String()+guac.New("end", "3").String()) {
		t.Fatalf("image not drawn: %q", seen)
	}
	if !strings.Contains(seen, "4.rect") || strings.Contains(seen, "required") || strings.Contains(seen, "c2VjcmV0IGNsaXA=") || strings.Contains(seen, password) {
		t.Fatalf("browser saw %q", seen)
	}
	if !strings.Contains(seen, "Clipboard is not allowed") {
		t.Fatalf("clipboard upload not refused: %q", seen)
	}
	// Only key input reached guacd, not the refused clipboard.
	got := map[string]bool{}
	for done := false; !done; {
		select {
		case op := <-browser:
			got[op] = true
		case <-time.After(time.Second):
			done = true
		}
	}
	if !got["key"] || got["clipboard"] {
		t.Fatalf("guacd got %v", got)
	}
	// A second tab is refused.
	if _, res, err := dial(); err == nil || res == nil || res.StatusCode != 409 {
		t.Fatalf("second tab: %v", err)
	}
	// Watching joins the running connection at the gateway read only, with
	// no Credential: the watcher sees the screen, and its keys never reach
	// guacd. A person without Watch access is refused.
	var sessions []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/sessions", nil, 200), &sessions)
	sid := ""
	for _, s := range sessions {
		if s["terminalId"] == termID {
			sid, _ = s["id"].(string)
		}
	}
	if sid == "" {
		t.Fatalf("no session for %s: %+v", termID, sessions)
	}
	watchURL := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/api/remote/sessions/" + sid + "/watch"
	if _, res, err := websocket.Dial(ctx, watchURL, &websocket.DialOptions{HTTPClient: f.viewer, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{"wmi.terminal.v1"}}); err == nil || res == nil || res.StatusCode < 400 {
		t.Fatalf("viewer watched: %v", err)
	}
	wc, _, err := websocket.Dial(ctx, watchURL, &websocket.DialOptions{HTTPClient: f.admin, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{"wmi.terminal.v1"}})
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	wc.Write(ctx, websocket.MessageBinary, []byte(guac.New("nop").String()+guac.New("key", "66", "1").String()+guac.New("sync", "2000").String()))
	watched := ""
	for !strings.Contains(watched, "4.rect") {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, data, err := wc.Read(rctx)
		cancel()
		if err != nil {
			t.Fatalf("watcher read %q: %v", watched, err)
		}
		watched += string(data)
	}
	joined, keys := "", 0
	for done := false; !done; {
		select {
		case op := <-browser:
			if strings.HasPrefix(op, "join") {
				joined = op
			} else if op == "key" {
				keys++
			}
		case <-time.After(time.Second):
			done = true
		}
	}
	if joined != "join read-only=true password=" || keys != 0 {
		t.Fatalf("join %q, keys from the watcher %d", joined, keys)
	}
	wc.Close(websocket.StatusNormalClosure, "")
	// Closing the tab ends it.
	c.Close(websocket.StatusNormalClosure, "")
	waitEnded(t, f, termID)

	// The refused clipboard copy is audited, without content.
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.session.clipboard' AND outcome='failure'`).Scan(&n); err != nil || n == 0 {
		time.Sleep(time.Second)
		_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.session.clipboard' AND outcome='failure'`).Scan(&n)
		if n == 0 {
			t.Fatalf("clipboard refusal not audited: %v", err)
		}
	}
	// The recording keeps the drawing only.
	var recs []map[string]any
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		f.decode(f.call(f.admin, "GET", "/api/remote/recordings", nil, 200), &recs)
		recs = slices.DeleteFunc(recs, func(x map[string]any) bool { return x["connectionId"] != conn["id"] })
		if len(recs) > 0 && recs[0]["state"] != "recording" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(recs) == 0 || recs[0]["protocol"] != "rdp" {
		t.Fatalf("recordings %+v", recs)
	}
	cast := f.call(f.admin, "GET", "/api/remote/recordings/"+recs[0]["id"].(string)+"/cast", nil, 200)
	if !strings.Contains(string(cast), "4.rect") || !strings.Contains(string(cast), "iVBORw0KGgo=") || strings.Contains(string(cast), "c2VjcmV0IGNsaXA=") || strings.Contains(string(cast), password) {
		t.Fatalf("recording %q", cast)
	}
}
