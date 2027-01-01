package chatops

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// chat is a simulated chat platform: it takes what the bot sends and
// answers as each real one does. Nothing in these tests leaves the machine.
type chat struct {
	mu   sync.Mutex
	sent []sent
	srv  *httptest.Server
	// down refuses everything, and gone refuses changes of a message.
	down, gone bool
	// answers are fixed answers by path.
	answers map[string]any
}

type sent struct {
	method, path, auth string
	body               map[string]any
	list               []any
	kind               string
	raw                []byte
}

func (c *chat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	x := sent{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), kind: r.Header.Get("Content-Type"), raw: b}
	if json.Unmarshal(b, &x.body) != nil {
		_ = json.Unmarshal(b, &x.list)
	}
	c.mu.Lock()
	c.sent = append(c.sent, x)
	n := len(c.sent)
	fixed := c.answers[r.URL.Path]
	down, gone := c.down, c.gone && r.Method == "PATCH"
	c.mu.Unlock()
	if down || gone {
		platform.Error(w, map[bool]int{true: 503, false: 404}[down], "Unknown Message")
		return
	}
	if fixed != nil {
		platform.JSON(w, 200, fixed)
		return
	}
	id := strconv.Itoa(1000 + n)
	base := ""
	if c.srv != nil {
		base = c.srv.URL
	}
	platform.JSON(w, 200, map[string]any{"ok": true, "ts": id, "id": id, "name": "spaces/AAAAops/messages/" + id, "event_id": "$" + id, "result": map[string]any{"message_id": 1000 + n},
		"upload_url": base + "/upload", "file_id": "F0CHART", "file_infos": []map[string]string{{"id": "mmfile"}}, "content_uri": "mxc://example.com/chart"})
}

func (c *chat) take() []sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.sent
	c.sent = nil
	return out
}

// core is a simulated Core API: it records who called what.
type core struct {
	mu    sync.Mutex
	calls []call
	reply map[string]any
	fails map[string]int
}

type call struct {
	who, role, via, route, body string
	tenant                      tenant.ID
}

func (c *core) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	u := platform.CurrentUser(r)
	route := r.Method + " " + r.URL.Path
	c.mu.Lock()
	c.calls = append(c.calls, call{u.Username, u.Role, platform.Automation(r.Context()), route, string(b), tenant.Of(r.Context())})
	reply, fail := c.reply[route], c.fails[route]
	c.mu.Unlock()
	if fail != 0 {
		platform.Error(w, fail, "You do not have permission for this operation")
		return
	}
	if reply == nil {
		reply = []any{}
		if r.Method != "GET" {
			reply = map[string]any{"ok": true}
		}
	}
	platform.JSON(w, 200, reply)
}

func (c *core) made(route string) []call {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []call
	for _, x := range c.calls {
		if x.route == route {
			out = append(out, x)
		}
	}
	return out
}

type rig struct {
	t      *testing.T
	ctx    context.Context
	m      *Module
	chat   *chat
	core   *core
	public http.Handler
	now    time.Time
	key    ed25519.PrivateKey
	recent bool
	seq    int
	users  map[string]platform.User
	// roles are the Discord roles of whoever sends something.
	roles []string
	// at is the Discord channel things are sent from, the listed one if empty.
	at string
}

func newRig(t *testing.T) *rig {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "chatops_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));
 CREATE TABLE IF NOT EXISTS tenants(id bigint PRIMARY KEY,status text NOT NULL DEFAULT 'active');
 CREATE TABLE IF NOT EXISTS tenant_data_keys(tenant_id bigint PRIMARY KEY,wrapped text NOT NULL);
 INSERT INTO tenants SELECT generate_series(1,20) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db, vault); err != nil {
		t.Fatal("a second start:", err)
	}
	r := &rig{t: t, ctx: ctx, m: m, chat: &chat{}, core: &core{reply: map[string]any{}, fails: map[string]int{}}, now: time.Now(), recent: true, users: map[string]platform.User{}}
	r.chat.srv = httptest.NewServer(r.chat)
	t.Cleanup(r.chat.srv.Close)
	t.Cleanup(m.Wait)
	m.Client = r.chat.srv.Client()
	m.Hosts = map[string]string{}
	for name := range providers {
		m.Hosts[name] = r.chat.srv.URL
	}
	r.chat.answers = vouchedAnswers(r.chat.srv.URL)
	m.Now = func() time.Time { return r.now }
	m.API = r.core
	m.Base = func(context.Context) string { return "https://wmi.example.com" }
	m.Recent = func(w http.ResponseWriter, _ *http.Request) bool {
		if !r.recent {
			platform.Error(w, 403, "Confirm your sign-in")
		}
		return r.recent
	}
	m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		u, ok := r.users[id]
		return u, ok
	}
	mux := http.NewServeMux()
	m.RegisterPublic(mux)
	r.public = mux
	_, r.key, _ = ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{3}, 64)))
	return r
}

func (r *rig) user(name, role string) platform.User {
	r.t.Helper()
	u := platform.User{ID: platform.ID(), Username: name, Role: role}
	if _, err := r.m.DB.Exec(r.ctx, `INSERT INTO users(id,username,role,password_hash) VALUES($1,$2,$3,'')`, u.ID, name, role); err != nil {
		r.t.Fatal(err)
	}
	r.users[u.ID] = u
	return u
}

// web calls the management API as u, in tenant 1 or, with a tenant role,
// tenant 2.
func (r *rig) web(u platform.User, tenantRole, method, path string, in any, want int) []byte {
	r.t.Helper()
	b, _ := json.Marshal(in)
	mux := http.NewServeMux()
	r.m.Register(mux)
	ctx := platform.WithUser(tenant.With(r.ctx, tenant.Platform), u)
	if tenantRole != "" {
		ctx = tenant.WithRole(tenant.With(ctx, 2), tenantRole)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(b)).WithContext(ctx))
	r.m.Wait()
	if w.Code != want {
		r.t.Fatalf("%s %s as %s: %d, want %d: %s", method, path, u.Username, w.Code, want, w.Body)
	}
	return w.Body.Bytes()
}

var everything = Groups

const room = "C0EXAMPLE"

// inputs are a valid connection of each platform.
func (r *rig) input(name string) ConnectionInput {
	in := ConnectionInput{Provider: name, Name: name, Enabled: true, ConfirmIn: "app", AllowPrivate: false, Channels: []Channel{{Channel: r.room(name), Name: "Operations", Commands: everything}}}
	switch name {
	case "discord":
		in.Settings = map[string]string{"applicationId": "123456789012", "publicKey": hex.EncodeToString(r.key.Public().(ed25519.PublicKey))}
		in.Secrets = map[string]string{"botToken": "discord-bot-token"}
	case "slack":
		in.Settings = map[string]string{"teamId": "T0EXAMPLE"}
		in.Secrets = map[string]string{"botToken": "xoxb-example-token", "signingSecret": "slack-signing-secret"}
	case "teams":
		in.Settings = map[string]string{"clientId": teamsBot, "tenantId": teamsOrg}
		in.Secrets = map[string]string{"clientSecret": "teams-client-secret"}
	case "googlechat":
		in.Settings = map[string]string{"projectNumber": "123456789012"}
		in.Secrets = map[string]string{"serviceAccount": googleFile()}
	case "telegram":
		in.Secrets = map[string]string{"botToken": "123456789:AAExampleExampleExampleExample"}
	case "mattermost":
		in.Settings = map[string]string{"server": "https://chat.example.com"}
		in.Secrets = map[string]string{"botToken": "mattermost-bot-token", "commandToken": "mattermost-command-token"}
	case "matrix":
		in.Settings = map[string]string{"server": "https://matrix.example.com", "userId": "@wmi:example.com"}
		in.Secrets = map[string]string{"asToken": "matrix-as-token", "hsToken": "matrix-hs-token"}
	}
	return in
}

func (r *rig) room(name string) string {
	switch name {
	case "matrix":
		return "!ops:example.com"
	case "telegram":
		return "-100200300"
	case "teams":
		return "19:ops@thread.tacv2"
	case "googlechat":
		return "AAAAops"
	case "mattermost":
		return strings.Repeat("c", 26)
	}
	return room
}

func (r *rig) person(name string) string {
	switch name {
	case "matrix":
		return "@ann:example.com"
	case "telegram":
		return "4242"
	case "teams":
		return "29:ann"
	case "googlechat":
		return "1080042"
	case "mattermost":
		return strings.Repeat("a", 26)
	}
	return "U0ANN"
}

