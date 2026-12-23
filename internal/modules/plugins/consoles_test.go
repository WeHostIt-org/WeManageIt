package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// consoleManifest declares a console: watching needs the watch right and
// the allowWatch switch; typing needs the type right, the allowType switch
// and the Change Calendar, up to 20 characters and 3 lines a minute.
const consoleManifest = `{"id":"dev.example.twelve","name":"Twelve","version":"1.0.0","publisher":"Example","summary":"API 12 fixture","category":"cloud","license":"MIT","api":12,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true,"private":"internal"},
   {"id":"internal","label":"Private","type":"boolean"},
   {"id":"allowWatch","label":"Allow Watching","type":"boolean"},{"id":"allowType","label":"Allow Typing","type":"boolean"}]},
 "egress":["{url}"],
 "rights":[{"id":"watch","label":"Watch Consoles"},{"id":"type","label":"Type In Consoles"}],
 "consoles":[{"id":"server","label":"Console","open":"open","right":"watch","enabledBy":"allowWatch","audit":["server"],
   "input":{"right":"type","enabledBy":"allowType","max":20,"perMinute":3,"change":true}}],
 "handlers":{"open":{"file":"main.ts","export":"open","mode":"read"},"list":{"file":"main.ts","export":"list","mode":"read"}},
 "page":{"title":"Twelve","tabs":[{"id":"servers","label":"Servers","sections":[
   {"type":"table","source":"list","key":"id","columns":[{"key":"id","label":"ID"}],
    "detail":{"title":"Server","bind":{"server":"id"},"sections":[{"type":"console","console":"server"}]}}]}]}}`

// The open handler counts its runs, so each spec carries a new token.
const consoleHandlers = `
export const list = () => [{ id: "s1" }];
let n = 0;
export function open(args, ctx) {
  n++;
  return {
    socket: args.socket ? String(args.socket) : "ws" + String(ctx.connection.url).slice(4) + "/ws/" + args.server,
    origin: String(ctx.connection.url),
    auth: { event: "auth", args: ["tok-" + n] },
    after: [{ event: "send logs", args: [null] }],
    input: { event: "send command", args: ["{line}"] },
    output: [{ when: { event: "console output" }, text: "args.0" }, { when: { event: "status" }, status: "args.0" }],
    renew: [{ event: "token expiring" }],
  };
}`

// fakeConsole is the service's side: it records what it receives, answers
// an auth with output carrying control sequences, and echoes commands.
type fakeConsole struct {
	mu   sync.Mutex
	got  []string
	conn *websocket.Conn
}

func (f *fakeConsole) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

func (f *fakeConsole) say(msg string) {
	f.mu.Lock()
	c := f.conn
	f.mu.Unlock()
	if c != nil {
		_ = c.Write(context.Background(), websocket.MessageText, []byte(msg))
	}
}

// hangUp drops the service's side of the console without a close frame.
func (f *fakeConsole) hangUp() {
	f.mu.Lock()
	c := f.conn
	f.mu.Unlock()
	if c != nil {
		_ = c.CloseNow()
	}
}

func (f *fakeConsole) serve(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	f.mu.Lock()
	f.conn = c
	f.got = append(f.got, "origin "+r.Header.Get("Origin")+" path "+r.URL.Path)
	f.mu.Unlock()
	for {
		_, data, err := c.Read(context.Background())
		if err != nil {
			return
		}
		f.mu.Lock()
		f.got = append(f.got, string(data))
		f.mu.Unlock()
		var msg struct {
			Event string `json:"event"`
			Args  []any  `json:"args"`
		}
		_ = json.Unmarshal(data, &msg)
		switch msg.Event {
		case "auth":
			_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"event":"status","args":["running\u001b[0m"]}`))
			_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"event":"console output","args":["\u001b[31mHello\u001b[0m ‮world\u0007\r\nsecond​ line\u001b]0;title\u0007"]}`))
		case "send command":
			line, _ := msg.Args[0].(string)
			b, _ := json.Marshal(map[string]any{"event": "console output", "args": []any{"> " + line}})
			_ = c.Write(context.Background(), websocket.MessageText, b)
		}
	}
}

