package chatops

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// line is a platform's end of a connection Core makes.
type line struct {
	t    *testing.T
	srv  *httptest.Server
	came chan *websocket.Conn
}

func newLine(t *testing.T) *line {
	l := &line{t: t, came: make(chan *websocket.Conn, 10)}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		l.came <- c
		<-r.Context().Done()
	}))
	t.Cleanup(l.srv.Close)
	return l
}

func (l *line) next() *websocket.Conn {
	l.t.Helper()
	select {
	case c := <-l.came:
		return c
	case <-time.After(20 * time.Second):
		l.t.Fatal("Core did not connect")
		return nil
	}
}

func (l *line) say(c *websocket.Conn, x any) {
	l.t.Helper()
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if err := wsjson.Write(ctx, c, x); err != nil {
		l.t.Fatal(err)
	}
}

func (l *line) hear(c *websocket.Conn) map[string]any {
	l.t.Helper()
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	var x map[string]any
	if err := wsjson.Read(ctx, c, &x); err != nil {
		l.t.Fatal(err)
	}
	return x
}

func (r *rig) until(what string, f func() bool) {
	r.t.Helper()
	for i := 0; i < 400; i++ {
		if f() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	r.t.Fatal("waited for", what)
}

func (r *rig) dialing(c Connection) Connection {
	r.t.Helper()
	list, err := r.m.connections(tenant.AsPlatform(r.ctx), `id::text=$1`, c.ID)
	if err != nil || len(list) != 1 {
		r.t.Fatal(err)
	}
	return list[0]
}

// tie links a chat account without a code.
func (r *rig) tie(c Connection, u platform.User) {
	r.t.Helper()
	if _, err := r.m.DB.Exec(r.ctx, `INSERT INTO chatops_links(tenant_id,id,connection_id,chat_user,chat_name,user_id,created_at) VALUES(1,$1,$2,'U0ANN','ann',$3,now())`, platform.ID(), c.ID, u.ID); err != nil {
		r.t.Fatal(err)
	}
}

func ws(address string) string { return "ws" + strings.TrimPrefix(address, "http") }

// A connection Core makes takes commands like any other, without an address
// of Core, and ends with its settings.
func TestDialDiscord(t *testing.T) {
	r := newRig(t)
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": "e1", "name": "web-01", "status": "online"}}
	admin := r.user("ann", "admin")
	in := r.input("telegram")
	in.DialOut = true
	has(t, string(r.web(admin, "", "POST", "/api/chatops/connections", in, 400)), "cannot connect to Telegram")
	in = r.input("discord")
	in.DialOut = true
	has(t, string(r.web(admin, "", "POST", "/api/chatops/connections", in, 400)), "no setting publicKey")
	delete(in.Settings, "publicKey")
	c := r.connect(admin, in)
	if c.DialState != "connecting" {
		t.Fatal("state:", c.DialState)
	}
	// It needs no public address, and takes nothing that is posted to it.
	r.m.Base = func(context.Context) string { return "" }
	has(t, string(r.web(admin, "", "POST", "/api/chatops/connections/"+c.ID+"/register", nil, 200)), "Interactions Endpoint URL empty")

	l := newLine(t)
	r.chat.mu.Lock()
	r.chat.answers = map[string]any{"/gateway/bot": map[string]any{"url": ws(l.srv.URL)}}
	r.chat.mu.Unlock()
	ctx, stop := context.WithCancel(r.ctx)
	defer stop()
	go r.m.dialAll(ctx)
	conn := l.next()
	l.say(conn, map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 60000}})
	who := l.hear(conn)
	d := who["d"].(map[string]any)
	if who["op"] != 2.0 || d["token"] != "discord-bot-token" || d["intents"] != 0.0 {
		t.Fatal("identify:", who)
	}
	l.say(conn, map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]any{"session_id": "s1", "resume_gateway_url": ws(l.srv.URL), "application": map[string]string{"id": "123456789012"}}})
	r.until("the connection", func() bool { return r.dialing(c).DialState == "connected" })
	r.tie(c, admin)

	r.chat.take()
	press := func(id string, kind int, data map[string]any) {
		l.say(conn, map[string]any{"op": 0, "s": 2, "t": "INTERACTION_CREATE", "d": map[string]any{"id": id, "application_id": "123456789012", "type": kind, "token": "tok-" + id, "channel_id": room,
			"member": map[string]any{"user": map[string]any{"id": "U0ANN", "username": "ann"}}, "data": data}})
	}
	heard := func(path string) (out []sent) {
		r.chat.mu.Lock()
		defer r.chat.mu.Unlock()
		for _, x := range r.chat.sent {
			if strings.HasSuffix(x.path, path) {
				out = append(out, x)
			}
		}
		return out
	}
	press("9000001", 2, map[string]any{"name": "wmi", "options": []any{map[string]any{"name": "status", "type": 1}}})
	r.until("the answer", func() bool { return len(heard("/tok-9000001/messages/@original")) == 1 })
	first := heard("/interactions/9000001/tok-9000001/callback")
	if len(first) != 1 || first[0].body["type"] != 5.0 || first[0].auth != "" {
		t.Fatal("first answer:", first)
	}
	// The same one again does nothing more.
	press("9000001", 2, map[string]any{"name": "wmi", "options": []any{map[string]any{"name": "status", "type": 1}}})
	press("9000002", 4, map[string]any{"name": "wmi", "options": []any{map[string]any{"name": "status", "type": 1, "options": []any{map[string]any{"name": "name", "type": 3, "value": "web", "focused": true}}}}})
	r.until("suggestions", func() bool { return len(heard("/9000002/tok-9000002/callback")) == 1 })
	if x := heard("/9000002/tok-9000002/callback")[0]; x.body["type"] != 8.0 || !strings.Contains(string(x.raw), "web-01") {
		t.Fatal("suggestions:", string(x.raw))
	}
	if n := len(heard("/tok-9000001/messages/@original")); n != 1 {
		t.Fatal("answered", n, "times")
	}

	// Asked to come again, Core goes on where it was.
	l.say(conn, map[string]any{"op": 7})
	conn = l.next()
	l.say(conn, map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 60000}})
	if x := l.hear(conn); x["op"] != 6.0 || x["d"].(map[string]any)["session_id"] != "s1" || x["d"].(map[string]any)["seq"] != 2.0 {
		t.Fatal("resume:", x)
	}
	// A token that is refused is said, and not tried again and again.
	_ = conn.Close(4004, "")
	r.until("the problem", func() bool { return r.dialing(c).DialState == "problem" })
	has(t, r.dialing(c).DialProblem, "does not accept the bot token")
}