func (r *rig) connect(admin platform.User, in ConnectionInput) Connection {
	r.t.Helper()
	var c Connection
	if err := json.Unmarshal(r.web(admin, "", "POST", "/api/chatops/connections", in, 201), &c); err != nil {
		r.t.Fatal(err)
	}
	return c
}

// message is a request of a platform. spoil changes it after it was signed.
type message struct {
	user, channel, text, value string
	at                         time.Time
	id                         string
}

func (r *rig) secret(c Connection, key string) string {
	list, err := r.m.connections(r.ctx, `id::text=$1`, c.ID)
	if err != nil || len(list) != 1 {
		r.t.Fatal(err)
	}
	return list[0].secrets[key]
}

// request builds a platform's own request for x, signed as the platform
// signs.
func (r *rig) request(c Connection, x message) *http.Request {
	r.t.Helper()
	if x.user == "" {
		x.user = r.person(c.Provider)
	}
	if x.channel == "" {
		x.channel = r.room(c.Provider)
	}
	if x.at.IsZero() {
		x.at = r.now
	}
	if x.id == "" {
		r.seq++
		x.id = strconv.Itoa(700000 + r.seq)
	}
	path := "/hooks/chatops/" + c.ID
	ts := strconv.FormatInt(x.at.Unix(), 10)
	js := func(v any) []byte { b, _ := json.Marshal(v); return b }
	switch c.Provider {
	case "discord":
		in := map[string]any{"id": x.id, "application_id": "123456789012", "type": 2, "token": "interaction-token", "channel_id": x.channel, "member": map[string]any{"user": map[string]any{"id": x.user, "username": "Ann Example"}},
			"data": map[string]any{"name": "wmi", "options": []map[string]any{{"name": "command", "value": x.text}}}}
		if raw, ok := strings.CutPrefix(x.text, "\x00/"); ok {
			name, rest, _ := strings.Cut(raw, " ")
			options := []map[string]any{}
			for _, w := range split(rest) {
				k, v, _ := strings.Cut(w, "=")
				options = append(options, map[string]any{"name": k, "type": 3, "value": v})
			}
			in["data"] = map[string]any{"name": name, "options": options}
		}
		if x.value != "" {
			in["type"], in["data"], in["message"] = 3, map[string]any{"custom_id": x.value}, map[string]any{"id": "55"}
		}
		body := js(in)
		q := httptest.NewRequest("POST", path, bytes.NewReader(body))
		q.Header.Set("X-Signature-Timestamp", ts)
		q.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(r.key, append([]byte(ts), body...))))
		return q
	case "slack":
		f := url.Values{"team_id": {"T0EXAMPLE"}, "user_id": {x.user}, "user_name": {"ann"}, "channel_id": {x.channel}, "text": {x.text}, "trigger_id": {x.id}}
		if raw, ok := strings.CutPrefix(x.text, "\x00"); ok {
			name, rest, _ := strings.Cut(raw, " ")
			f.Set("command", name)
			f.Set("text", rest)
		}
		if x.value != "" {
			f = url.Values{"payload": {string(js(map[string]any{"type": "block_actions", "team": map[string]string{"id": "T0EXAMPLE"}, "user": map[string]string{"id": x.user}, "channel": map[string]string{"id": x.channel}, "trigger_id": x.id, "actions": []map[string]string{{"value": x.value}}}))}}
		}
		body := []byte(f.Encode())
		q := httptest.NewRequest("POST", path, bytes.NewReader(body))
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		q.Header.Set("X-Slack-Request-Timestamp", ts)
		q.Header.Set("X-Slack-Signature", slackSignature("slack-signing-secret", ts, body))
		return q
	case "telegram":
		id, _ := strconv.ParseInt(x.id, 10, 64)
		user, _ := strconv.ParseInt(x.user, 10, 64)
		room, _ := strconv.ParseInt(x.channel, 10, 64)
		msg := map[string]any{"message_id": 9, "date": x.at.Unix(), "from": map[string]any{"id": user, "username": "ann"}, "chat": map[string]any{"id": room}, "text": "/wmi@examplebot " + x.text}
		// A text that starts with a zero byte is sent as it is.
		if raw, ok := strings.CutPrefix(x.text, "\x00"); ok {
			msg["text"] = raw
		}
		in := map[string]any{"update_id": id, "message": msg}
		if x.value != "" {
			in = map[string]any{"update_id": id, "callback_query": map[string]any{"id": "cb", "from": msg["from"], "data": x.value, "message": msg}}
		}
		q := httptest.NewRequest("POST", path, bytes.NewReader(js(in)))
		q.Header.Set("X-Telegram-Bot-Api-Secret-Token", r.secret(c, "webhookSecret"))
		return q
	case "mattermost":
		if x.value != "" {
			until := strconv.FormatInt(r.now.Add(time.Hour).Unix(), 10)
			body := js(map[string]any{"user_id": x.user, "user_name": "ann", "channel_id": x.channel, "post_id": "p", "trigger_id": x.id,
				"context": map[string]string{"value": x.value, "until": until, "bound": "post", "sig": r.m.buttonSignature(c.ID, x.channel, x.value, until, "post", "p")}})
			q := httptest.NewRequest("POST", path, bytes.NewReader(body))
			q.Header.Set("Content-Type", "application/json")
			return q
		}
		f := url.Values{"token": {"mattermost-command-token"}, "user_id": {x.user}, "user_name": {"ann"}, "channel_id": {x.channel}, "text": {x.text}, "trigger_id": {x.id}}
		q := httptest.NewRequest("POST", path, strings.NewReader(f.Encode()))
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return q
	}
	if c.Provider == "teams" || c.Provider == "googlechat" {
		return vouchedRequest(c, x, path)
	}
	text := x.text
	if kind, id, _ := strings.Cut(x.value, ":"); x.value != "" {
		text = map[string]string{"yes": "confirm ", "no": "cancel "}[kind] + id
	}
	body := js(map[string]any{"events": []map[string]any{{"event_id": "$" + x.id, "type": "m.room.message", "room_id": x.channel, "sender": x.user, "origin_server_ts": x.at.UnixMilli(), "content": map[string]string{"msgtype": "m.text", "body": "!wmi " + text}}}})
	q := httptest.NewRequest("PUT", path+"/_matrix/app/v1/transactions/"+x.id, bytes.NewReader(body))
	q.Header.Set("Authorization", "Bearer matrix-hs-token")
	return q
}

// deliver sends a platform's request to Core and waits for the answer in
// chat.
func (r *rig) deliver(q *http.Request, want int) []byte {
	r.t.Helper()
	w := httptest.NewRecorder()
	r.public.ServeHTTP(w, q)
	r.m.Wait()
	if w.Code != want {
		r.t.Fatalf("the platform's request answered %d, want %d: %s", w.Code, want, w.Body)
	}
	return w.Body.Bytes()
}

// say sends a command and returns everything the bot sent back, as text.
func (r *rig) say(c Connection, text string) string {
	r.t.Helper()
	r.chat.take()
	r.deliver(r.request(c, message{text: text}), 200)
	return r.heard()
}

func (r *rig) press(c Connection, value string) string {
	r.t.Helper()
	r.chat.take()
	r.deliver(r.request(c, message{value: value}), 200)
	return r.heard()
}

func (r *rig) heard() string {
	b := &strings.Builder{}
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	for _, x := range r.chat.take() {
		_ = enc.Encode(x.body)
	}
	return b.String()
}

func has(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("%q is missing from: %s", w, got)
		}
	}
}

