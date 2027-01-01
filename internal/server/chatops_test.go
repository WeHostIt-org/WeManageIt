package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
)

// chatServer is a simulated Mattermost: it keeps what the bot posts.
// Nothing in these tests reaches a real chat platform.
type chatServer struct {
	mu   sync.Mutex
	srv  *httptest.Server
	said []string
	n    int
}

func newChatServer(t *testing.T, app *App) *chatServer {
	c := &chatServer{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.n++
		c.said = append(c.said, string(b))
		id := fmt.Sprintf("post%d", c.n)
		c.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	}))
	t.Cleanup(c.srv.Close)
	t.Cleanup(app.ChatOps.Wait)
	app.ChatOps.Client, app.ChatOps.Hosts = c.srv.Client(), map[string]string{"mattermost": c.srv.URL}
	return c
}

func (c *chatServer) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := strings.Join(c.said, "\n")
	c.said = nil
	return out
}

var (
	chatRoom = strings.Repeat("c", 26)
	chatUser = strings.Repeat("a", 26)
	chatSeq  int
)

func chatConnection(name string) map[string]any {
	return map[string]any{"provider": "mattermost", "name": name, "enabled": true, "confirmIn": "chat", "settings": map[string]string{"server": "https://chat.example.com"},
		"secrets":  map[string]string{"botToken": name + "-bot-token", "commandToken": name + "-command-token"},
		"channels": []map[string]any{{"channel": chatRoom, "name": "Operations", "commands": []string{"status", "alerts", "alert-actions", "containers", "approvals"}}}}
}

// say sends a command to a connection as Mattermost does and returns what
// the bot answered.
func (c *chatServer) say(t *testing.T, base string, app *App, id, token, text string) string {
	t.Helper()
	chatSeq++
	trigger := fmt.Sprintf("trigger%d", chatSeq)
	c.take()
	res, err := http.PostForm(base+"/hooks/chatops/"+id, url.Values{"token": {token}, "user_id": {chatUser}, "user_name": {"someone"}, "channel_id": {chatRoom}, "text": {text}, "trigger_id": {trigger}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("%q answered %d", text, res.StatusCode)
	}
	app.ChatOps.Wait()
	return c.take()
}

func said(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("%q is missing from: %s", w, got)
		}
	}
}

// TestChatOpsOnCore runs commands from chat through Core's real
// authorization, audit trail and modules.
func TestChatOpsOnCore(t *testing.T) {
	engine := newFakeEngine()
	id := strings.Repeat("0", 60) + "1000"
	engine.containers[id] = map[string]any{"Id": id, "Name": "/shop", "Config": map[string]any{"Image": "shop:1"}, "HostConfig": map[string]any{}, "State": map[string]any{"Running": true, "Status": "running"}, "Mounts": []any{}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}}
	engine.Extra = func(w http.ResponseWriter, _ *http.Request, path string, _ []byte) bool {
		if strings.HasSuffix(path, "/restart") {
			w.WriteHeader(204)
			return true
		}
		return false
	}
	f := newInfraFixture(t, "chatops", engine)
	chat := newChatServer(t, f.app)
	f.app.ChatOps.Base = func(context.Context) string { return "https://wmi.example.com" }
	oscar, vic := f.user("oscar", "operator"), f.user("vic", "viewer")
	var conn struct {
		ID       string
		Channels []struct{ ID string }
	}
	f.call(vic, "POST", "/api/chatops/connections", chatConnection("ops"), 403)
	f.decode(f.call(f.admin, "POST", "/api/chatops/connections", chatConnection("ops"), 201), &conn)
	link := func(c *http.Client) {
		t.Helper()
		var code struct{ Code string }
		f.decode(f.call(c, "POST", "/api/chatops/links/code", map[string]string{"connectionId": conn.ID}, 201), &code)
		said(t, chat.say(t, f.srv.URL, f.app, conn.ID, "ops-command-token", "link "+code.Code), "now acts as")
	}
	// Mattermost does not prove who asks: the app confirms, whatever the
	// connection says.
	confirm := func(c *http.Client, text string, want int) string {
		t.Helper()
		_, rest, ok := strings.Cut(text, "/#ChatOps?request=")
		if !ok || strings.Contains(text, "yes:") {
			t.Fatalf("no confirmation in the app: %s", text)
		}
		return string(f.call(c, "POST", "/api/chatops/requests/"+rest[:36]+"/confirm", nil, want))
	}
	say := func(text string) string {
		t.Helper()
		return chat.say(t, f.srv.URL, f.app, conn.ID, "ops-command-token", text)
	}

	// A viewer's chat account reads what the viewer may, and Core refuses
	// the restart as it does in the app.
	link(vic)
	said(t, say("status"), "Servers: ")
	confirm(vic, say("restart engine/shop"), 403)
	if len(engine.seen("POST /containers/")) != 0 {
		t.Fatal("a viewer restarted a container from chat")
	}
	link(oscar)
	said(t, say("status engine"), "Containers: 1 running of 1")
	said(t, confirm(oscar, say("restart engine/shop"), 200), "Restarted shop on engine")
	if len(engine.seen("POST /containers/"+id+"/restart")) != 1 {
		t.Fatalf("restarts: %v", engine.seen("POST"))
	}
	// The change is audited as the person's, through chat.
	var n int
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='container.restart' AND actor LIKE 'oscar via chatops:mattermost:%'`).Scan(&n); err != nil || n == 0 {
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE actor LIKE 'oscar%' AND details->>'via' LIKE 'chatops:mattermost:`+chatRoom+`:`+chatUser+`' AND details->>'route' LIKE '%/restart' OR details->>'route' LIKE '%{action}'`).Scan(&n); err != nil || n == 0 {
			t.Fatalf("the restart is not audited through chat (%v)", err)
		}
	}
	// A disabled account's chat account can do nothing.
	if _, err := f.app.Auth.DB.Exec(f.ctx, `UPDATE users SET status='disabled' WHERE username='oscar'`); err != nil {
		t.Fatal(err)
	}
	said(t, say("status"), "not active")

	// A Channel of the kind ChatOps posts alerts there, with buttons.
	f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "Chat", "kind": "chatops", "enabled": true, "minLevel": "info", "sendResolved": true, "destination": map[string]any{"fields": map[string]string{"channel": conn.Channels[0].ID}}}, 200)
	chat.take()
	if err := f.app.Alerts.Raise(f.ctx, alerts.Event{Key: "test:disk", Type: alerts.InstanceHealth, Level: "critical", Title: "Disk almost full", Message: "91% used"}); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Alerts.Deliver(f.ctx); err != nil {
		t.Fatal(err)
	}
	var posted string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline) && !strings.Contains(posted, "Disk almost full"); time.Sleep(50 * time.Millisecond) {
		posted += chat.take()
	}
	said(t, posted, "Disk almost full", "Acknowledge", "Resolve")
}