func TestDialSlack(t *testing.T) {
	r := newRig(t)
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": "e1", "name": "web-01", "status": "online"}}
	admin := r.user("ann", "admin")
	in := r.input("slack")
	in.DialOut = true
	in.Secrets = map[string]string{"botToken": "xoxb-example-token", "appToken": "xapp-example-token"}
	c := r.connect(admin, in)
	r.tie(c, admin)
	l := newLine(t)
	r.chat.mu.Lock()
	r.chat.answers = map[string]any{"/apps.connections.open": map[string]any{"ok": true, "url": ws(l.srv.URL)}}
	r.chat.mu.Unlock()
	ctx, stop := context.WithCancel(r.ctx)
	defer stop()
	go r.m.dialAll(ctx)
	conn := l.next()
	l.say(conn, map[string]any{"type": "hello"})
	r.until("the connection", func() bool { return r.dialing(c).DialState == "connected" })
	opened := false
	for _, x := range r.chat.take() {
		opened = opened || (x.path == "/apps.connections.open" && x.auth == "Bearer xapp-example-token")
	}
	if !opened {
		t.Fatal("the app-level token was not used")
	}
	send := func(id, kind string, payload any) {
		l.say(conn, map[string]any{"envelope_id": id, "type": kind, "payload": payload, "accepts_response_payload": true})
		if x := l.hear(conn); x["envelope_id"] != id {
			t.Fatal("not acknowledged:", x)
		}
	}
	answers := func(want string) func() bool {
		return func() bool {
			r.chat.mu.Lock()
			defer r.chat.mu.Unlock()
			for _, x := range r.chat.sent {
				if x.path == "/chat.postEphemeral" && strings.Contains(string(x.raw), want) {
					return true
				}
			}
			return false
		}
	}
	send("e1", "slash_commands", map[string]any{"team_id": "T0EXAMPLE", "user_id": "U0ANN", "user_name": "ann", "channel_id": room, "command": "/wmi", "text": "status"})
	r.until("the answer", answers("Status"))
	send("e2", "interactive", map[string]any{"type": "block_actions", "team": map[string]string{"id": "T0EXAMPLE"}, "user": map[string]string{"id": "U0ANN"}, "channel": map[string]string{"id": room}, "actions": []any{map[string]string{"value": "do:alerts:"}}})
	r.until("the button's answer", answers("Alerts"))
	// Another workspace's command is not taken.
	send("e3", "slash_commands", map[string]any{"team_id": "T0OTHER", "user_id": "U0ANN", "channel_id": room, "command": "/wmi", "text": "whoami"})
	send("e4", "events_api", map[string]any{})
	if answers("Who You Are")() {
		t.Fatal("another workspace was answered")
	}
	// Turned off, Core hangs up.
	in.Enabled, in.Version = false, c.Version
	r.web(admin, "", "PUT", "/api/chatops/connections/"+c.ID, in, 200)
	gone, done := context.WithTimeout(ctx, 15*time.Second)
	defer done()
	if _, _, err := conn.Read(gone); err == nil || gone.Err() != nil {
		t.Fatal("still connected:", err)
	}
	var o Overview
	_ = json.Unmarshal(r.web(admin, "", "GET", "/api/chatops", nil, 200), &o)
	if len(o.Connections) != 1 || !o.Connections[0].DialOut || strings.Join(o.Connections[0].Configured, ",") != "appToken,botToken" {
		t.Fatal("overview:", o.Connections)
	}
}