func (r *rig) link(c Connection, u platform.User) {
	r.t.Helper()
	var code Code
	if err := json.Unmarshal(r.web(u, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code); err != nil {
		r.t.Fatal(err)
	}
	typed := strings.TrimPrefix(strings.TrimPrefix(code.Command, "/wmi "), "!wmi ")
	has(r.t, r.say(c, typed), "now acts as "+u.Username)
}

var names = []string{"discord", "slack", "telegram", "mattermost", "matrix", "teams", "googlechat"}

// TestVerification: each platform's request is taken only with its own
// valid signature or secret, inside the time window, and once.
func TestVerification(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": platform.ID(), "name": "web-1"}}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			r.t = t
			c := r.connect(admin, r.input(name))
			r.link(c, admin)
			ok := r.request(c, message{text: "status", id: "880001"})
			body, _ := io.ReadAll(ok.Body)
			again := func(change func(*http.Request, []byte) []byte) *http.Request {
				q := httptest.NewRequest(ok.Method, ok.URL.Path, nil)
				q.Header = ok.Header.Clone()
				b := change(q, bytes.Clone(body))
				q.Body = io.NopCloser(bytes.NewReader(b))
				return q
			}
			same := func(_ *http.Request, b []byte) []byte { return b }
			calls := func() int { return len(r.core.made("GET /api/environments")) }

			before := calls()
			// No credential at all, and a wrong one.
			r.deliver(again(func(q *http.Request, b []byte) []byte {
				for _, h := range []string{"X-Signature-Ed25519", "X-Slack-Signature", "X-Telegram-Bot-Api-Secret-Token", "Authorization"} {
					q.Header.Del(h)
				}
				return bytes.Replace(b, []byte("mattermost-command-token"), nil, 1)
			}), 401)
			r.deliver(again(func(q *http.Request, b []byte) []byte {
				for _, h := range []string{"X-Signature-Ed25519", "X-Slack-Signature", "X-Telegram-Bot-Api-Secret-Token", "Authorization"} {
					if v := q.Header.Get(h); v != "" {
						// Not the last one: in base64 it may say nothing.
						other := "0"
						if v[len(v)-3] == '0' {
							other = "1"
						}
						q.Header.Set(h, v[:len(v)-3]+other+v[len(v)-2:])
					}
				}
				return bytes.Replace(b, []byte("mattermost-command-token"), []byte("mattermost-command-tokeN"), 1)
			}), 401)
			// A signed body that was changed (the platforms that sign it).
			if name == "discord" || name == "slack" {
				r.deliver(again(func(_ *http.Request, b []byte) []byte { return bytes.Replace(b, []byte("status"), []byte("alerts"), 1) }), 401)
			}
			// Too old, and from the future.
			for _, d := range []time.Duration{-6 * time.Minute, 6 * time.Minute} {
				if name == "mattermost" {
					break // It sends no time that can be checked.
				}
				want := 401
				if name == "telegram" || name == "matrix" {
					want = 200 // dropped, or the platform would send it for ever
				}
				r.deliver(r.request(c, message{text: "status", at: r.now.Add(d)}), want)
			}
			if calls() != before {
				t.Fatal("a refused request ran a command")
			}
			// The real one works, and its replay does nothing.
			r.chat.take()
			r.deliver(again(same), 200)
			if calls() != before+1 {
				t.Fatalf("the command ran %d times", calls()-before)
			}
			has(t, r.heard(), "Servers: 1 available")
			r.deliver(again(same), 200)
			if calls() != before+1 || r.heard() != "" {
				t.Fatal("a replayed request ran again")
			}
			var refused int
			if err := r.m.DB.QueryRow(r.ctx, `SELECT count(*) FROM audit WHERE action='auth.failed' AND details->>'provider'=$1`, name).Scan(&refused); err != nil || refused == 0 {
				t.Fatalf("refused requests are not audited: %d %v", refused, err)
			}
			// Another connection's address, and one turned off.
			q := r.request(c, message{text: "status"})
			q.URL.Path = strings.Replace(q.URL.Path, c.ID, platform.ID(), 1)
			r.deliver(q, 401)
			if _, err := r.m.DB.Exec(r.ctx, `UPDATE chatops_connections SET enabled=false WHERE id::text=$1`, c.ID); err != nil {
				t.Fatal(err)
			}
			r.deliver(r.request(c, message{text: "status"}), 401)
		})
	}
}

func TestPlatformChecks(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	// Discord's ping and Slack's address check are answered only when signed.
	d := r.connect(admin, r.input("discord"))
	body, ts := []byte(`{"type":1}`), strconv.FormatInt(r.now.Unix(), 10)
	ping := httptest.NewRequest("POST", "/hooks/chatops/"+d.ID, bytes.NewReader(body))
	ping.Header.Set("X-Signature-Timestamp", ts)
	ping.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(r.key, append([]byte(ts), body...))))
	has(t, string(r.deliver(ping, 200)), `"type":1`)
	s := r.connect(admin, r.input("slack"))
	body = []byte(`{"type":"url_verification","challenge":"example-challenge"}`)
	check := httptest.NewRequest("POST", "/hooks/chatops/"+s.ID, bytes.NewReader(body))
	check.Header.Set("Content-Type", "application/json")
	r.deliver(check, 401)
	check = httptest.NewRequest("POST", "/hooks/chatops/"+s.ID, bytes.NewReader(body))
	check.Header.Set("Content-Type", "application/json")
	check.Header.Set("X-Slack-Request-Timestamp", ts)
	check.Header.Set("X-Slack-Signature", slackSignature("slack-signing-secret", ts, body))
	has(t, string(r.deliver(check, 200)), "example-challenge")
	// A Mattermost button's signature holds for its channel, value, post and
	// time.
	mm := r.connect(admin, r.input("mattermost"))
	r.link(mm, admin)
	for _, change := range [][2]string{{"do:ack:1", "do:ack:2"}, {strings.Repeat("c", 26), strings.Repeat("d", 26)}, {`"post_id":"p"`, `"post_id":"q"`}, {`"bound":"post"`, `"bound":"user"`}} {
		q := r.request(mm, message{value: "do:ack:1"})
		b, _ := io.ReadAll(q.Body)
		q.Body = io.NopCloser(bytes.NewReader(bytes.ReplaceAll(b, []byte(change[0]), []byte(change[1]))))
		r.deliver(q, 401)
	}
	q := r.request(mm, message{value: "do:ack:1"})
	r.now = r.now.Add(2 * time.Hour)
	r.chat.take()
	has(t, string(r.deliver(q, 200)), "no longer works")
	if r.heard() != "" || len(r.core.calls) != 0 {
		t.Fatal("an expired button was taken")
	}
}

// TestLinking: only a one-time code made by the signed-in person links a
// chat account; a name never does.
func TestLinking(t *testing.T) {
	r := newRig(t)
	admin, ann := r.user("root", "admin"), r.user("ann", "viewer")
	c := r.connect(admin, r.input("slack"))
	// The chat name is "ann", which is someone's username: nothing follows
	// from that.
	has(t, r.say(c, "status"), "not linked")
	if len(r.core.calls) != 0 {
		t.Fatal("an unlinked account reached the API")
	}
	has(t, r.say(c, "link AAAA-AAAA-AAAA-AAAA"), "wrong or has expired")

	r.recent = false
	r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 403)
	r.recent = true
	var code Code
	_ = json.Unmarshal(r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
	var stored int
	_ = r.m.DB.QueryRow(r.ctx, `SELECT count(*) FROM chatops_codes WHERE digest LIKE '%'||$1||'%'`, code.Code).Scan(&stored)
	if stored != 0 {
		t.Fatal("the code is stored readable")
	}
	r.now = r.now.Add(codeLife + time.Second)
	has(t, r.say(c, "link "+code.Code), "wrong or has expired")
	r.link(c, ann)
	has(t, r.say(c, "whoami"), "You act as ann")
	// A code works once.
	_ = json.Unmarshal(r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
	r.say(c, "link "+code.Code)
	r.chat.take()
	r.deliver(r.request(c, message{user: "U0OTHER", text: "link " + code.Code}), 200)
	has(t, r.heard(), "wrong or has expired")

	// The person as they are now: their role, and nothing once they are
	// inactive.
	r.say(c, "status")
	if len(r.core.calls) == 0 {
		t.Fatal("a linked account's command did not reach the API")
	}
	if last := r.core.calls[len(r.core.calls)-1]; last.who != "ann" || last.role != "viewer" || !strings.HasPrefix(last.via, "chatops:slack:") {
		t.Fatalf("the command ran as %+v", last)
	}
	n := len(r.core.calls)
	delete(r.users, ann.ID)
	has(t, r.say(c, "status"), "not active")
	if len(r.core.calls) != n {
		t.Fatal("an inactive person's command reached the API")
	}
	r.users[ann.ID] = ann
	has(t, r.say(c, "unlink"), "Unlinked")
	has(t, r.say(c, "status"), "not linked")

	// Tries are limited.
	r.now = r.now.Add(time.Hour)
	for range linkTriesMinute + 1 {
		r.say(c, "link AAAA-AAAA-AAAA-AAAB")
	}
	_ = json.Unmarshal(r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
	has(t, r.say(c, "link "+code.Code), "Too many tries")
	r.now = r.now.Add(time.Minute)
	has(t, r.say(c, "link "+code.Code), "now acts as ann")

	// What people and chat apps do to a code does not matter, and a refusal
	// says what is wrong.
	fresh := func() string {
		r.now = r.now.Add(time.Minute)
		_ = json.Unmarshal(r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
		return code.Code
	}
	for _, typed := range []string{"/wmi link %s", "link <%s>", "link `%s`", "link code:%s", "link code: %s"} {
		has(t, r.say(c, fmt.Sprintf(typed, fresh())), "now acts as ann")
	}
	has(t, r.say(c, "link "+strings.ToLower(strings.ReplaceAll(fresh(), "-", " "))), "now acts as ann")
	has(t, r.say(c, "link "+strings.ReplaceAll(fresh(), "-", "\u2011")), "now acts as ann")
	has(t, r.say(c, "link"), "not a whole code")
	has(t, r.say(c, "link "+fresh()[:14]), "not a whole code")
	other := r.connect(admin, r.input("telegram"))
	r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: other.ID}, 201)
	_ = json.Unmarshal(r.web(ann, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: other.ID}, 201), &code)
	has(t, r.say(c, "link "+code.Code), "for the connection telegram", "Make one for slack")
}