func (f tenancyFixture) tenantChatOps(cover func(...string), clean func(string, string, []byte), ann, otto, vera, ben *http.Client) {
	t := f.t
	chat := newChatServer(t, f.app)
	cover("GET /api/chatops", "GET /api/chatops/activity", "POST /api/chatops/connections", "PUT /api/chatops/connections/{id}", "DELETE /api/chatops/connections/{id}",
		"POST /api/chatops/connections/{id}/register", "POST /api/chatops/connections/{id}/test", "POST /api/chatops/links/code", "DELETE /api/chatops/links/{id}",
		"POST /api/chatops/requests/{id}/confirm", "POST /api/chatops/requests/{id}/cancel",
		"GET /api/chatops/connections/{id}/teams-app", "GET /api/chatops/config", "PUT /api/chatops/config", "POST /api/chatops/config/discard",
		"POST /api/chatops/config/publish", "GET /api/chatops/config/versions", "POST /api/chatops/config/versions/{number}/restore", "POST /api/chatops/config/try",
		"POST /api/chatops/config/test", "GET /api/chatops/roles", "GET /api/chatops/posts", "POST /api/chatops/posts",
		"POST /api/chatops/posts/preview", "PUT /api/chatops/posts/{id}", "DELETE /api/chatops/posts/{id}", "POST /api/chatops/posts/{id}/send")
	type connection struct {
		ID      string
		Version int
	}
	// The sign-ins are older than five minutes on a slow runner.
	if _, err := f.app.Auth.DB.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()`); err != nil {
		t.Fatal(err)
	}
	var alpha, bravo connection
	f.decode(f.expect(ben, "POST", "/api/chatops/connections", chatConnection("bravo-chat"), nil, 201, ""), &bravo)
	f.decode(f.expect(ann, "POST", "/api/chatops/connections", chatConnection("alpha-chat"), nil, 201, ""), &alpha)
	f.expect(vera, "POST", "/api/chatops/connections", chatConnection("no"), nil, 403, "")
	f.expect(vera, "GET", "/api/chatops/activity", nil, nil, 403, "")
	var private = chatConnection("inside")
	private["allowPrivate"] = true
	f.expect(ann, "POST", "/api/chatops/connections", private, nil, 400, "Connections inside a tenant reach public addresses only")
	for _, c := range []*http.Client{ann, otto, vera} {
		clean("alpha", "GET /api/chatops", f.expect(c, "GET", "/api/chatops", nil, nil, 200, ""))
	}
	// Bravo's connection, link and request do not exist in alpha.
	in := chatConnection("alpha-chat")
	in["version"] = bravo.Version
	f.expect(ann, "PUT", "/api/chatops/connections/"+bravo.ID, in, nil, 404, "")
	f.expect(ann, "DELETE", "/api/chatops/connections/"+bravo.ID, nil, nil, 404, "")
	f.expect(ann, "POST", "/api/chatops/connections/"+bravo.ID+"/register", nil, nil, 404, "")
	f.expect(ann, "POST", "/api/chatops/connections/"+bravo.ID+"/test", map[string]string{"channel": chatRoom}, nil, 404, "")
	f.expect(ann, "POST", "/api/chatops/links/code", map[string]string{"connectionId": bravo.ID}, nil, 404, "")
	in["version"] = alpha.Version
	f.expect(ann, "PUT", "/api/chatops/connections/"+alpha.ID, in, nil, 200, "")
	f.expect(ann, "POST", "/api/chatops/connections/"+alpha.ID+"/test", map[string]string{"channel": chatRoom}, nil, 200, "")
	// The platform can hold alpha's connections to a list of addresses.
	if _, err := f.app.Auth.DB.Exec(f.ctx, `UPDATE tenants SET egress_hosts='{chat.example.com}' WHERE slug='alpha'`); err != nil {
		t.Fatal(err)
	}
	if _, body := f.do(ann, "POST", "/api/chatops/connections/"+alpha.ID+"/test", map[string]string{"channel": chatRoom}, nil); !strings.Contains(string(body), "not among the outgoing addresses") {
		t.Fatalf("an address off the list: %s", body)
	}
	if _, err := f.app.Auth.DB.Exec(f.ctx, `UPDATE tenants SET egress_hosts='{}' WHERE slug='alpha'`); err != nil {
		t.Fatal(err)
	}
	link := func(c *http.Client, id, token string) string {
		t.Helper()
		var code struct{ Code string }
		f.decode(f.expect(c, "POST", "/api/chatops/links/code", map[string]string{"connectionId": id}, nil, 201, ""), &code)
		said(t, chat.say(t, f.srv.URL, f.app, id, token, "link "+code.Code), "now acts as")
		var view struct {
			Links []struct {
				ID   string
				Mine bool
			}
		}
		f.decode(f.expect(c, "GET", "/api/chatops", nil, nil, 200, ""), &view)
		for _, l := range view.Links {
			if l.Mine {
				return l.ID
			}
		}
		t.Fatal("the link is not listed")
		return ""
	}
	benLink := link(ben, bravo.ID, "bravo-chat-command-token")
	link(vera, alpha.ID, "alpha-chat-command-token")
	f.expect(ann, "DELETE", "/api/chatops/links/"+benLink, nil, nil, 404, "")
	// The same chat account is vera in alpha's connection and ben in
	// bravo's: each command stays in its connection's tenant.
	heard := chat.say(t, f.srv.URL, f.app, alpha.ID, "alpha-chat-command-token", "status")
	said(t, heard, "Servers: ")
	clean("alpha", "status from chat", []byte(heard))
	said(t, chat.say(t, f.srv.URL, f.app, alpha.ID, "alpha-chat-command-token", "alerts"), "not available here")
	// A request of bravo's cannot be confirmed or cancelled from alpha.
	var request string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `INSERT INTO chatops_requests(tenant_id,id,connection_id,channel,link_id,user_id,command,summary,sealed,confirm_in,created_at,expires_at)
 SELECT l.tenant_id,gen_random_uuid(),l.connection_id,$2,l.id,l.user_id,'restart','bravo restart','x','app',now(),now()+interval '10 minutes' FROM chatops_links l WHERE l.id::text=$1 RETURNING id::text`, benLink, chatRoom).Scan(&request); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", "/api/chatops/requests/"+request+"/confirm", nil, nil, 404, "")
	f.expect(ann, "POST", "/api/chatops/requests/"+request+"/cancel", nil, nil, 404, "")
	clean("alpha", "GET /api/chatops/activity", f.expect(ann, "GET", "/api/chatops/activity", nil, nil, 200, ""))
	clean("alpha", "GET /api/tenant/activity", f.expect(ann, "GET", "/api/tenant/activity", nil, nil, 200, ""))
	tenantPanels(t, f, ann, ben, vera, alpha.ID, bravo.ID, clean)
	f.expect(ann, "DELETE", "/api/chatops/connections/"+alpha.ID, nil, nil, 200, "")
}

// Each tenant has commands, messages and posts of its own.
func tenantPanels(t *testing.T, f tenancyFixture, ann, ben, vera *http.Client, alpha, bravo string, clean func(tenant, where string, body []byte)) {
	t.Helper()
	call := func(c *http.Client, method, path string, in any, want int) []byte {
		t.Helper()
		return f.expect(c, method, path, in, nil, want, "")
	}
	type document struct {
		Version   int
		Number    int
		Published struct{ Commands []struct{ Name string } }
	}
	channel := func(c *http.Client, id string) string {
		t.Helper()
		var o struct {
			Connections []struct {
				ID       string
				Channels []struct{ ID string }
			}
		}
		f.decode(call(c, "GET", "/api/chatops", nil, 200), &o)
		for _, x := range o.Connections {
			if x.ID == id {
				return x.Channels[0].ID
			}
		}
		t.Fatal("the connection is not listed")
		return ""
	}
	post := func(channel string) map[string]any {
		return map[string]any{"kind": "board", "name": "bravo board", "channel": channel, "enabled": true, "every": 15, "parts": []string{"servers"}}
	}
	publish := func(c *http.Client, connection, name string) (doc document) {
		t.Helper()
		f.decode(call(c, "GET", "/api/chatops/config", nil, 200), &doc)
		draft := map[string]any{"defaults": map[string]string{"answer": "person"}, "commands": []any{map[string]any{"id": "0d6a7a52-6f0f-4a55-9d0a-0123456789ab", "name": name, "help": "Opening hours", "kind": "reply", "reply": name, "channels": []string{channel(c, connection)}}}}
		f.decode(call(c, "PUT", "/api/chatops/config", map[string]any{"version": doc.Version, "draft": draft}, 200), &doc)
		f.decode(call(c, "POST", "/api/chatops/config/publish", map[string]any{"version": doc.Version}, 200), &doc)
		return doc
	}
	publish(ben, bravo, "bravo-hours")
	doc := publish(ann, alpha, "alpha-hours")
	if len(doc.Published.Commands) != 1 || doc.Published.Commands[0].Name != "alpha-hours" || doc.Number != 1 {
		t.Fatalf("alpha's commands: %+v", doc)
	}
	clean("alpha", "GET /api/chatops/config", call(ann, "GET", "/api/chatops/config", nil, 200))
	clean("alpha", "GET /api/chatops/config/versions", call(ann, "GET", "/api/chatops/config/versions", nil, 200))
	f.decode(call(ann, "POST", "/api/chatops/config/versions/1/restore", map[string]any{"version": doc.Version}, 200), &doc)
	call(ann, "POST", "/api/chatops/config/versions/2/restore", map[string]any{"version": doc.Version}, 404)
	call(ann, "POST", "/api/chatops/config/discard", map[string]any{"version": doc.Version}, 200)
	var theirs struct{ Links []struct{ ID string } }
	f.decode(call(ben, "GET", "/api/chatops", nil, 200), &theirs)
	call(ann, "POST", "/api/chatops/config/try", map[string]any{"command": "status", "link": theirs.Links[0].ID, "channel": channel(ben, bravo)}, 404)
	call(ann, "POST", "/api/chatops/config/test", map[string]any{"connectionId": bravo, "channel": channel(ben, bravo), "kind": "answer", "design": map[string]any{"title": "x"}}, 404)
	clean("alpha", "GET /api/chatops/roles", call(ann, "GET", "/api/chatops/roles", nil, 200))
	call(ann, "GET", "/api/chatops/connections/"+bravo+"/teams-app", nil, 404)

	var made struct{ ID string }
	f.decode(call(ben, "POST", "/api/chatops/posts", post(channel(ben, bravo)), 201), &made)
	call(ann, "POST", "/api/chatops/posts", post(channel(ben, bravo)), 404)
	clean("alpha", "GET /api/chatops/posts", call(ann, "GET", "/api/chatops/posts", nil, 200))
	clean("alpha", "POST /api/chatops/posts/preview", call(ann, "POST", "/api/chatops/posts/preview", map[string]any{"kind": "board", "name": "ours", "channel": channel(ann, alpha), "every": 15, "parts": []string{"servers"}}, 200))
	change := post(channel(ann, alpha))
	change["version"] = 1
	call(ann, "PUT", "/api/chatops/posts/"+made.ID, change, 404)
	call(ann, "POST", "/api/chatops/posts/"+made.ID+"/send", nil, 404)
	call(ann, "DELETE", "/api/chatops/posts/"+made.ID, nil, 404)
	for _, path := range []string{"/api/chatops/config", "/api/chatops/config/versions", "/api/chatops/posts", "/api/chatops/roles"} {
		call(vera, "GET", path, nil, 403)
	}
}
