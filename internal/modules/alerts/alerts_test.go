package alerts

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/platform"
)

func TestRules(t *testing.T) {
	env, other := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	stack := Event{Key: "stack:s1", Type: StackState, Level: "warning", EnvironmentID: env, ResourceKind: "stack", ResourceID: "s1"}
	container := Event{Key: "container:x", Type: ContainerState, Level: "critical", EnvironmentID: other, ResourceKind: "container", ResourceID: other + "/web"}
	for name, c := range map[string]struct {
		a    Alerter
		want [2]bool
	}{
		"everything":         {Alerter{Enabled: true, MinLevel: "info"}, [2]bool{true, true}},
		"disabled":           {Alerter{MinLevel: "info"}, [2]bool{false, false}},
		"critical only":      {Alerter{Enabled: true, MinLevel: "critical"}, [2]bool{false, true}},
		"stack type only":    {Alerter{Enabled: true, MinLevel: "info", Types: []string{StackState}}, [2]bool{true, false}},
		"allow environment":  {Alerter{Enabled: true, MinLevel: "info", Allow: []Ref{{Kind: "environment", ID: env}}}, [2]bool{true, false}},
		"allow container":    {Alerter{Enabled: true, MinLevel: "info", Allow: []Ref{{Kind: "container", ID: other + "/WEB"}}}, [2]bool{false, true}},
		"block stack":        {Alerter{Enabled: true, MinLevel: "info", Block: []Ref{{Kind: "stack", ID: "s1"}}}, [2]bool{false, true}},
		"block environment":  {Alerter{Enabled: true, MinLevel: "info", Block: []Ref{{Kind: "environment", ID: other}}}, [2]bool{true, false}},
		"allow and block":    {Alerter{Enabled: true, MinLevel: "info", Allow: []Ref{{Kind: "environment", ID: env}}, Block: []Ref{{Kind: "stack", ID: "s1"}}}, [2]bool{false, false}},
		"other stack listed": {Alerter{Enabled: true, MinLevel: "info", Allow: []Ref{{Kind: "stack", ID: "s2"}}}, [2]bool{false, false}},
	} {
		if got := [2]bool{c.a.matches(stack), c.a.matches(container)}; got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	for row, want := range map[string]string{
		`{"State":"running","Status":"Up 2 hours"}`:               "good info",
		`{"State":"running","Status":"Up 2 hours (unhealthy)"}`:   "bad warning",
		`{"State":"exited","Status":"Exited (0) 5 seconds ago"}`:  "bad warning",
		`{"State":"exited","Status":"Exited (137) 1 minute ago"}`: "bad critical",
		`{"State":"restarting","Status":"Restarting (1)"}`:        "bad critical",
		`{"State":"paused","Status":"Up 1 hour (Paused)"}`:        "neutral info",
		`{"State":"created","Status":"Created"}`:                  "neutral info",
	} {
		var r map[string]any
		json.Unmarshal([]byte(row), &r)
		if state, level, _ := containerState(r); state+" "+level != want {
			t.Errorf("%s: %s %s, want %s", row, state, level, want)
		}
	}
}

// setup makes the module on a schema of its own. It has no time limit, so a
// test starts its own after it: on a busy machine making the tables alone
// took a test's minute. go test's -timeout ends one that hangs.
func setup(t *testing.T) *Module {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	// A plain pool: OpenDatabase would prepare the shared public schema too,
	// and wait for every other test package that does.
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "alerts_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	if _, err = agents.New(ctx, db, vault); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *Module) addAlerter(t *testing.T, ctx context.Context, a Alerter) string {
	t.Helper()
	if a.MinLevel == "" {
		a.MinLevel = "info"
	}
	if err := validate(a); err != nil {
		t.Fatal(err)
	}
	id := platform.ID()
	dest, _ := json.Marshal(a.Destination)
	allow, _ := json.Marshal(append([]Ref{}, a.Allow...))
	block, _ := json.Marshal(append([]Ref{}, a.Block...))
	if a.Types == nil {
		a.Types = []string{}
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO alerters(id,name,kind,enabled,destination,types,min_level,allow,block,send_resolved) VALUES($1,$2,$3,true,$4,$5,$6,$7,$8,$9)`,
		id, a.Name, a.Kind, m.Vault.Seal(string(dest)), a.Types, a.MinLevel, allow, block, a.SendResolved); err != nil {
		t.Fatal(err)
	}
	return id
}

type received struct {
	path, contentType string
	header            http.Header
	body              []byte
}

// smtpServer accepts one plain SMTP session per connection and records
// what it receives.
func smtpServer(t *testing.T) (string, int, func() []string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	got := []string{}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				say := func(s string) { conn.Write([]byte(s + "\r\n")) }
				say("220 test ESMTP")
				data := false
				var message strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if data {
						if line == ".\r\n" {
							data = false
							mu.Lock()
							got = append(got, message.String())
							mu.Unlock()
							say("250 queued")
						} else {
							message.WriteString(line)
						}
						continue
					}
					cmd := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(cmd, "EHLO"):
						say("250-test\r\n250 AUTH PLAIN")
					case strings.HasPrefix(cmd, "AUTH PLAIN"):
						message.WriteString("AUTH " + strings.TrimSpace(line[len("AUTH PLAIN"):]) + "\r\n")
						say("235 ok")
					case strings.HasPrefix(cmd, "MAIL FROM:<REFUSED@"):
						say("553 not your address")
					case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
						message.WriteString(strings.TrimSpace(line) + "\r\n")
						say("250 ok")
					case cmd == "DATA":
						data = true
						say("354 go")
					case cmd == "QUIT":
						say("221 bye")
						return
					default:
						say("250 ok")
					}
				}
			}()
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	return "127.0.0.1", port, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, got...) }
}

func TestDelivery(t *testing.T) {
	m := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var mu sync.Mutex
	got := map[string][]received{}
	fail := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		kind := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[0]
		got[kind] = append(got[kind], received{r.URL.Path, r.Header.Get("Content-Type"), r.Header.Clone(), body})
		if kind == "flaky" && fail > 0 {
			fail--
			http.Error(w, "try later", 503)
		}
	}))
	defer srv.Close()
	m.Telegram = srv.URL + "/telegram"
	host, port, mails := smtpServer(t)
	env := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'prod','unix:///var/run/docker.sock')`, env); err != nil {
		t.Fatal(err)
	}
	for _, a := range []Alerter{
		{Name: "slack", Kind: "slack", Destination: Destination{URL: srv.URL + "/slack/hook"}, SendResolved: true},
		{Name: "discord", Kind: "discord", Destination: Destination{URL: srv.URL + "/discord/hook"}},
		{Name: "telegram", Kind: "telegram", Destination: Destination{Token: "123:ABC", ChatID: "-1001"}},
		{Name: "ntfy", Kind: "ntfy", Destination: Destination{URL: srv.URL + "/ntfy/alerts", Token: "tk_1"}},
		{Name: "gotify", Kind: "gotify", Destination: Destination{URL: srv.URL + "/gotify", Token: "app-token"}},
		{Name: "apprise", Kind: "apprise", Destination: Destination{URL: srv.URL + "/apprise/notify/key", Targets: "mailto://x"}},
		{Name: "webhook", Kind: "webhook", Destination: Destination{URL: srv.URL + "/webhook/in", Secret: "s3cret", Headers: map[string]string{"X-Team": "ops"}}, SendResolved: true},
		{Name: "email", Kind: "email", Destination: Destination{Host: host, Port: port, Security: "none", Username: "alerts", Password: "pw", From: "WeManageIt <alerts@example.org>", To: []string{"ops@example.org"}}},
		{Name: "critical stacks only", Kind: "webhook", MinLevel: "critical", Types: []string{StackState}, Destination: Destination{URL: srv.URL + "/stacks"}},
	} {
		m.addAlerter(t, ctx, a)
	}
	ev := Event{Key: "container:" + env + "/web", Type: ContainerState, Level: "critical", EnvironmentID: env, ResourceKind: "container", ResourceID: env + "/web", ResourceName: "web", Title: "Container web stopped with exit code 1 on prod", Message: "Exited (1) · nginx:1"}
	if err := m.Raise(ctx, ev); err != nil {
		t.Fatal(err)
	}
	// Raising again changes nothing; the stack-only Alerter is not selected.
	if err := m.Raise(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	var sent int
	m.DB.QueryRow(ctx, `SELECT count(*) FROM alert_deliveries WHERE state='sent'`).Scan(&sent)
	if sent != 8 || len(got["stacks"]) != 0 {
		t.Fatalf("sent %d, stacks %d", sent, len(got["stacks"]))
	}
	text := func(kind string) string { return string(got[kind][0].body) }
	if !strings.Contains(text("slack"), `"text":"*🔴 CRITICAL: Container web stopped with exit code 1 on prod*\nExited (1) · nginx:1\nEnvironment: prod`) {
		t.Errorf("slack %s", text("slack"))
	}
	if !strings.Contains(text("discord"), `"content":"**🔴 CRITICAL`) || !strings.Contains(text("discord"), `"allowed_mentions"`) {
		t.Errorf("discord %s", text("discord"))
	}
	if got["telegram"][0].path != "/telegram/bot123:ABC/sendMessage" || !strings.Contains(text("telegram"), `"chat_id":"-1001"`) {
		t.Errorf("telegram %s %s", got["telegram"][0].path, text("telegram"))
	}
	if h := got["ntfy"][0].header; h.Get("Authorization") != "Bearer tk_1" || h.Get("Priority") != "5" || !strings.Contains(h.Get("Title"), "=?utf-8?q?") || !strings.HasPrefix(text("ntfy"), "Exited (1)") {
		t.Errorf("ntfy %v %s", h, text("ntfy"))
	}
	if g := got["gotify"][0]; g.path != "/gotify/message" || g.header.Get("X-Gotify-Key") != "app-token" || !strings.Contains(string(g.body), `"priority":8`) {
		t.Errorf("gotify %s %s", g.path, g.body)
	}
	if !strings.Contains(text("apprise"), `"type":"failure"`) || !strings.Contains(text("apprise"), `"urls":"mailto://x"`) {
		t.Errorf("apprise %s", text("apprise"))
	}
	hook := got["webhook"][0]
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(hook.body)
	if hook.header.Get("X-WMI-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) || hook.header.Get("X-Team") != "ops" || hook.header.Get("X-WMI-Event") != "alert.open" {
		t.Errorf("webhook headers %v", hook.header)
	}
	var payload struct {
		Event string
		Alert Alert
	}
	if json.Unmarshal(hook.body, &payload) != nil || payload.Event != "open" || payload.Alert.ResourceName != "web" || payload.Alert.Environment != "prod" {
		t.Errorf("webhook body %s", hook.body)
	}
	if m := mails(); len(m) != 1 || !strings.Contains(m[0], "AUTH AGFsZXJ0cwBwdw==") || !strings.Contains(m[0], "RCPT TO:<ops@example.org>") ||
		!strings.Contains(m[0], `From: "WeManageIt" <alerts@example.org>`) || !strings.Contains(m[0], "Subject: =?utf-8?q?") || !strings.Contains(m[0], "Exited (1) · nginx:1\r\n") {
		t.Errorf("email %q", m)
	}

	// Resolving notifies only Alerters that send resolutions.
	if err := m.Resolve(ctx, ev.Key, "Running again"); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if len(got["slack"]) != 2 || len(got["webhook"]) != 2 || len(got["discord"]) != 1 || !strings.Contains(string(got["slack"][1].body), "✅ Resolved: Container web") {
		t.Fatalf("resolve deliveries slack %d webhook %d discord %d", len(got["slack"]), len(got["webhook"]), len(got["discord"]))
	}

	// Escalation from warning to critical notifies again; a drop does not.
	stack := Event{Key: "stack:s1", Type: StackState, Level: "warning", EnvironmentID: env, ResourceKind: "stack", ResourceID: "s1", ResourceName: "shop", Title: "Stack shop is unhealthy on prod"}
	m.Raise(ctx, stack)
	stack.Level, stack.Title = "critical", "Stack shop is down on prod"
	m.Raise(ctx, stack)
	stack.Level = "warning"
	m.Raise(ctx, stack)
	m.Deliver(ctx)
	if len(got["stacks"]) != 1 || len(got["slack"]) != 4 {
		t.Fatalf("escalation stacks %d slack %d", len(got["stacks"]), len(got["slack"]))
	}

	// Failed deliveries are retried with backoff, then given up.
	flaky := m.addAlerter(t, ctx, Alerter{Name: "flaky", Kind: "slack", Destination: Destination{URL: srv.URL + "/flaky"}, Types: []string{ImageUpdate}})
	mu.Lock()
	fail = 1
	mu.Unlock()
	m.ImageUpdate(ctx, env, "prod", "nginx:1", "sha256:abc", []string{"web"})
	m.Deliver(ctx)
	var state, lastError string
	var attempts int
	var next time.Time
	m.DB.QueryRow(ctx, `SELECT state,attempts,last_error,next_attempt FROM alert_deliveries WHERE alerter_id=$1`, flaky).Scan(&state, &attempts, &lastError, &next)
	if state != "failed" || attempts != 1 || !strings.Contains(lastError, "HTTP 503") || time.Until(next) < 20*time.Second || time.Until(next) > 31*time.Second {
		t.Fatalf("retry %s %d %q %v", state, attempts, lastError, next)
	}
	m.DB.Exec(ctx, `UPDATE alert_deliveries SET next_attempt=now() WHERE alerter_id=$1`, flaky)
	m.Deliver(ctx)
	m.DB.QueryRow(ctx, `SELECT state,attempts FROM alert_deliveries WHERE alerter_id=$1`, flaky).Scan(&state, &attempts)
	if state != "sent" || attempts != 2 {
		t.Fatalf("after retry %s %d", state, attempts)
	}
	mu.Lock()
	fail = 10
	mu.Unlock()
	m.ImageUpdate(ctx, env, "prod", "nginx:1", "sha256:def", []string{"web"})
	waits := []time.Duration{}
	for i := 0; i < MaxAttempts+2; i++ {
		m.Deliver(ctx)
		if m.DB.QueryRow(ctx, `SELECT next_attempt FROM alert_deliveries WHERE alerter_id=$1 AND state='failed' ORDER BY id DESC LIMIT 1`, flaky).Scan(&next) == nil {
			waits = append(waits, time.Until(next).Round(time.Second))
		}
		m.DB.Exec(ctx, `UPDATE alert_deliveries SET next_attempt=now() WHERE alerter_id=$1 AND state IN ('pending','failed')`, flaky)
	}
	m.DB.QueryRow(ctx, `SELECT state,attempts FROM alert_deliveries WHERE alerter_id=$1 ORDER BY id DESC LIMIT 1`, flaky).Scan(&state, &attempts)
	if state != "exhausted" || attempts != MaxAttempts {
		t.Fatalf("give up %s %d", state, attempts)
	}
	// The waits double from 30 seconds and stop growing at an hour.
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute}
	if len(waits) != len(want) {
		t.Fatalf("waits %v", waits)
	}
	for i, w := range want {
		if d := waits[i] - w; d > 2*time.Second || d < -2*time.Second {
			t.Fatalf("wait %d: %v, want %v", i+1, waits[i], w)
		}
	}
	if backoff(9) != time.Hour || backoff(30) != time.Hour {
		t.Fatal("backoff is not bounded")
	}
	// Image updates are recorded as already-resolved events.
	var events int
	m.DB.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE type='image_update' AND resolved_at IS NOT NULL`).Scan(&events)
	if events != 2 {
		t.Fatalf("image update events %d", events)
	}
	// Errors never echo the destination address, which can hold a token.
	m.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("refused") })}
	err := m.send(ctx, Alerter{Kind: "telegram", Destination: Destination{Token: "999:SECRET", ChatID: "1"}}, Notification{Event: "test", Alert: Alert{Title: "t"}})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error %v", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPoll(t *testing.T) {
	m := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	direct, agent := platform.ID(), platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'direct','unix:///var/run/docker.sock'),($2,'edge',$3)`, direct, agent, "agent://"+agent); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO agents(id,last_seen) VALUES($1,now())`, agent); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	rows := map[string][]map[string]any{}
	stacks := []StackHealth{{ID: "s1", Name: "shop", Health: "healthy", Running: 2, Containers: 2}}
	down := false
	set := func(env, spec string) {
		var r []map[string]any
		json.Unmarshal([]byte(spec), &r)
		mu.Lock()
		rows[env] = r
		mu.Unlock()
	}
	m.Watch = Sources{
		Containers: func(_ context.Context, env string) ([]map[string]any, error) {
			mu.Lock()
			defer mu.Unlock()
			if env == direct && down {
				return nil, errors.New("connection refused")
			}
			return rows[env], nil
		},
		Stacks: func(_ context.Context, env string, _ []map[string]any) ([]StackHealth, error) {
			mu.Lock()
			defer mu.Unlock()
			if env == direct {
				return append([]StackHealth{}, stacks...), nil
			}
			return nil, nil
		},
	}
	open := func() map[string]string {
		r, _ := m.DB.Query(ctx, `SELECT key,level FROM alerts WHERE resolved_at IS NULL`)
		defer r.Close()
		out := map[string]string{}
		for r.Next() {
			var k, l string
			r.Scan(&k, &l)
			out[k] = l
		}
		return out
	}
	set(direct, `[{"Id":"1","Names":["/web"],"State":"running","Status":"Up 1 hour"},{"Id":"2","Names":["/old"],"State":"exited","Status":"Exited (1) 2 days ago"},
 {"Id":"3","Names":["/shop-api-1"],"State":"exited","Status":"Exited (1)","Labels":{"com.docker.compose.project":"shop"}},{"Id":"4","Names":["/wmi-backup-abc"],"State":"exited","Status":"Exited (0)"}]`)
	m.Poll(ctx)
	if o := open(); len(o) != 0 {
		t.Fatalf("conditions present at start were reported: %v", o)
	}
	set(direct, `[{"Id":"1","Names":["/web"],"State":"exited","Status":"Exited (137) 1 second ago","Image":"nginx:1"},{"Id":"2","Names":["/old"],"State":"exited","Status":"Exited (1) 2 days ago"}]`)
	stacks[0].Health, stacks[0].Running = "unhealthy", 1
	m.Poll(ctx)
	webKey, stackKey := "container:"+direct+"/web", "stack:s1"
	if o := open(); o[webKey] != "critical" || o[stackKey] != "warning" || len(o) != 2 {
		t.Fatalf("after changes %v", o)
	}
	var title string
	m.DB.QueryRow(ctx, `SELECT title FROM alerts WHERE key=$1`, webKey).Scan(&title)
	if title != "Container web stopped with exit code 137 on direct" {
		t.Fatalf("title %q", title)
	}
	stacks[0].Health, stacks[0].Running = "unhealthy", 0
	m.Poll(ctx)
	if o := open(); o[stackKey] != "critical" {
		t.Fatalf("stack down %v", o)
	}
	// Recovery and removal resolve; an unreachable engine needs two checks.
	set(direct, `[{"Id":"1","Names":["/web"],"State":"running","Status":"Up 1 second"}]`)
	stacks = nil
	m.Poll(ctx)
	if o := open(); len(o) != 0 {
		t.Fatalf("after recovery %v", o)
	}
	mu.Lock()
	down = true
	mu.Unlock()
	m.Poll(ctx)
	if o := open(); len(o) != 0 {
		t.Fatalf("one failure reported %v", o)
	}
	m.Poll(ctx)
	if o := open(); o["server:"+direct] != "critical" {
		t.Fatalf("unreachable %v", o)
	}
	mu.Lock()
	down = false
	mu.Unlock()
	m.DB.Exec(ctx, `UPDATE agents SET last_seen=now()-interval '10 minutes' WHERE id=$1`, agent)
	// Just after Core starts, agents get a full window to reconnect.
	m.Poll(ctx)
	if o := open(); o["server:"+agent] != "" {
		t.Fatalf("offline right after start %v", o)
	}
	m.started = time.Now().Add(-5 * time.Minute)
	m.Poll(ctx)
	if o := open(); o["server:"+agent] != "critical" || o["server:"+direct] != "" {
		t.Fatalf("agent offline %v", o)
	}
	var message string
	m.DB.QueryRow(ctx, `SELECT message FROM alerts WHERE key=$1 ORDER BY id DESC LIMIT 1`, "server:"+direct).Scan(&message)
	if message != "Docker answers again" {
		t.Fatalf("resolution message %q", message)
	}
	// Monitoring thresholds open, change and resolve usage alerts.
	m.UsageChange(ctx, agent, "disk", "warning", 85, 80)
	m.UsageChange(ctx, agent, "disk", "critical", 95, 90)
	if o := open(); o["usage:"+agent+":disk"] != "critical" {
		t.Fatalf("usage %v", o)
	}
	m.DB.QueryRow(ctx, `SELECT title FROM alerts WHERE key=$1`, "usage:"+agent+":disk").Scan(&title)
	if title != "Disk usage on edge is 95%" {
		t.Fatalf("usage title %q", title)
	}
	m.UsageChange(ctx, agent, "disk", "", 40, 0)
	if o := open(); o["usage:"+agent+":disk"] != "" {
		t.Fatalf("usage resolved %v", o)
	}
}

// TestFromAddress sends email from an address of its own, and from the mail
// settings' address when the server refuses that one.
func TestFromAddress(t *testing.T) {
	host, port, mails := smtpServer(t)
	m := &Module{}
	d := Destination{Host: host, Port: port, Security: "none", From: "WeManageIt <wmi@example.com>", To: []string{"ann@example.com"}}
	ctx := WithFromName(context.Background(), "Help Desk")
	for _, from := range []string{"support@example.com", "refused@example.com", ""} {
		if err := m.email(WithFromAddress(ctx, from), d, "Hello", "Text"); err != nil {
			t.Fatal(from, err)
		}
	}
	got := mails()
	if len(got) != 3 {
		t.Fatalf("%d messages", len(got))
	}
	for i, want := range [][]string{
		{"MAIL FROM:<support@example.com>", `From: "Help Desk" <support@example.com>`},
		{"MAIL FROM:<wmi@example.com>", `From: "Help Desk" <wmi@example.com>`, "Reply-To: <refused@example.com>"},
		{"MAIL FROM:<wmi@example.com>", `From: "Help Desk" <wmi@example.com>`},
	} {
		for _, w := range want {
			if !strings.Contains(got[i], w) {
				t.Errorf("message %d lacks %s:\n%s", i, w, got[i])
			}
		}
		if strings.Contains(got[i], "Reply-To") != (i == 1) {
			t.Errorf("message %d: Reply-To\n%s", i, got[i])
		}
	}
}