// TestDiscordSubcommands: Discord lists each command with its inputs, reads
// them in any order, and is told of them when it still has the old form.
func TestDiscordSubcommands(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("discord"))
	registered := func() []any {
		t.Helper()
		for _, x := range r.chat.take() {
			if x.method == "PUT" && strings.HasSuffix(x.path, "/commands") {
				return x.list[0].(map[string]any)["options"].([]any)
			}
		}
		return nil
	}
	r.web(admin, "", "POST", "/api/chatops/connections/"+c.ID+"/register", nil, 200)
	subs := registered()
	top := len(subs)
	if top > 25 {
		t.Fatalf("%d subcommands", top)
	}
	var all []any
	for _, x := range subs {
		if sub := x.(map[string]any); sub["type"] == 2.0 {
			all = append(all, sub["options"].([]any)...)
			continue
		}
		all = append(all, x)
	}
	if len(all) != len(specs)+4 {
		t.Fatalf("%d commands", len(all))
	}
	for _, x := range all {
		sub := x.(map[string]any)
		if sub["type"] != 1.0 || sub["description"] == "" {
			t.Fatalf("not a subcommand: %v", sub)
		}
		optional := false
		for _, o := range sub["options"].([]any) {
			required := o.(map[string]any)["required"].(bool)
			if required && optional {
				t.Fatalf("Discord wants required inputs first: %v", sub)
			}
			optional = !required
		}
	}
	send := func(name string, in ...string) string {
		t.Helper()
		options := []map[string]any{}
		for i := 0; i < len(in); i += 2 {
			options = append(options, map[string]any{"name": in[i], "type": 3, "value": in[i+1]})
		}
		r.seq++
		body, _ := json.Marshal(map[string]any{"id": strconv.Itoa(800000 + r.seq), "application_id": "123456789012", "type": 2, "token": "interaction-token", "channel_id": room,
			"member": map[string]any{"user": map[string]any{"id": "U0ANN", "username": "ann"}}, "data": map[string]any{"name": "wmi", "options": []map[string]any{{"name": name, "type": 1, "options": options}}}})
		ts := strconv.FormatInt(r.now.Unix(), 10)
		q := httptest.NewRequest("POST", "/hooks/chatops/"+c.ID, bytes.NewReader(body))
		q.Header.Set("X-Signature-Timestamp", ts)
		q.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(r.key, append([]byte(ts), body...))))
		r.chat.take()
		r.deliver(q, 200)
		return r.heard()
	}
	var code Code
	_ = json.Unmarshal(r.web(admin, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
	if code.Command != "/wmi link code:"+code.Code {
		t.Fatal("the command to paste:", code.Command)
	}
	has(t, send("link", "code", code.Code), "now acts as root")
	has(t, send("help"), "WeManageIt Commands")
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": platform.ID(), "name": "web 1"}}
	has(t, send("status"), "Servers: 1")
	has(t, send("status", "name", "web 1"), "web 1")
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"id": platform.ID(), "key": "OPS", "name": "Operations"}}
	// The inputs' order is the command's, not the request's.
	has(t, send("chart", "metric", "nonsense", "server", "web 1"), "Use chart")
	if p := parse(Event{Words: discordWords(discordOption{Name: "run", Options: []discordOption{{Name: "values", Value: `a=1 b="two words"`}, {Name: "name", Value: "Nightly Job"}}})}); len(p.args) != 1 || p.args[0] != "Nightly Job" || p.values["b"] != "two words" {
		t.Fatalf("%+v", p)
	}
	// The old form still works, and has the new one registered.
	r.chat.take()
	r.deliver(r.request(c, message{text: "whoami"}), 200)
	if subs := registered(); len(subs) != top {
		t.Fatalf("an old command registered %d subcommands", len(subs))
	}
	r.deliver(r.request(c, message{text: "whoami"}), 200)
	if registered() != nil {
		t.Fatal("registered twice in a minute")
	}
}

func TestChannelsAndLimits(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	in := r.input("discord")
	in.Channels[0].Commands = []string{"alerts"}
	c := r.connect(admin, in)
	r.link(c, admin)
	n := len(r.core.calls)
	has(t, r.say(c, "status"), "does not allow status")
	r.deliver(r.request(c, message{channel: "C0ELSEWHERE", text: "alerts"}), 200)
	has(t, r.heard(), "not on the connection's list", "C0ELSEWHERE")
	if len(r.core.calls) != n {
		t.Fatal("a command from a channel that does not allow it reached the API")
	}
	has(t, r.say(c, "alerts"), "No open alerts")
	has(t, r.say(c, "help"), "alerts: Open alerts")
	// One person's commands a minute.
	r.now = r.now.Add(5 * time.Minute)
	n = len(r.core.calls)
	for range perUserMinute + 10 {
		r.say(c, "alerts")
	}
	if got := len(r.core.calls) - n; got != perUserMinute {
		t.Fatalf("%d commands ran in a minute, want %d", got, perUserMinute)
	}
}