// TestConsoleRelay opens a plugin console and tries to get past what Core
// enforces for it: watching without the right or switch, typing without
// them, a used or someone else's ticket, the open handler called directly,
// a line that tries to change the message, control characters, too many
// lines, a freeze, and a right taken away while the console is open. It
// also checks the token stays in Core and the output arrives as plain text.
func TestConsoleRelay(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	// Starting the plugin's runtime takes long on a busy machine.
	m.ReadTimeout = 2 * time.Minute
	ctx := context.Background()
	consoleCheckEvery, consoleRenewGap = 300*time.Millisecond, 0
	defer func() { consoleCheckEvery, consoleRenewGap = 15*time.Second, 20*time.Second }()
	real := consoleClient
	defer func() { consoleClient = real }()
	// The test's service listens on this machine, which a console never
	// reaches: the first open below shows that, then the test lets it.
	var reach atomic.Bool
	consoleClient = func(private bool) (*http.Client, error) {
		if !reach.Load() {
			return real(private)
		}
		return egressClient("", private, "127.0.0.1")
	}
	other := platform.User{ID: platform.ID(), Username: "other", Role: "admin"}
	for _, u := range []platform.User{admin, other} {
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3) ON CONFLICT DO NOTHING`, u.ID, u.Username, u.Role); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	held := map[string]bool{}
	hold := func(right string, on bool) {
		mu.Lock()
		defer mu.Unlock()
		held[right] = on
	}
	m.Host.HoldsRight = func(_ context.Context, _, right string) bool {
		mu.Lock()
		defer mu.Unlock()
		return held[right]
	}
	frozen := false
	m.Host.ChangeGate = func(context.Context, platform.User, string, string, []string) error {
		mu.Lock()
		defer mu.Unlock()
		if frozen {
			return errors.New("a freeze is on")
		}
		return nil
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(consoleManifest)}, "main.ts": {Data: []byte(consoleHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)

	fake := &fakeConsole{}
	upstream := httptest.NewServer(http.HandlerFunc(fake.serve))
	defer upstream.Close()

	mux := http.NewServeMux()
	m.Register(mux)
	var who = admin
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), who)))
	}))
	defer core.Close()

	save := func(values map[string]string) string {
		t.Helper()
		raw, _ := json.Marshal(NamedConnectionInput{Name: "Panel " + platform.ID()[:6], Values: values})
		r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
		r.SetPathValue("id", p.ID)
		w := httptest.NewRecorder()
		m.saveNamedConnection(w, r)
		var saved struct{ ID string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
			t.Fatalf("connection: %d %s", w.Code, w.Body)
		}
		return saved.ID
	}
	conn := save(map[string]string{"url": upstream.URL, "internal": "true", "allowWatch": "true", "allowType": "true"})
	switchedOff := save(map[string]string{"url": upstream.URL, "internal": "true"})
	public := save(map[string]string{"url": upstream.URL, "allowWatch": "true"})
	plain := save(map[string]string{"url": "http://203.0.113.5:9", "allowWatch": "true"})

	var extra map[string]any
	ticket := func(c string) (int, ConsoleTicket) {
		t.Helper()
		args := map[string]any{"server": "s1"}
		for k, v := range extra {
			args[k] = v
		}
		raw, _ := json.Marshal(ConsoleTicketInput{Connection: c, Args: args})
		res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/consoles/server/tickets", "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var tk ConsoleTicket
		_ = json.NewDecoder(res.Body).Decode(&tk)
		return res.StatusCode, tk
	}
	// The browser session rides in a test header; ended says it was
	// signed out or revoked.
	var ended atomic.Bool
	m.Host.Session = func(r *http.Request) string { return r.Header.Get("X-Test-Session") }
	m.Host.SessionAlive = func(r *http.Request) func(context.Context) error {
		return func(context.Context) error {
			if ended.Load() {
				return errors.New("Your session ended; sign in again")
			}
			return nil
		}
	}
	dialSession := ""
	dial := func(tk ConsoleTicket) (*websocket.Conn, *http.Response, error) {
		h := http.Header{"Origin": {core.URL}}
		if dialSession != "" {
			h.Set("X-Test-Session", dialSession)
		}
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(core.URL, "http")+tk.Path, &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{consoleProtocol}})
	}
	var frames []string
	next := func(c *websocket.Conn) consoleFrame {
		t.Helper()
		// Only against hanging: longer than the runtime may take to start.
		rctx, stop := context.WithTimeout(ctx, 3*time.Minute)
		defer stop()
		_, data, err := c.Read(rctx)
		if err != nil {
			t.Fatalf("read: %v (frames so far %v)", err, frames)
		}
		frames = append(frames, string(data))
		var f consoleFrame
		_ = json.Unmarshal(data, &f)
		return f
	}
	until := func(c *websocket.Conn, want func(consoleFrame) bool) consoleFrame {
		t.Helper()
		for i := 0; i < 20; i++ {
			if f := next(c); want(f) {
				return f
			}
		}
		t.Fatalf("no such frame in %v", frames)
		return consoleFrame{}
	}

	// 1. No right, then a switch that is off: no ticket.
	if code, _ := ticket(conn); code != 403 {
		t.Fatalf("watching without the right: %d", code)
	}
	hold("plugin:"+p.ID+":watch", true)
	if code, _ := ticket(switchedOff); code != 403 {
		t.Fatalf("watching with the switch off: %d", code)
	}
	// A connection whose address may not be private gets no plain ws; the
	// reason reaches the person as the console closes.
	refused := func(conn, want string) {
		t.Helper()
		code, tk := ticket(conn)
		if code != 201 {
			t.Fatalf("ticket: %d", code)
		}
		c, _, err := dial(tk)
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		if f := next(c); f.Type != "closed" || !strings.Contains(f.Message, want) {
			t.Fatalf("want closed with %q, got %+v", want, f)
		}
	}
	refused(public, "private network")
	refused(plain, "must use wss")
	// A hostile open handler cannot point the console at another port,
	// even on the connection's own host: a console is not a tunnel.
	elsewhere := strings.Replace(upstream.URL, "http://", "ws://", 1)
	elsewhere = elsewhere[:strings.LastIndex(elsewhere, ":")] + ":5432/ws"
	extra = map[string]any{"socket": elsewhere}
	refused(conn, "not allowed")
	extra = map[string]any{"socket": "ws://10.1.2.3:6379/"}
	refused(conn, "port 6379")
	extra = nil

	// A console on a private connection still never reaches this machine.
	refused(conn, "Could not reach the console")
	reach.Store(true)

	// 2. The open handler cannot be called as a page handler.
	raw, _ := json.Marshal(CallInput{Connection: conn, Args: map[string]any{"server": "s1"}})
	res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/call/open", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, _ = out.ReadFrom(res.Body)
	res.Body.Close()
	if strings.Contains(out.String(), "tok-") || !strings.Contains(out.String(), "only WeManageIt runs it") {
		t.Fatalf("calling the open handler: %d %s", res.StatusCode, out.String())
	}

	// 3. Watching without the typing right.
	code, tk := ticket(conn)
	if code != 201 || tk.Input {
		t.Fatalf("ticket: %d %+v", code, tk)
	}
	// Someone else cannot use it, and it is gone after that try only if
	// used by its owner: the other person's try is refused.
	who = other
	if c, res, err := dial(tk); err == nil || res == nil || res.StatusCode != 404 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("another person used the ticket: %v", err)
	}
	who = admin
	code, tk = ticket(conn)
	if code != 201 {
		t.Fatalf("ticket: %d", code)
	}
	c, _, err := dial(tk)
	if err != nil {
		t.Fatal(err)
	}
	if f := until(c, func(f consoleFrame) bool { return f.Type == "ready" }); f.Input == nil || *f.Input {
		t.Fatalf("ready without the typing right: %+v", f)
	}
	if f := until(c, func(f consoleFrame) bool { return f.Type == "output" }); strings.Join(f.Lines, "|") != "Hello world|second line" {
		t.Fatalf("output not cleaned: %q", f.Lines)
	}
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"input","line":"stop"}`))
	if f := until(c, func(f consoleFrame) bool { return f.Type == "error" }); !strings.Contains(f.Message, "needs the Type In Consoles right") {
		t.Fatalf("typing without the right: %+v", f)
	}
	c.Close(websocket.StatusNormalClosure, "")
	if _, res, err := dial(tk); err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("a used ticket opened again: %v", err)
	}
	for _, g := range fake.received() {
		if strings.Contains(g, "send command") {
			t.Fatalf("a line went out without the right: %v", fake.received())
		}
	}

	// 4. Typing with the right: a line stays a string, control characters,
	// long lines, a freeze and a fourth line in a minute are refused.
	hold("plugin:"+p.ID+":type", true)
	code, tk = ticket(conn)
	if code != 201 || !tk.Input {
		t.Fatalf("ticket with the typing right: %d %+v", code, tk)
	}
	c, _, err = dial(tk)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	until(c, func(f consoleFrame) bool { return f.Type == "ready" && f.Input != nil && *f.Input })
	send := func(line string) {
		b, _ := json.Marshal(map[string]string{"type": "input", "line": line})
		_ = c.Write(ctx, websocket.MessageText, b)
	}
	send(`a"],"event":"x`)
	until(c, func(f consoleFrame) bool {
		return f.Type == "output" && strings.Contains(strings.Join(f.Lines, "\n"), "\n> ") || len(f.Lines) > 0 && strings.HasPrefix(f.Lines[0], "> ")
	})
	sent := fake.received()
	if last := sent[len(sent)-1]; last != `{"args":["a\"],\"event\":\"x"],"event":"send command"}` {
		t.Fatalf("the line changed the message: %s", last)
	}
	for line, want := range map[string]string{"say\u0007": "without control characters", strings.Repeat("x", 21): "up to 20 characters"} {
		send(line)
		if f := until(c, func(f consoleFrame) bool { return f.Type == "error" }); !strings.Contains(f.Message, want) {
			t.Fatalf("%q: %+v", line, f)
		}
	}
	mu.Lock()
	frozen = true
	mu.Unlock()
	send("stop")
	if f := until(c, func(f consoleFrame) bool { return f.Type == "error" }); !strings.Contains(f.Message, "Change Calendar") {
		t.Fatalf("typing in a freeze: %+v", f)
	}
	mu.Lock()
	frozen = false
	mu.Unlock()
	send("pwd=hunter2xy")
	send("three")
	send("four")
	if f := until(c, func(f consoleFrame) bool { return f.Type == "error" }); !strings.Contains(f.Message, "Up to 3 lines a minute") {
		t.Fatalf("a fourth line in a minute: %+v", f)
	}
	var lines int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='plugin.console.input' AND resource LIKE '%server=s1 line=%'`).Scan(&lines)
	if lines != 3 {
		t.Fatalf("audited lines: %d", lines)
	}
	// A password typed in a line reaches the service, not the audit trail.
	var leaked, masked int
	_ = db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE resource LIKE '%hunter2%'), count(*) FILTER (WHERE resource LIKE '%line=pwd=[redacted]%') FROM audit WHERE action='plugin.console.input'`).Scan(&leaked, &masked)
	if leaked != 0 || masked != 1 {
		t.Fatalf("typed password in the audit trail: %d leaked, %d masked", leaked, masked)
	}
	if !strings.Contains(strings.Join(fake.received(), "\n"), "pwd=hunter2xy") {
		t.Fatal("the line itself must still reach the service")
	}

	// 5. A renewal reruns the open handler and sends the new token.
	// The browser reads on meanwhile, as a real one does: Core closes a
	// console whose pings nobody answers.
	type ending struct {
		frame  consoleFrame
		frames []string
		err    error
	}
	watched := make(chan ending, 1)
	go func(c *websocket.Conn) {
		var out ending
		rctx, stop := context.WithTimeout(ctx, 6*time.Minute)
		defer stop()
		for out.err == nil && out.frame.Type != "closed" {
			var data []byte
			if _, data, out.err = c.Read(rctx); out.err == nil {
				out.frames = append(out.frames, string(data))
				out.frame = consoleFrame{}
				_ = json.Unmarshal(data, &out.frame)
			}
		}
		watched <- out
	}(c)
	fake.say(`{"event":"token expiring"}`)
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		n := 0
		for _, g := range fake.received() {
			if strings.HasPrefix(g, `{"args":["tok-`) {
				n++
			}
		}
		if n >= 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 6. Taking the watching right away closes the console.
	hold("plugin:"+p.ID+":watch", false)
	end := <-watched
	frames = append(frames, end.frames...)
	if end.err != nil || !strings.Contains(end.frame.Message, "Watch Consoles") {
		t.Fatalf("closing reason: %+v (%v, frames so far %v)", end.frame, end.err, frames)
	}
	auths := 0
	for _, g := range fake.received() {
		if strings.Contains(g, `"event":"auth"`) {
			auths++
		}
	}
	if auths < 3 {
		t.Fatalf("the renewed token was not sent: %v", fake.received())
	}
	// The token never reached the browser.
	for _, f := range frames {
		if strings.Contains(f, "tok-") {
			t.Fatalf("a token reached the browser: %s", f)
		}
	}
	var opened int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='plugin.console.open' AND resource=$1`, p.ID+"/console:server server=s1").Scan(&opened)
	if opened < 2 {
		t.Fatalf("console opens audited: %d", opened)
	}

	// 7. A ticket works only in the browser session it was made in.
	hold("plugin:"+p.ID+":watch", true)
	if code, tk = ticket(conn); code != 201 {
		t.Fatalf("ticket: %d", code)
	}
	dialSession = "another-session"
	if c, res, err := dial(tk); err == nil || res == nil || res.StatusCode != 404 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("a ticket from another session opened: %v", err)
	}
	dialSession = ""
	// A hostile page in the person's browser cannot open it with their
	// cookie, even holding a fresh ticket: its Origin is not WeManageIt's,
	// and without the console's subprotocol the upgrade is refused too.
	if code, tk = ticket(conn); code != 201 {
		t.Fatalf("ticket: %d", code)
	}
	for _, h := range []http.Header{{"Origin": {"https://evil.example"}}, {"Origin": {"null"}}, {}} {
		c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(core.URL, "http")+tk.Path, &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{consoleProtocol}})
		if err == nil || res == nil || res.StatusCode != 403 {
			if c != nil {
				c.CloseNow()
			}
			t.Fatalf("origin %v: %v", h, err)
		}
	}
	if c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(core.URL, "http")+tk.Path, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {core.URL}}, Subprotocols: []string{"x" + consoleProtocol}}); err == nil || res == nil || res.StatusCode != 400 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("without the subprotocol: %v", err)
	}
	// The ticket was not used up by the refused tries.
	if c, _, err := dial(tk); err != nil {
		t.Fatalf("the person's own try: %v", err)
	} else {
		c.CloseNow()
	}

	// 8. A session that ends sends no further line, and the console closes
	// at once rather than at the next check.
	consoleCheckEvery = time.Hour
	openReady := func() *websocket.Conn {
		t.Helper()
		code, tk := ticket(conn)
		if code != 201 {
			t.Fatalf("ticket: %d", code)
		}
		c, _, err := dial(tk)
		if err != nil {
			t.Fatal(err)
		}
		until(c, func(f consoleFrame) bool { return f.Type == "ready" })
		return c
	}
	c = openReady()
	ended.Store(true)
	line, _ := json.Marshal(map[string]string{"type": "input", "line": "after-signout"})
	_ = c.Write(ctx, websocket.MessageText, line)
	if f := until(c, func(f consoleFrame) bool { return f.Type == "closed" }); !strings.Contains(f.Message, "session ended") {
		t.Fatalf("typing after the session ended: %+v", f)
	}
	c.CloseNow()
	ended.Store(false)
	for _, g := range fake.received() {
		if strings.Contains(g, "after-signout") {
			t.Fatal("a line went out after the session ended")
		}
	}

	// 9. Updating or replacing the plugin closes its open consoles.
	consoleCheckEvery = 300 * time.Millisecond
	c = openReady()
	if _, err := db.Exec(ctx, `UPDATE plugins SET digest=digest||'-next' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if f := until(c, func(f consoleFrame) bool { return f.Type == "closed" }); !strings.Contains(f.Message, "updated or replaced") {
		t.Fatalf("after an update: %+v", f)
	}
	c.CloseNow()
	// Later tickets are for the plugin as it is now.
	if _, err := db.Exec(ctx, `UPDATE plugins SET digest=replace(digest,'-next','') WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}

	// 10. No goroutine or connection is left behind on any way a console
	// ends: the browser closes, the service hangs up, the address is
	// refused, or the person's right goes.
	consoleCheckEvery = 300 * time.Millisecond
	settle := func() int {
		http.DefaultClient.CloseIdleConnections()
		time.Sleep(500 * time.Millisecond)
		return runtime.NumGoroutine()
	}
	before := settle()
	for i := 0; i < 3; i++ {
		c = openReady()
		c.Close(websocket.StatusNormalClosure, "")

		c = openReady()
		fake.hangUp()
		until(c, func(f consoleFrame) bool { return f.Type == "closed" })
		c.CloseNow()

		extra = map[string]any{"socket": "ws://10.1.2.3:6379/"}
		refused(conn, "port 6379")
		extra = nil

		c = openReady()
		hold("plugin:"+p.ID+":watch", false)
		until(c, func(f consoleFrame) bool { return f.Type == "closed" })
		c.CloseNow()
		hold("plugin:"+p.ID+":watch", true)
	}
	deadline = time.Now().Add(2 * time.Minute)
	after := settle()
	for after > before+3 && time.Now().Before(deadline) {
		after = settle()
	}
	if after > before+3 {
		buf := make([]byte, 1<<20)
		t.Fatalf("goroutines: %d before, %d after\n%s", before, after, buf[:runtime.Stack(buf, true)])
	}
	consoleOpenMu.Lock()
	open := consoleOpen["plugin:"+p.ID]
	consoleOpenMu.Unlock()
	if open != 0 {
		t.Fatalf("%d consoles still counted open", open)
	}
}