// TestConfirmation: a command that changes something waits for its own
// person, in the app with a recent sign-in, works once and expires.
func TestConfirmation(t *testing.T) {
	r := newRig(t)
	admin, ann, ben := r.user("root", "admin"), r.user("ann", "operator"), r.user("ben", "operator")
	env := platform.ID()
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": env, "name": "web-1"}}
	r.core.reply["GET /api/environments/"+env+"/containers"] = []map[string]any{{"Id": "abc123", "Names": []string{"/shop"}, "State": "running"}}
	route := "POST /api/environments/" + env + "/containers/abc123/restart"
	c := r.connect(admin, r.input("discord"))
	r.link(c, ann)
	ask := func() string {
		t.Helper()
		has(t, r.say(c, "restart web-1/shop"), "Confirm in WeManageIt", "Restart the container shop on web-1")
		var id string
		if err := r.m.DB.QueryRow(r.ctx, `SELECT id::text FROM chatops_requests WHERE state='waiting' ORDER BY created_at DESC,expires_at DESC LIMIT 1`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := ask()
	// Not from chat, not by someone else, not without a recent sign-in.
	has(t, r.press(c, "yes:"+id), "Not Done")
	r.web(ben, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 404)
	r.recent = false
	r.web(ann, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 403)
	r.recent = true
	if len(r.core.made(route)) != 0 {
		t.Fatal("the container restarted without a confirmation")
	}
	has(t, string(r.web(ann, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 200)), "Restarted shop on web-1")
	if got := r.core.made(route); len(got) != 1 || got[0].who != "ann" || got[0].role != "operator" || got[0].via != "chatops:discord:"+room+":U0ANN" {
		t.Fatalf("the restart ran as %+v", got)
	}
	r.web(ann, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 404)
	// Cancelled and expired ones do nothing.
	id = ask()
	has(t, r.press(c, "no:"+id), "Cancelled")
	r.web(ann, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 404)
	id = ask()
	r.now = r.now.Add(requestLife + time.Second)
	r.web(ann, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 404)

	// Confirming in chat, where the connection allows it: only by the chat
	// account that asked.
	in := r.input("slack")
	in.ConfirmIn = "chat"
	s := r.connect(admin, in)
	r.link(s, ann)
	heard := r.say(s, "restart web-1/shop")
	at := strings.Index(heard, "yes:")
	if at < 0 {
		t.Fatalf("no confirm button: %s", heard)
	}
	value := heard[at : at+40]
	r.deliver(r.request(s, message{user: "U0BEN", value: value}), 200)
	has(t, r.heard(), "not linked")
	var code Code
	_ = json.Unmarshal(r.web(ben, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: s.ID}, 201), &code)
	r.deliver(r.request(s, message{user: "U0BEN", text: "link " + code.Code}), 200)
	r.chat.take()
	r.deliver(r.request(s, message{user: "U0BEN", value: value}), 200)
	has(t, r.heard(), "Not Done")
	if len(r.core.made(route)) != 1 {
		t.Fatal("someone else confirmed")
	}
	has(t, r.press(s, value), "Restarted shop on web-1")
	has(t, r.press(s, value), "Not Done")
	if len(r.core.made(route)) != 2 {
		t.Fatal("a confirmation worked twice, or not at all")
	}
	// What the API refuses is not done, and is said.
	r.core.fails[route] = 403
	heard = r.say(s, "restart web-1/shop")
	at = strings.Index(heard, "yes:")
	has(t, r.press(s, heard[at:at+40]), "You do not have permission")
}

func TestRunItems(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	allowed, other := platform.ID(), platform.ID()
	r.core.reply["GET /api/actions"] = []map[string]any{{"id": allowed, "name": "Clear Cache", "version": 3}, {"id": other, "name": "Drop Tables", "version": 1}}
	in := r.input("slack")
	in.ConfirmIn = "chat"
	in.Channels[0].Runnable = []string{"action:" + allowed}
	c := r.connect(admin, in)
	r.link(c, admin)
	has(t, r.say(c, `run "Drop Tables"`), "No allowed Action or Procedure")
	heard := r.say(c, `run "Clear Cache" password=hunter2hunter2 count=5`)
	has(t, heard, "Run the Action Clear Cache with count, password")
	if strings.Contains(heard, "hunter2") {
		t.Fatal("an argument's value was echoed")
	}
	at := strings.Index(heard, "yes:")
	has(t, r.press(c, heard[at:at+40]), "Started Clear Cache")
	made := r.core.made("POST /api/actions/" + allowed + "/run")
	if len(made) != 1 {
		t.Fatal("the Action did not run once")
	}
	has(t, made[0].body, `"version":3`, `"count":5`, `"password":"hunter2hunter2"`, `"source":"chatops"`)
	// Values stay out of the list, the audit trail and readable storage.
	var leaks int
	if err := r.m.DB.QueryRow(r.ctx, `SELECT (SELECT count(*) FROM audit WHERE audit::text LIKE '%hunter2%')+(SELECT count(*) FROM chatops_activity a WHERE a::text LIKE '%hunter2%')+(SELECT count(*) FROM chatops_requests q WHERE q::text LIKE '%hunter2%')`).Scan(&leaks); err != nil || leaks != 0 {
		t.Fatalf("%d leaks, %v", leaks, err)
	}
}

func TestAudit(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("telegram"))
	r.link(c, admin)
	r.say(c, "alerts")
	r.say(c, "nonsense")
	for command, outcome := range map[string]string{"alerts": "success", "nonsense": "denied"} {
		var actor, id, via, channel, chatUser string
		if err := r.m.DB.QueryRow(r.ctx, `SELECT actor,actor_id,details->>'provider',details->>'channel',details->>'chatUser' FROM audit WHERE action='chatops.command' AND resource=$1 AND outcome=$2`, command, outcome).Scan(&actor, &id, &via, &channel, &chatUser); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		if id != admin.ID || via != "telegram" || channel != "-100200300" || chatUser != "4242" || !strings.Contains(actor, "root via chatops:telegram") {
			t.Fatalf("audited as %s %s %s %s %s", actor, id, via, channel, chatUser)
		}
	}
	has(t, string(r.web(admin, "", "GET", "/api/chatops/activity", nil, 200)), `"nonsense"`, `"refused"`)
}

// TestSecrets: stored sealed, never returned, never said in chat, and
// typed again when the server changes.
func TestSecrets(t *testing.T) {
	r := newRig(t)
	admin, ann := r.user("root", "admin"), r.user("ann", "operator")
	for _, name := range names {
		in := r.input(name)
		b, _ := json.Marshal(in)
		mux := http.NewServeMux()
		r.m.Register(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/chatops/connections", bytes.NewReader(b)).WithContext(platform.WithUser(tenant.With(r.ctx, 1), admin)))
		var row string
		if err := r.m.DB.QueryRow(r.ctx, `SELECT c::text FROM chatops_connections c WHERE name=$1`, name).Scan(&row); err != nil {
			t.Fatal(err)
		}
		for _, v := range in.Secrets {
			if strings.Contains(w.Body.String(), v) || strings.Contains(row, v) {
				t.Fatalf("%s: a secret is readable", name)
			}
		}
		if !strings.Contains(row, "v2:") {
			t.Fatalf("%s: the secrets are not sealed to their row", name)
		}
	}
	all := string(r.web(admin, "", "GET", "/api/chatops", nil, 200))
	if strings.Contains(all, "token-") || strings.Contains(all, "xoxb-") || strings.Contains(all, "signing-secret") {
		t.Fatal("the overview shows a secret")
	}
	// People who do not manage see no settings or channels.
	mine := string(r.web(ann, "", "GET", "/api/chatops", nil, 200))
	if strings.Contains(mine, "T0EXAMPLE") || strings.Contains(mine, room) {
		t.Fatalf("a member sees a connection's settings: %s", mine)
	}
	r.web(ann, "", "POST", "/api/chatops/connections", r.input("slack"), 403)
	r.web(ann, "", "GET", "/api/chatops/activity", nil, 403)

	var c Connection
	list, _ := r.m.connections(r.ctx, `name='mattermost'`)
	c = list[0]
	in := r.input("mattermost")
	in.Version, in.Secrets = c.Version, nil
	in.Name = "renamed"
	r.web(admin, "", "PUT", "/api/chatops/connections/"+c.ID, in, 200)
	in.Version++
	in.Settings = map[string]string{"server": "https://elsewhere.example.com"}
	has(t, string(r.web(admin, "", "PUT", "/api/chatops/connections/"+c.ID, in, 400)), "enter the secrets again")

	// Whatever text Core holds, credentials in it do not reach chat.
	r.core.reply["GET /api/alerts"] = []map[string]any{{"id": 7, "level": "warning", "title": "Login failed for https://bot:pa55word@git.example.com with token=abcdef123456 xoxb-example-token @here"}}
	s := list[0]
	for _, x := range must(r.m.connections(r.ctx, `name='slack'`)) {
		s = x
	}
	r.link(s, admin)
	heard := r.say(s, "alerts")
	has(t, heard, "#7", "[hidden]")
	for _, leak := range []string{"pa55word", "abcdef123456", "xoxb-", "@here"} {
		if strings.Contains(heard, leak) {
			t.Fatalf("%q reached chat: %s", leak, heard)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestTenants(t *testing.T) {
	r := newRig(t)
	owner, member, staff := r.user("owner", "viewer"), r.user("member", "viewer"), r.user("root", "admin")
	in := r.input("discord")
	r.web(member, "operator", "POST", "/api/chatops/connections", in, 403)
	in.AllowPrivate = true
	r.web(owner, "owner", "POST", "/api/chatops/connections", in, 400)
	in.AllowPrivate = false
	var c Connection
	_ = json.Unmarshal(r.web(owner, "owner", "POST", "/api/chatops/connections", in, 201), &c)
	// The platform's administrators' page does not list it, nor can they
	// link to it.
	if strings.Contains(string(r.web(staff, "", "GET", "/api/chatops", nil, 200)), c.ID) {
		t.Fatal("a tenant's connection shows on the platform")
	}
	r.web(staff, "", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 404)
	r.web(staff, "", "DELETE", "/api/chatops/connections/"+c.ID, nil, 404)

	var code Code
	_ = json.Unmarshal(r.web(member, "operator", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
	has(t, r.say(c, "link "+code.Code), "now acts as member")
	server := platform.ID()
	r.core.reply["GET /api/tenant/servers"] = []map[string]any{{"id": server, "name": "shared-1", "online": true}}
	has(t, r.say(c, "status"), "Servers: 1 available")
	got := r.core.made("GET /api/tenant/servers")
	if len(got) != 1 || got[0].tenant != 2 || got[0].who != "member" {
		t.Fatalf("the command ran as %+v", got)
	}
	if len(r.core.made("GET /api/environments")) != 0 {
		t.Fatal("a tenant's command asked for the platform's servers")
	}
	has(t, r.say(c, "alerts"), "not available here")
	// Its trail is the tenant's.
	var trail int64
	if err := r.m.DB.QueryRow(r.ctx, `SELECT tenant_id FROM chatops_activity WHERE command='status'`).Scan(&trail); err != nil || trail != 2 {
		t.Fatalf("recorded in tenant %d: %v", trail, err)
	}
}

func TestAlertPosts(t *testing.T) {
	r := newRig(t)
	admin, ann := r.user("root", "admin"), r.user("ann", "operator")
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			r.t = t
			c := r.connect(admin, r.input(name))
			r.link(c, ann)
			a := alerts.Alert{ID: 42, Type: "observability_rule", Level: "warning", Title: "Disk almost full", Message: "91% used", StartedAt: r.now, Details: map[string]string{"rule_uid": "u1", "label.alertname": "DiskFull", "label.host": "web-1", "secret_hint": "do-not-show"}}
			n := alerts.Notification{Event: "open", Alert: a, Links: []alerts.Link{{Kind: "open", Label: "Open", URL: "https://wmi.example.com/#Alerts"}}}
			r.chat.take()
			if err := r.m.PostAlert(r.ctx, c.Channels[0].ID, n); err != nil {
				t.Fatal(err)
			}
			first := r.heard()
			has(t, first, "Disk almost full", "Acknowledge", "Silence 1 Hour", "Resolve")
			if strings.Contains(first, "do-not-show") {
				t.Fatal("an alert's details reached chat")
			}
			// A change edits the message and says so in its thread.
			n.Alert.Level = "critical"
			if err := r.m.PostAlert(r.ctx, c.Channels[0].ID, n); err != nil {
				t.Fatal(err)
			}
			has(t, r.heard(), "Critical: Disk almost full", "Now critical")
			n.Event = "resolve"
			if err := r.m.PostAlert(r.ctx, c.Channels[0].ID, n); err != nil {
				t.Fatal(err)
			}
			done := r.heard()
			has(t, done, "Resolved: Disk almost full")
			if strings.Contains(done, "Acknowledge") {
				t.Fatal("a resolved alert keeps its buttons")
			}
			// Its actions run as the person.
			r.core.reply["GET /api/alerts"] = []alerts.Alert{a}
			// Mattermost does not prove who asks, so the app confirms.
			acts := func(heard, want string) {
				t.Helper()
				if name == "mattermost" {
					has(t, heard, "Confirm in WeManageIt")
					heard = r.confirm(ann)
				}
				has(t, heard, want)
			}
			if name != "matrix" {
				acts(r.press(c, "do:silence:42"), "Silenced")
			} else {
				acts(r.say(c, "silence 42 1h"), "Silenced for 1h")
			}
			made := r.core.made("POST /api/observe/silences")
			last := made[len(made)-1]
			has(t, last.body, `"DiskFull"`, `"web-1"`)
			if last.who != "ann" {
				t.Fatalf("silenced as %s", last.who)
			}
			incident := platform.ID()
			r.m.IncidentOf = func(context.Context, int64) string { return incident }
			r.m.AlertsOf = func(context.Context, string) []int64 { return []int64{42} }
			acts(r.say(c, "ack 42"), "Acknowledged")
			if len(r.core.made("POST /api/incidents/"+incident+"/acknowledge")) != 1 {
				t.Fatal("the incident was not acknowledged")
			}
			r.m.IncidentChanged(r.ctx, incident, "incident.acknowledged", 9, "ann")
			r.m.Wait()
			has(t, r.heard(), "Incident INC-9 is acknowledged by ann")
			has(t, r.say(c, "resolve 43"), "no open alert")
		})
	}
}

func TestCommands(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("mattermost"))
	r.link(c, admin)
	env := platform.ID()
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": env, "name": "web-1", "kind": "docker", "connection": map[string]any{"lastSeen": r.now}}, {"id": platform.ID(), "name": "web-2", "connection": map[string]any{"lastSeen": r.now.Add(-time.Hour)}}}
	r.core.reply["GET /api/uptime/monitors"] = []map[string]any{{"name": "Shop", "state": map[string]string{"status": "down", "message": "HTTP 502"}}}
	has(t, r.say(c, "status"), "Servers: 1 available, 1 offline", "Down: Shop")
	has(t, r.say(c, "status shop"), "State: down", "HTTP 502")
	r.core.reply["GET /api/oncall/schedules"] = []map[string]any{{"name": "Primary", "onCall": map[string]any{"name": "Ann"}}, {"name": "Backup"}}
	has(t, r.say(c, "oncall"), "Primary: Ann", "Backup: nobody")
	policy, schedule := platform.ID(), platform.ID()
	r.core.reply["GET /api/escalation-policies"] = []map[string]any{{"id": policy, "name": "Shop"}}
	r.core.reply["GET /api/oncall/schedules"] = []map[string]any{{"id": platform.ID(), "name": "Shop"}, {"id": schedule, "name": "Night Shift"}}
	r.core.reply["POST /api/oncall/page"] = map[string]any{"incident": map[string]any{"id": platform.ID(), "number": 7}}
	has(t, r.say(c, "page Shop"), `"callback_id":"wmi:page"`)
	has(t, r.say(c, "page nobody The shop is down"), "No escalation policy or schedule")
	has(t, r.say(c, "page shop The shop is down"), "Page Shop: The shop is down", "Confirm in WeManageIt")
	if len(r.core.made("POST /api/oncall/page")) != 0 {
		t.Fatal("Mattermost alone paged someone")
	}
	has(t, r.confirm(admin), "Paged Shop")
	has(t, r.core.made("POST /api/oncall/page")[0].body, `"escalationPolicyId":"`+policy, "The shop is down")
	r.core.reply["POST /api/observe/query"] = map[string]any{"results": map[string]any{"A": map[string]any{"frames": []map[string]any{{"fields": []map[string]any{{"type": "time", "values": []int{1, 2, 3}}, {"type": "number", "values": []float64{0, 50, 100}}}}}}}}
	has(t, r.say(c, "chart web-1 cpu 6h"), "web-1 CPU, Last 6h", "▁▅█", "High 100.0%")
	has(t, r.say(c, "chart web-1 cpu 90d"), "The time is from")
	project, typ := platform.ID(), platform.ID()
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"id": project, "key": "OPS"}}
	r.core.reply["GET /api/work/issue-types"] = []map[string]any{{"id": platform.ID(), "level": 1}, {"id": typ, "level": 0}}
	r.core.reply["POST /api/work/issues"] = map[string]any{"key": "OPS-12"}
	has(t, r.say(c, "issue OPS Replace the fan in web-1"), "Confirm in WeManageIt")
	if len(r.core.made("POST /api/work/issues")) != 0 {
		t.Fatal("Mattermost alone created an issue")
	}
	has(t, r.confirm(admin), "Created OPS-12")
	has(t, r.core.made("POST /api/work/issues")[0].body, project, typ, "Replace the fan in web-1")
	open, person := "aaaaaaaa"+platform.ID()[8:], "bbbbbbbb"+platform.ID()[8:]
	r.core.reply["GET /api/approvals"] = []map[string]any{{"id": open, "title": "Deploy", "canRespond": true}, {"id": person, "title": "Delete volume", "canRespond": false, "why": "Approve it in the app"}}
	has(t, r.say(c, "approvals"), "aaaaaaaa: Deploy", "bbbbbbbb: Delete volume (answer in the app)")
	has(t, r.say(c, "approve bbbbbbbb"), "Answer in the App")
	has(t, r.say(c, "deny aaaaaaaa not today"), "Reject Deploy", "Confirm in WeManageIt")
	if n := len(r.core.made("POST /api/approvals/"+person+"/approve")) + len(r.core.made("POST /api/approvals/"+open+"/reject")); n != 0 {
		t.Fatal("an approval was answered without a confirmation")
	}
	// An edition without a module does not offer its commands.
	r.m.Serves = func(m string) bool { return m != "work" }
	has(t, r.say(c, "issue OPS again"), "not available here")
}

func TestText(t *testing.T) {
	if got := fmt.Sprint(split(`run "Clear Cache" a=1 'b c'  “d e”`)); got != "[run Clear Cache a=1 b c d e]" || len(split(`"" x`)) != 2 {
		t.Fatal(got)
	}
	for in, want := range map[string]string{
		"password=abc def":                 "password=[hidden] def",
		"API_KEY: 'x y' ok":                "API_KEY: [hidden] ok",
		"Authorization: Bearer abcdefgh12": "Authorization: [hidden]",
		"wmi_abcdefghijkl":                 "[hidden]",
		"https://u:p@example.com/x":        "https://[hidden]@example.com/x",
		"nothing here":                     "nothing here",
	} {
		if got := Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"@everyone", "@here", "@channel", "@all", "@room", "<@U0ANN>", "<@&123456>", "[x](https://example.com)", "![x](https://example.com/a.png)", "[x][y]", "![x][y]",
		"[y]: https://example.com", "https://example.com", "http://example.com", "tg://user", "WWW.example.com", "```"} {
		if s := plain("a " + bad + " b"); strings.Contains(s, bad) || strings.Contains(s, "://") || strings.Contains(s, "][") || strings.Contains(s, "]:") {
			t.Errorf("%q stays live: %q", bad, s)
		}
	}
	s := slackMessage(Message{Title: "<!here>", Lines: []string{"<!channel> <https://example.com|x>"}}, nil)
	if b := fmt.Sprint(s); strings.Contains(b, "<!") || strings.Contains(b, "<http") || s["parse"] != "none" {
		t.Fatal(b)
	}
	for name, p := range providers {
		if p.Verify == nil || p.Reply == nil || p.Post == nil || p.Edit == nil || p.Register == nil || p.Label == "" {
			t.Errorf("%s is not complete", name)
		}
	}
}

// TestPrivateAddresses: without the allowance a chat server on a private
// address is refused, and a tenant never has the allowance.
func TestPrivateAddresses(t *testing.T) {
	c := &chat{}
	srv := httptest.NewServer(c)
	defer srv.Close()
	m := &Module{}
	try := func(c Connection) error {
		return m.call(context.Background(), c, "GET", srv.URL, nil, nil, nil)
	}
	if try(Connection{tenant: tenant.Platform}) == nil || try(Connection{tenant: 2, AllowPrivate: true}) == nil {
		t.Fatal("a private address was reached")
	}
	if len(c.take()) != 0 {
		t.Fatal("the private server was asked")
	}
	if err := try(Connection{tenant: tenant.Platform, AllowPrivate: true}); err != nil {
		t.Fatal(err)
	}
}

// confirm confirms the newest waiting command of u in the app and returns
// the answer.
func (r *rig) confirm(u platform.User) string {
	r.t.Helper()
	return string(r.confirmAs(u, 200))
}

func (r *rig) confirmAs(u platform.User, want int) []byte {
	r.t.Helper()
	var id string
	if err := r.m.DB.QueryRow(r.ctx, `SELECT id::text FROM chatops_requests WHERE state='waiting' AND user_id::text=$1 ORDER BY created_at DESC,expires_at DESC LIMIT 1`, u.ID).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	out := r.web(u, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, want)
	r.chat.take()
	return out
}

func (r *rig) count(sql string, args ...any) int {
	r.t.Helper()
	var n int
	if err := r.m.DB.QueryRow(r.ctx, sql, args...).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// TestMattermostNeverChangesFromChat: whoever holds the command token can
// write anyone's name into a request, so chat alone changes nothing.
func TestMattermostNeverChangesFromChat(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	in := r.input("mattermost")
	in.ConfirmIn = "chat"
	c := r.connect(admin, in)
	if c.ConfirmIn != "app" {
		t.Fatalf("confirmIn is %s", c.ConfirmIn)
	}
	// One saved before, or changed behind Core's back.
	if _, err := r.m.DB.Exec(r.ctx, `UPDATE chatops_connections SET confirm_in='chat'`); err != nil {
		t.Fatal(err)
	}
	r.link(c, admin)
	env := platform.ID()
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": env, "name": "web-1"}}
	r.core.reply["GET /api/environments/"+env+"/containers"] = []map[string]any{{"Id": "abc123", "Names": []string{"/shop"}}}
	r.core.reply["GET /api/alerts"] = []alerts.Alert{{ID: 7, Title: "Disk full", Level: "warning"}}
	open := "aaaaaaaa" + platform.ID()[8:]
	r.core.reply["GET /api/approvals"] = []map[string]any{{"id": open, "title": "Deploy", "canRespond": true}}
	for _, text := range []string{"restart web-1/shop", "ack 7", "resolve 7", "approve aaaaaaaa", "deny aaaaaaaa no"} {
		heard := r.say(c, text)
		has(t, heard, "Confirm in WeManageIt")
		if strings.Contains(heard, "yes:") {
			t.Fatalf("%s offers a confirmation in chat", text)
		}
		var id string
		if err := r.m.DB.QueryRow(r.ctx, `SELECT id::text FROM chatops_requests WHERE confirm_in='app' ORDER BY created_at DESC,expires_at DESC LIMIT 1`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		has(t, r.say(c, "confirm "+id), "Confirm this in WeManageIt")
		has(t, r.press(c, "yes:"+id), "Confirm this in WeManageIt")
	}
	for _, x := range r.core.calls {
		if !strings.HasPrefix(x.route, "GET ") {
			t.Fatalf("chat alone did %s", x.route)
		}
	}
	// The overview tells the form.
	has(t, string(r.web(admin, "", "GET", "/api/chatops", nil, 200)), `"label":"Mattermost","settings":["server"],"secrets":["botToken","commandToken"],"appOnly":true`)
}

// TestMattermostButtons: a button works under its own post, or for the one
// person its answer was shown to.
func TestMattermostButtons(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("mattermost"))
	r.link(c, admin)
	c.secrets = map[string]string{"botToken": "x"}
	context := func(x sent) map[string]string {
		t.Helper()
		b, _ := json.Marshal(x.body)
		_, rest, ok := strings.Cut(string(b), `"context":`)
		if !ok {
			t.Fatalf("no button in %s", b)
		}
		var out map[string]string
		if err := json.NewDecoder(strings.NewReader(rest)).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	press := func(user, post string, button map[string]string, want int) {
		t.Helper()
		r.seq++
		b, _ := json.Marshal(map[string]any{"user_id": user, "channel_id": r.room("mattermost"), "post_id": post, "trigger_id": strconv.Itoa(r.seq), "context": button})
		q := httptest.NewRequest("POST", "/hooks/chatops/"+c.ID, bytes.NewReader(b))
		q.Header.Set("Content-Type", "application/json")
		r.deliver(q, want)
	}
	r.chat.take()
	id, err := r.m.post(r.ctx, c, r.room("mattermost"), "", Message{Title: "Alert", Buttons: []Button{{Label: "Resolve", Value: "do:resolve:1"}}})
	if err != nil {
		t.Fatal(err)
	}
	made := r.chat.take()
	if b, _ := json.Marshal(made[0].body); len(made) != 2 || strings.Contains(string(b), "context") || !strings.HasSuffix(made[1].path, "/posts/"+id+"/patch") {
		t.Fatalf("%+v", made)
	}
	button := context(made[1])
	press(r.person("mattermost"), id, button, 200)
	press(r.person("mattermost"), "another", button, 401)
	r.chat.take()
	r.m.reply(r.ctx, c, Event{UserID: r.person("mattermost"), ChannelID: r.room("mattermost")}, Message{Title: "Confirm First", Buttons: []Button{{Label: "Cancel", Value: "no:" + platform.ID()}}})
	answer := context(r.chat.take()[0])
	press(strings.Repeat("b", 26), "ephemeral", answer, 401)
	press(r.person("mattermost"), "ephemeral", answer, 200)
}

func TestSourceAddresses(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	in := r.input("mattermost")
	in.Addresses = []string{"example.com"}
	has(t, string(r.web(admin, "", "POST", "/api/chatops/connections", in, 400)), "IP addresses or ranges")
	in.Addresses = []string{" 203.0.113.7 ", "2001:db8::/32", "203.0.113.7", ""}
	c := r.connect(admin, in)
	if fmt.Sprint(c.Addresses) != "[203.0.113.7/32 2001:db8::/32]" {
		t.Fatal(c.Addresses)
	}
	from := func(address string, want int) {
		t.Helper()
		q := r.request(c, message{text: "help"})
		q.RemoteAddr = address
		r.deliver(q, want)
	}
	from("203.0.113.7:4000", 200)
	from("[2001:db8::5]:4000", 200)
	from("203.0.113.8:4000", 401)
	if r.count(`SELECT count(*) FROM audit WHERE details->>'reason'='the address is not allowed'`) != 1 {
		t.Fatal("the refusal is not audited")
	}
}

// TestUnverifiedCostsNothing: what nobody verified writes once a minute,
// and a flood is turned away without looking at it.
func TestUnverifiedCostsNothing(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("slack"))
	bad := func(address string, want int) {
		t.Helper()
		q := r.request(c, message{text: "status"})
		q.Header.Set("X-Slack-Signature", "v0=00")
		q.RemoteAddr = address
		r.deliver(q, want)
	}
	bad("198.51.100.1:1", 401)
	if _, err := r.m.DB.Exec(r.ctx, `UPDATE chatops_connections SET last_refused_at=NULL`); err != nil {
		t.Fatal(err)
	}
	for range refusedMinute - 1 {
		bad("198.51.100.1:1", 401)
	}
	bad("198.51.100.1:2", 429)
	if n := r.count(`SELECT count(*) FROM chatops_connections WHERE last_refused_at IS NOT NULL`); n != 0 {
		t.Fatal("every refused request writes the connection")
	}
	if n := r.count(`SELECT coalesce(sum(count),0) FROM chatops_rate WHERE key LIKE 'refused:%'`); n != 1 {
		t.Fatalf("%d refused requests were counted in the database", n)
	}
	if n := r.count(`SELECT count(*) FROM audit WHERE action='auth.failed'`); n != 1 {
		t.Fatalf("%d audit entries", n)
	}
	// The platform, at its own address, still gets through, with secrets
	// that are not opened again within the minute.
	vault := r.m.Vault
	r.m.Vault, _ = platform.NewVault(bytes.Repeat([]byte{9}, 32))
	has(t, r.say(c, "help"), "WeManageIt Commands")
	r.now = r.now.Add(2 * time.Minute)
	r.deliver(r.request(c, message{text: "help"}), 401)
	r.m.Vault = vault
	has(t, r.say(c, "help"), "WeManageIt Commands")
}

// TestOneAccountCannotExhaustTheConnection: limits count the account first,
// then its channel, then the connection.
func TestOneAccountCannotExhaustTheConnection(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("discord"))
	r.link(c, admin)
	r.now = r.now.Truncate(time.Minute).Add(5 * time.Minute)
	used := func(key string) int {
		t.Helper()
		return r.count(`SELECT coalesce(sum(count),0) FROM chatops_rate WHERE key LIKE $1||'%' AND window_start=$2`, key, r.now.UTC().Truncate(time.Minute))
	}
	seen := r.count(`SELECT count(*) FROM chatops_seen`)
	for range perConnectionMinute + 5 {
		r.deliver(r.request(c, message{user: "U0STRANGER", text: "status"}), 200)
	}
	if n := used("connection:") + used("channel:"); n != 0 {
		t.Fatalf("an unlinked account used %d of the shared limits", n)
	}
	if n := r.count(`SELECT count(*) FROM chatops_seen`) - seen; n != perUserMinute {
		t.Fatalf("%d deliveries were kept, want %d", n, perUserMinute)
	}
	for _, table := range []string{"chatops_activity WHERE chat_user='U0STRANGER'", "audit WHERE details->>'chatUser'='U0STRANGER'"} {
		// One for "not linked" and one for the limit.
		if n := r.count(`SELECT count(*) FROM ` + table); n != 2 {
			t.Fatalf("%d rows in %s", n, table)
		}
	}
	r.chat.take()
	has(t, r.say(c, "alerts"), "No open alerts")
	if used("connection:") != 1 || used("channel:") != 1 {
		t.Fatal("a linked account's command is not counted")
	}
	// A linked account past its own limit does not use its channel's.
	for range perUserMinute + 10 {
		r.say(c, "alerts")
	}
	if n := used("channel:"); n != perUserMinute {
		t.Fatalf("one account used %d of its channel's limit", n)
	}
	// A busy channel is held back on its own.
	if _, err := r.m.DB.Exec(r.ctx, `UPDATE chatops_rate SET count=$1 WHERE key LIKE 'channel:%'`, perChannelMinute); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.DB.Exec(r.ctx, `DELETE FROM chatops_rate WHERE key LIKE 'user:%'`); err != nil {
		t.Fatal(err)
	}
	r.m.events = minuteCounts{}
	has(t, r.say(c, "alerts"), "Too many commands in this channel")
	r.chat.take()
	r.deliver(r.request(c, message{channel: "C0OTHER", text: "whoami"}), 200)
	has(t, r.heard(), "You act as root")
}

// TestUnknownCommandsAreNotKept: what was typed after, or instead of, a
// command may be a link code.
func TestUnknownCommandsAreNotKept(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	c := r.connect(admin, r.input("slack"))
	for _, text := range []string{"lnik ABCD-EFGH-IJKL-MNOP", "ABCD-EFGH-IJKL-MNOP", "abcdefghijklmnop"} {
		r.say(c, text)
		r.now = r.now.Add(time.Minute)
	}
	r.link(c, admin)
	for _, text := range []string{"lnik ABCD-EFGH-IJKL-MNOP", "ABCD-EFGH-IJKL-MNOP", "abcdefghijklmnop"} {
		r.say(c, text)
	}
	if n := r.count(`SELECT (SELECT count(*) FROM audit a WHERE a::text ILIKE '%efgh%')+(SELECT count(*) FROM chatops_activity a WHERE a::text ILIKE '%efgh%')`); n != 0 {
		t.Fatalf("%d records hold the code", n)
	}
	if n := r.count(`SELECT count(*) FROM chatops_activity WHERE command='lnik'`); n != 2 {
		t.Fatalf("the command's name is recorded %d times", n)
	}
}

// TestRulesAreCheckedAgain: a request waits up to ten minutes, and what the
// channel allows, the connection and the person may change in between.
func TestRulesAreCheckedAgain(t *testing.T) {
	r := newRig(t)
	admin, ann := r.user("root", "admin"), r.user("ann", "operator")
	env, action := platform.ID(), platform.ID()
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": env, "name": "web-1"}}
	r.core.reply["GET /api/environments/"+env+"/containers"] = []map[string]any{{"Id": "abc123", "Names": []string{"/shop"}}}
	r.core.reply["GET /api/actions"] = []map[string]any{{"id": action, "name": "Clear Cache", "version": 1}}
	changes := func() int {
		n := 0
		for _, x := range r.core.calls {
			if !strings.HasPrefix(x.route, "GET ") {
				n++
			}
		}
		return n
	}
	for _, where := range []string{"app", "chat"} {
		in := r.input("slack")
		in.Name, in.ConfirmIn = where, where
		in.Channels[0].Runnable = []string{"action:" + action}
		c := r.connect(admin, in)
		r.link(c, ann)
		for name, tc := range map[string]struct {
			text   string
			change func(*ConnectionInput)
			says   string
		}{
			"group":    {"restart web-1/shop", func(in *ConnectionInput) { in.Channels[0].Commands = []string{"status"} }, "does not allow restart"},
			"runnable": {`run "Clear Cache"`, func(in *ConnectionInput) { in.Channels[0].Runnable = nil }, "does not allow that Action"},
			"channel":  {"restart web-1/shop", func(in *ConnectionInput) { in.Channels[0].Channel = "C0ELSE" }, map[string]string{"app": "no longer on", "chat": "not on the connection's list"}[where]},
		} {
			t.Run(where+" "+name, func(t *testing.T) {
				r.t = t
				r.now = r.now.Add(time.Minute)
				heard := r.say(c, tc.text)
				change := in
				change.Channels = []Channel{in.Channels[0]}
				tc.change(&change)
				put := func(in ConnectionInput) {
					t.Helper()
					in.Version, in.Secrets = r.count(`SELECT version FROM chatops_connections WHERE id::text=$1`, c.ID), nil
					r.web(admin, "", "PUT", "/api/chatops/connections/"+c.ID, in, 200)
				}
				put(change)
				if where == "app" {
					has(t, string(r.confirmAs(ann, 403)), tc.says)
				} else {
					at := strings.Index(heard, "yes:")
					has(t, r.press(c, heard[at:at+40]), tc.says)
				}
				put(in)
				if changes() != 0 {
					t.Fatal("a command the channel no longer allows ran")
				}
			})
		}
	}
}

// TestPage pages on-call at once where the platform proves who asks, and
// only in a channel that allows it.
func TestPage(t *testing.T) {
	r := newRig(t)
	admin := r.user("root", "admin")
	in := r.input("telegram")
	c := r.connect(admin, in)
	r.link(c, admin)
	schedule := platform.ID()
	r.core.reply["GET /api/escalation-policies"] = []map[string]any{}
	r.core.reply["GET /api/oncall/schedules"] = []map[string]any{{"id": schedule, "name": "Night Shift"}}
	r.core.reply["POST /api/oncall/page"] = map[string]any{"incident": map[string]any{"id": platform.ID(), "number": 7}}
	has(t, r.say(c, `page "Night Shift" The shop is down`), "Paged Night Shift", "The shop is down", "INC-7")
	has(t, r.core.made("POST /api/oncall/page")[0].body, `"scheduleId":"`+schedule, "Paged from chat by root")
}
