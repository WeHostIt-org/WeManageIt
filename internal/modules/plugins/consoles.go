package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
)

// Live consoles (plugin API 12, pluginkit/api12.go). The browser asks for a
// ticket with a JSON request, then opens a WebSocket with it. Core checks
// the person may watch (the connection's role, the console's right and
// switch), runs the plugin's open handler itself for the socket and its
// messages, dials that socket through its checked dialer, and relays the
// output to the browser as plain lines with terminal control sequences
// stripped. A line typed in the browser is sent only when the person holds
// the input's right, its switch is on and the Change Calendar allows it,
// checked for every line, within a length and a rate, and audited. The
// checks for watching run again every few seconds; the console closes when
// they fail, after 30 minutes, or when either side closes.
//
// What the open handler returns, a panel's short-lived token for example,
// stays in Core: the browser gets text, a status word and notices only.

const consoleProtocol = "wmi.plugin-console.v1"

// Limits of a console.
const (
	consoleTicketTTL   = time.Minute
	consoleMaxSession  = 30 * time.Minute
	consoleMaxMessage  = 1 << 20
	consoleMaxTotal    = 64 << 20
	consoleLineRunes   = 2000
	consoleLinesPerSec = 200
	consoleMaxArgs     = 16
	// consolePending bounds the output waiting for a slow browser.
	consolePending = 1 << 20
)

// consoleTicket is bound to the person, their browser session, the plugin
// as installed (its digest), the console, connection, scope and the open
// handler's input.
type consoleTicket struct {
	user, session, plugin, digest, console, conn, scope string
	args                                                map[string]any
	expires                                             time.Time
	// tenant is the tenant it was asked for in, 0 on the platform, and role
	// what the person was there; conn then names the tenant's scope.
	tenant tenant.ID
	role   string
}

// watching is what a person may watch: the console, and the platform's
// connection it uses, for a tenant with the scope it was given.
type watching struct {
	plugin      *Installed
	own         map[string]string
	console     pluginkit.Console
	grant       connGrant
	conn        string
	tenantScope *Scope
}

// watch checks a ticket's person may watch its console now.
func (m *Module) watch(ctx context.Context, t consoleTicket, u platform.User) (watching, error) {
	if t.tenant != 0 {
		return m.tenantWatch(ctx, t)
	}
	p, own, c, g, err := m.consoleAccess(ctx, t.plugin, t.console, t.conn, t.scope, u)
	return watching{plugin: p, own: own, console: c, grant: g, conn: t.conn}, err
}

// sessionOf names r's browser session, "" without one.
func (m *Module) sessionOf(r *http.Request) string {
	if m.Host.Session == nil {
		return ""
	}
	return m.Host.Session(r)
}

var consoleTickets sync.Map

// How many tickets may wait, and consoles be open, on this Core: a person
// cannot fill memory with tickets or hold open connections without end.
const (
	consoleTicketsPerUser = 8
	consoleTicketsTotal   = 1000
	consolesPerUser       = 4
	consolesPerPlugin     = 32
	consolesTotal         = 64
)

var (
	consoleTicketMu sync.Mutex
	consoleOpenMu   sync.Mutex
	consoleOpen     = map[string]int{}
)

// errConsoleBusy is a limit on tickets or open consoles.
type errConsoleBusy struct{ msg string }

func (e errConsoleBusy) Error() string { return e.msg }

// storeTicket keeps a ticket, after forgetting expired ones, within the
// limits per person and in all.
func storeTicket(id string, t consoleTicket) error {
	consoleTicketMu.Lock()
	defer consoleTicketMu.Unlock()
	now := time.Now()
	total, mine := 0, 0
	consoleTickets.Range(func(k, v any) bool {
		x := v.(consoleTicket)
		if x.expires.Before(now) {
			consoleTickets.Delete(k)
			return true
		}
		total++
		if x.user == t.user {
			mine++
		}
		return true
	})
	if mine >= consoleTicketsPerUser {
		return errConsoleBusy{fmt.Sprintf("Up to %d consoles may be opening at once; wait a minute", consoleTicketsPerUser)}
	}
	if total >= consoleTicketsTotal {
		return errConsoleBusy{"Too many consoles are opening; wait a minute"}
	}
	consoleTickets.Store(id, t)
	return nil
}

// reserveConsole counts an open console for its person and plugin, within
// the limits; release gives it back.
func reserveConsole(user, plugin string) (release func(), err error) {
	keys := []string{"user:" + user, "plugin:" + plugin, "all"}
	limits := []int{consolesPerUser, consolesPerPlugin, consolesTotal}
	consoleOpenMu.Lock()
	defer consoleOpenMu.Unlock()
	for i, k := range keys {
		if consoleOpen[k] >= limits[i] {
			switch i {
			case 0:
				return nil, errConsoleBusy{fmt.Sprintf("You have %d consoles open; close one first", consolesPerUser)}
			case 1:
				return nil, errConsoleBusy{fmt.Sprintf("This plugin has %d consoles open; close one first", consolesPerPlugin)}
			}
			return nil, errConsoleBusy{fmt.Sprintf("%d consoles are open on this WeManageIt; close one first", consolesTotal)}
		}
	}
	for _, k := range keys {
		consoleOpen[k]++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			consoleOpenMu.Lock()
			defer consoleOpenMu.Unlock()
			for _, k := range keys {
				if consoleOpen[k]--; consoleOpen[k] <= 0 {
					delete(consoleOpen, k)
				}
			}
		})
	}, nil
}

// consoleClient dials a console's socket. Its host is chosen by the
// plugin, not typed by an administrator, so this machine and link-local
// addresses are never reached, whatever the private switch says; tests
// replace it to reach their own server.
var consoleClient = func(private bool) (*http.Client, error) {
	return egressClient("", private, "")
}

// How often an open console's watching checks run again, and the least
// time between two renewals; tests shorten them.
var (
	consoleCheckEvery = 15 * time.Second
	consoleRenewGap   = 20 * time.Second
)

func (m *Module) consoleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/plugins/{id}/consoles/{console}/tickets", m.consoleTicket)
	mux.HandleFunc("GET /api/plugins/{id}/consoles/{console}/socket/{ticket}", m.consoleSocket)
}

// ConsoleTicketInput asks to open a console: the connection, and the open
// handler's input, such as the server.
type ConsoleTicketInput struct {
	Connection string         `json:"connection,omitempty"`
	Scope      string         `json:"scope,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
}

// ConsoleTicket is a single-use, minute-long right to open the console;
// Input says whether the person may also send lines.
type ConsoleTicket struct {
	ID      string    `json:"id"`
	Path    string    `json:"path"`
	Expires time.Time `json:"expires"`
	Input   bool      `json:"input"`
}

// consoleArgs checks the open handler's input: up to 16 plain values.
func consoleArgs(args map[string]any) error {
	if len(args) > consoleMaxArgs {
		return errors.New("A console takes up to 16 inputs")
	}
	for k, v := range args {
		if len(k) > 60 {
			return errors.New("A console input's name is up to 60 characters")
		}
		switch t := v.(type) {
		case string:
			if len(t) > 300 {
				return errors.New("A console input is up to 300 characters")
			}
		case float64, bool, nil:
		default:
			return fmt.Errorf("Console input %s must be text, a number or true or false", k)
		}
	}
	return nil
}

// watchGuard is the guard for watching a console, as an API 11 handler's.
func watchGuard(c pluginkit.Console) pluginkit.Handler {
	return pluginkit.Handler{Label: c.Label, Right: c.Right, EnabledBy: c.EnabledBy}
}

// inputGuard is the guard for sending a line; change adds the Change
// Calendar, asked for each line rather than when the console opens.
func inputGuard(c pluginkit.Console, change bool) (pluginkit.Handler, bool) {
	if c.Input == nil {
		return pluginkit.Handler{}, false
	}
	return pluginkit.Handler{Label: c.Label + " input", Right: c.Input.Right, EnabledBy: c.Input.EnabledBy, Change: change && c.Input.Change, Audit: c.Audit}, true
}

// consoleAccess loads the plugin and console and checks the person may
// watch it on the connection.
func (m *Module) consoleAccess(ctx context.Context, id, console, conn, scope string, u platform.User) (*Installed, map[string]string, pluginkit.Console, connGrant, error) {
	p, own, err := m.Plugin(ctx, id)
	if err != nil {
		return nil, nil, pluginkit.Console{}, connGrant{}, refuse(404, "%s", err.Error())
	}
	c, ok := p.Manifest.ConsoleOf(console)
	if !ok || p.Manifest.API < 12 {
		return nil, nil, c, connGrant{}, refuse(404, "%s has no console %q", p.Manifest.Name, console)
	}
	g, err := m.authorize(ctx, &p, conn, scope, "operator")
	if err != nil {
		return nil, nil, c, g, err
	}
	if err := m.guard(ctx, &p, "console:"+c.ID, watchGuard(c), conn, own, nil, u); err != nil {
		return nil, nil, c, g, err
	}
	return &p, own, c, g, nil
}

// mayType says whether the person may send lines now, without the Change
// Calendar, which each line asks.
func (m *Module) mayType(ctx context.Context, p *Installed, own map[string]string, c pluginkit.Console, conn string, u platform.User) error {
	h, ok := inputGuard(c, false)
	if !ok {
		return refuse(403, "%s takes no input", c.Label)
	}
	return m.guard(ctx, p, "console:"+c.ID, h, conn, own, nil, u)
}

func (m *Module) consoleTicket(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	var in ConsoleTicketInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := consoleArgs(in.Args); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.mustRecord(w, r, "") {
		return
	}
	u := platform.CurrentUser(r)
	if _, _, err := m.Plugin(r.Context(), r.PathValue("id")); err != nil && !ownAdmin(r.Context()) {
		// Others learn nothing about what is installed.
		platform.Error(w, 403, "Only administrators may open plugin consoles")
		return
	}
	p, own, c, _, err := m.consoleAccess(r.Context(), r.PathValue("id"), r.PathValue("console"), in.Connection, in.Scope, u)
	if err != nil {
		writeErr(w, err, "Could not check the console")
		return
	}
	t := consoleTicket{user: u.ID, session: m.sessionOf(r), plugin: p.ID, digest: p.Digest, console: c.ID, conn: in.Connection, scope: in.Scope, args: in.Args, expires: time.Now().Add(consoleTicketTTL)}
	input := m.mayType(r.Context(), p, own, c, in.Connection, u) == nil
	m.giveTicket(w, t, "/api/plugins/", c.ID, input)
}

// giveTicket keeps a ticket and answers with it.
func (m *Module) giveTicket(w http.ResponseWriter, t consoleTicket, root, console string, input bool) {
	// Fail early when the person could not open another console anyway.
	release, err := reserveConsole(t.user, t.plugin)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	release()
	id := strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	if err := storeTicket(id, t); err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	platform.JSON(w, 201, ConsoleTicket{ID: id, Path: root + t.plugin + "/consoles/" + console + "/socket/" + id, Expires: t.expires, Input: input})
}

// consoleFrame is what Core sends the browser.
type consoleFrame struct {
	Type    string   `json:"type"`
	Lines   []string `json:"lines,omitempty"`
	Text    string   `json:"text,omitempty"`
	Input   *bool    `json:"input,omitempty"`
	Label   string   `json:"label,omitempty"`
	Message string   `json:"message,omitempty"`
}

// consoleSession is one open console.
type consoleSession struct {
	m       *Module
	r       *http.Request
	u       platform.User
	t       consoleTicket
	browser *websocket.Conn
	up      *websocket.Conn
	spec    pluginkit.ConsoleSpec
	host    string
	cancel  context.CancelFunc
	// check is what watching needs, run again for every typed line.
	check func(ctx context.Context) error

	mu           sync.Mutex
	pending      []string
	pendingBytes int
	dropped      int
	second       time.Time
	inSec        int
	total        int
	sent         []time.Time
	typed        int
}

func (s *consoleSession) send(ctx context.Context, f consoleFrame) error {
	b, _ := json.Marshal(f)
	s.mu.Lock()
	s.total += len(b)
	over := s.total > consoleMaxTotal
	s.mu.Unlock()
	if over {
		s.cancel()
		return errors.New("the console sent more than 64 MiB")
	}
	wctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	return s.browser.Write(wctx, websocket.MessageText, b)
}

// consoleResource names a console in the audit trail, with its audited
// inputs.
func consoleResource(plugin string, c pluginkit.Console, args map[string]any) string {
	out := plugin + "/console:" + c.ID
	if d := c.AuditDetail(args); d != "" {
		out += " " + d
	}
	return truncate(out, 500)
}

// open runs the console's open handler for the person, in Core only.
func (m *Module) openConsole(ctx context.Context, r *http.Request, on watching, t consoleTicket) (pluginkit.ConsoleSpec, error) {
	var spec pluginkit.ConsoleSpec
	p, c, g := on.plugin, on.console, on.grant
	inv := invocation{Connection: t.conn, Caller: callerOf(r), Workspace: g.Workspace, Owner: g.Owner, Private: g.Private, Scope: g.Scope, Console: true}
	if !g.Admin {
		inv.WorkspaceRole = g.Role
	}
	if t.tenant != 0 {
		who := callerOf(r)
		who.Role = "operator"
		if t.role == "viewer" {
			who.Role = "viewer"
		}
		inv = invocation{Connection: on.conn, Scope: on.tenantScope, Caller: who, Tenant: t.tenant, WorkspaceRole: t.role, Uncounted: true, Console: true}
		ctx = forCore(ctx)
	}
	res, err := m.Run(withInvocation(ctx, inv), p.ID, c.Open, t.args)
	if err != nil {
		return spec, err
	}
	if res.Error != "" {
		return spec, errors.New(res.Error)
	}
	if err := json.Unmarshal(res.Result, &spec); err != nil {
		return spec, errors.New("the plugin's console answer is not a console")
	}
	return spec, spec.CheckSpec()
}

// inTenant is the tenant a request acts in, 0 on the platform.
func inTenant(r *http.Request) tenant.ID {
	if id := tenant.Of(r.Context()); id > tenant.Platform {
		return id
	}
	return 0
}

// offersProtocol says whether the WebSocket request offers p exactly as
// one of its subprotocols.
func offersProtocol(r *http.Request, p string) bool {
	for _, h := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, v := range strings.Split(h, ",") {
			if strings.TrimSpace(v) == p {
				return true
			}
		}
	}
	return false
}

func (m *Module) consoleSocket(w http.ResponseWriter, r *http.Request) {
	if err := platform.WebSocketOrigin(r, r.TLS != nil); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if !offersProtocol(r, consoleProtocol) {
		platform.Error(w, 400, "Request the "+consoleProtocol+" WebSocket subprotocol")
		return
	}
	v, found := consoleTickets.LoadAndDelete(r.PathValue("ticket"))
	t, _ := v.(consoleTicket)
	u := platform.CurrentUser(r)
	if !found || t.user != u.ID || t.session != m.sessionOf(r) || t.plugin != r.PathValue("id") || t.console != r.PathValue("console") || t.expires.Before(time.Now()) || t.tenant != inTenant(r) {
		platform.Error(w, 404, "This console ticket is unknown, used or expired; open the console again")
		return
	}
	on, err := m.watch(r.Context(), t, u)
	if err != nil {
		writeErr(w, err, "Could not check the console")
		return
	}
	p, own, c := on.plugin, on.own, on.console
	if p.Digest != t.digest {
		platform.Error(w, 409, "The plugin changed since the console was asked for; open it again")
		return
	}
	// The console closes when the person loses what let them watch it: the
	// role, right and switch, the connection, their session, or the plugin
	// as it was when they opened it. Typing checks this too, for each line.
	alive := func(context.Context) error { return nil }
	if m.Host.SessionAlive != nil {
		alive = m.Host.SessionAlive(r)
	}
	// Inside a tenant also when the person's standing there changes.
	standing := func(context.Context) error { return nil }
	if t.tenant != 0 {
		standing = nil
		if m.Tenants.Recheck != nil {
			standing = m.Tenants.Recheck(r)
		}
		if standing == nil {
			platform.Error(w, 404, "Not found")
			return
		}
	}
	check := func(ctx context.Context) error {
		if err := alive(ctx); err != nil {
			return err
		}
		if err := standing(ctx); err != nil {
			return err
		}
		now, err := m.watch(ctx, t, u)
		if err != nil {
			return err
		}
		if now.plugin.Digest != t.digest {
			return errors.New("The plugin was updated or replaced; open the console again")
		}
		return nil
	}
	// From here the person may watch: the browser's socket is accepted so a
	// failure to open reaches them as a reason, which browsers hide for a
	// refused upgrade. Failures are audited too.
	browser, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{consoleProtocol}})
	if err != nil {
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(8 << 10)
	resource := consoleResource(t.plugin, c, t.args)
	fail := func(msg string) {
		msg = truncate(msg, 300)
		m.auditIn(r, t.tenant, "plugin.console.open", resource, "failure: "+msg)
		b, _ := json.Marshal(consoleFrame{Type: "closed", Message: msg})
		wctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer stop()
		_ = browser.Write(wctx, websocket.MessageText, b)
		_ = browser.Close(websocket.StatusNormalClosure, platform.CloseReason(msg))
	}
	release, err := reserveConsole(u.ID, p.ID)
	if err != nil {
		fail(err.Error())
		return
	}
	defer release()
	spec, err := m.openConsole(r.Context(), r, on, t)
	if err != nil {
		fail("Could not open the console: " + err.Error())
		return
	}
	target, err := url.Parse(spec.Socket)
	if err != nil || target.Host == "" || target.User != nil || target.Fragment != "" {
		fail("The plugin's console address is not a WebSocket address")
		return
	}
	e, err := m.egressContext(forCore(r.Context()), p.ID, on.conn, false, tenant.Platform)
	if err != nil {
		fail(err.Error())
		return
	}
	// The open handler names the host, so only an address the connection
	// names, or a port the console declares (and the administrator
	// consented to) and the connection lists (API 15), may be dialled: a
	// console is not a tunnel to any port.
	if err := c.Reaches(target, e.Plugin.Manifest.NamedURLs(e.Values), e.Values); err != nil {
		fail("The plugin's console address is not allowed: " + err.Error())
		return
	}
	// A private or plain ws address only when the connection's own address
	// may be private (its private switch is on, API 10); this machine and
	// link-local addresses never (consoleClient).
	private := e.Private && len(e.Plugin.Manifest.PrivateURLs(e.Values)) > 0
	if target.Scheme == "ws" && !private {
		fail("The console's address must use wss unless the connection is on a private network")
		return
	}
	client, err := consoleClient(private)
	if err != nil {
		fail(err.Error())
		return
	}
	header := http.Header{}
	if spec.Origin != "" {
		header.Set("Origin", spec.Origin)
	}
	dialCtx, stopDial := context.WithTimeout(r.Context(), 15*time.Second)
	up, res, err := websocket.Dial(dialCtx, target.String(), &websocket.DialOptions{HTTPClient: client, HTTPHeader: header, Subprotocols: spec.Protocols})
	stopDial()
	if err != nil {
		msg := "Could not reach the console: " + scrub(err).Error()
		if res != nil {
			msg += " (HTTP " + http.StatusText(res.StatusCode) + ")"
		}
		fail(msg)
		return
	}
	defer up.CloseNow()
	up.SetReadLimit(consoleMaxMessage)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), consoleMaxSession)
	defer cancel()
	s := &consoleSession{m: m, r: r, u: u, t: t, browser: browser, up: up, spec: spec, host: target.Host, cancel: cancel, check: check}
	m.auditIn(r, t.tenant, "plugin.console.open", resource, "success")
	started := time.Now()
	closeWith := func(reason string) {
		_ = s.send(context.Background(), consoleFrame{Type: "closed", Message: reason})
		_ = browser.Close(websocket.StatusPolicyViolation, platform.CloseReason(reason))
		cancel()
	}
	defer func() {
		m.auditIn(r, t.tenant, "plugin.console.end", resource, fmt.Sprintf("success; %d seconds, %d lines sent", int(time.Since(started).Seconds()), s.typed))
	}()
	if err := s.hello(ctx, spec, true); err != nil {
		closeWith("Could not start the console: " + truncate(scrub(err).Error(), 100))
		return
	}
	input := len(spec.Input) > 0 && m.mayType(ctx, p, own, c, on.conn, u) == nil
	_ = s.send(ctx, consoleFrame{Type: "ready", Label: c.Label, Input: &input})
	forget := platform.Live.Add(platform.LiveSocket{Kind: "plugin-console", UserID: u.ID, Grant: platform.LiveGrant(r), Check: check, Close: closeWith})
	defer forget()
	renew := make(chan struct{}, 1)
	go s.readUp(ctx, renew)
	go s.readBrowser(ctx, c)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	recheck := time.NewTicker(consoleCheckEvery)
	defer recheck.Stop()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	lastRenew := time.Now()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				closeWith("Consoles close after 30 minutes. Open it again to go on.")
			}
			return
		case <-tick.C:
			if err := s.flush(ctx); err != nil {
				return
			}
		case <-recheck.C:
			if err := check(ctx); err != nil {
				closeWith(err.Error())
				return
			}
		case <-ping.C:
			pctx, stop := context.WithTimeout(ctx, 15*time.Second)
			err := browser.Ping(pctx)
			stop()
			if err != nil {
				return
			}
		case <-renew:
			if time.Since(lastRenew) < consoleRenewGap {
				continue
			}
			lastRenew = time.Now()
			next, err := m.openConsole(ctx, r, on, t)
			if err == nil {
				nt, perr := url.Parse(next.Socket)
				if perr != nil || nt.Host != s.host {
					err = errors.New("the renewed console names another host")
				}
			}
			if err == nil {
				err = s.hello(ctx, next, false)
			}
			if err != nil {
				closeWith("Could not renew the console: " + truncate(scrub(err).Error(), 100))
				return
			}
		}
	}
}

// hello sends the auth message, and with first the messages after it.
func (s *consoleSession) hello(ctx context.Context, spec pluginkit.ConsoleSpec, first bool) error {
	msgs := []json.RawMessage{}
	if len(spec.Auth) > 0 {
		msgs = append(msgs, spec.Auth)
	}
	if first {
		msgs = append(msgs, spec.After...)
	}
	for _, m := range msgs {
		wctx, stop := context.WithTimeout(ctx, 15*time.Second)
		err := s.up.Write(wctx, websocket.MessageText, m)
		stop()
		if err != nil {
			return err
		}
	}
	return nil
}

// readUp reads the service's messages: text becomes lines, a status word a
// status, and a renew match asks the main loop to renew.
func (s *consoleSession) readUp(ctx context.Context, renew chan<- struct{}) {
	defer s.cancel()
	for {
		kind, data, err := s.up.Read(ctx)
		if err != nil {
			reason := "The console closed."
			if ctx.Err() == nil {
				if st := websocket.CloseStatus(err); st != -1 && st != websocket.StatusNormalClosure {
					reason = "The console closed: " + cleanStatus(err.Error())
				}
				_ = s.send(context.Background(), consoleFrame{Type: "closed", Message: reason})
				_ = s.browser.Close(websocket.StatusNormalClosure, platform.CloseReason(reason))
			}
			return
		}
		if kind != websocket.MessageText {
			continue
		}
		var msg map[string]any
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		for _, w := range s.spec.Renew {
			if pluginkit.Matches(msg, w) {
				select {
				case renew <- struct{}{}:
				default:
				}
			}
		}
		for _, o := range s.spec.Output {
			if !pluginkit.Matches(msg, o.When) {
				continue
			}
			if o.Status != "" {
				if v, ok := pluginkit.At(msg, o.Status); ok {
					_ = s.send(ctx, consoleFrame{Type: "status", Text: cleanStatus(v)})
				}
				continue
			}
			if v, ok := pluginkit.At(msg, o.Text); ok {
				s.add(consoleLines(v))
			}
		}
	}
}

// add queues lines for the browser, at most consoleLinesPerSec a second;
// the rest are counted and reported, not sent.
func (s *consoleSession) add(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Sub(s.second) >= time.Second {
		s.second, s.inSec = now, 0
	}
	for _, l := range lines {
		// A browser that reads slowly holds up flush; what waits for it is
		// bounded, and the rest is dropped with a notice.
		if s.inSec >= consoleLinesPerSec || s.pendingBytes+len(l) > consolePending {
			s.dropped++
			continue
		}
		s.inSec++
		s.pendingBytes += len(l)
		s.pending = append(s.pending, l)
	}
}

func (s *consoleSession) flush(ctx context.Context) error {
	s.mu.Lock()
	lines, dropped := s.pending, s.dropped
	s.pending, s.dropped, s.pendingBytes = nil, 0, 0
	s.mu.Unlock()
	if dropped > 0 {
		lines = append(lines, fmt.Sprintf("[WeManageIt: %d lines not shown; the console wrote faster than %d lines a second or than this page could take them]", dropped, consoleLinesPerSec))
	}
	if len(lines) == 0 {
		return nil
	}
	return s.send(ctx, consoleFrame{Type: "output", Lines: lines})
}

// readBrowser takes the person's lines: {"type":"input","line":"…"}.
func (s *consoleSession) readBrowser(ctx context.Context, c pluginkit.Console) {
	defer s.cancel()
	for {
		_, data, err := s.browser.Read(ctx)
		if err != nil {
			return
		}
		var in struct {
			Type string `json:"type"`
			Line string `json:"line"`
		}
		if json.Unmarshal(data, &in) != nil || in.Type != "input" {
			continue
		}
		if err := s.input(ctx, c, in.Line); err != nil {
			_ = s.send(ctx, consoleFrame{Type: "error", Message: err.Error()})
		}
	}
}

// input sends one line after its checks: the input's right and switch and
// the Change Calendar now, one line of the allowed length without control
// characters, within the rate; then it is audited.
func (s *consoleSession) input(ctx context.Context, c pluginkit.Console, line string) error {
	if c.Input == nil || len(s.spec.Input) == 0 {
		return errors.New("This console takes no input")
	}
	line = strings.TrimSpace(line)
	switch {
	case line == "":
		return errors.New("Type a line to send")
	case !utf8.ValidString(line) || strings.IndexFunc(line, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) >= 0:
		return errors.New("A line is one line, without control characters")
	case utf8.RuneCountInString(line) > c.Input.MaxLine():
		return fmt.Errorf("A line is up to %d characters", c.Input.MaxLine())
	}
	// What watching needs, now, and not only at the last 15-second check:
	// a revoked session or a lost role sends nothing more.
	if s.check != nil {
		if err := s.check(ctx); err != nil {
			_ = s.send(context.WithoutCancel(ctx), consoleFrame{Type: "closed", Message: err.Error()})
			s.cancel()
			return nil
		}
	}
	p, own, err := s.m.Plugin(ctx, s.t.plugin)
	if err != nil {
		return err
	}
	h, _ := inputGuard(c, true)
	if err := s.m.guard(ctx, &p, "console:"+c.ID, h, s.t.conn, own, nil, s.u); err != nil {
		return err
	}
	s.mu.Lock()
	cut := time.Now().Add(-time.Minute)
	kept := s.sent[:0]
	for _, at := range s.sent {
		if at.After(cut) {
			kept = append(kept, at)
		}
	}
	s.sent = kept
	if len(s.sent) >= c.Input.Rate() {
		s.mu.Unlock()
		return fmt.Errorf("Up to %d lines a minute; wait a moment", c.Input.Rate())
	}
	s.sent = append(s.sent, time.Now())
	s.typed++
	s.mu.Unlock()
	msg, err := pluginkit.WithLine(s.spec.Input, line)
	if err != nil {
		return errors.New("The plugin's input message is not valid")
	}
	args := map[string]any{}
	for k, v := range s.t.args {
		args[k] = v
	}
	// Staff may type a password into a console (a game's RCON password, a
	// user's): the audit keeps the line with what looks like a credential
	// masked, then cut to 100 characters.
	args["line"] = search.RedactText(line)
	audit := pluginkit.Handler{Audit: append(append([]string{}, c.Audit...), "line")}
	platform.Audit(s.m.DB, s.r, "plugin.console.input", truncate(s.t.plugin+"/console:"+c.ID+" "+audit.AuditDetail(args), 500), "success")
	wctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	return s.up.Write(wctx, websocket.MessageText, msg)
}

var (
	// ansiString is a string sequence: OSC (titles, hyperlinks, clipboard
	// writes), DCS, SOS, PM and APC, up to BEL or ST, or the end of the
	// message when it is cut off.
	ansiString = regexp.MustCompile("\x1b[\\]PX^_][^\x07\x1b]*(?:\x07|\x1b\\\\)?")
	ansiCSI    = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
	ansiOther  = regexp.MustCompile("\x1b[ -/]*[0-~]?")
)

// invisible are characters that change how text reads without showing:
// format characters (zero-width, direction marks, the byte order mark, tag
// characters, the soft hyphen) and line and paragraph separators.
func invisible(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}

// sevenBit writes 8-bit C1 controls (U+0080 to U+009F) as their ESC forms,
// so U+009B is stripped as a CSI is, with its parameters.
func sevenBit(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r >= 0x80 && r <= 0x9f }) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		if r >= 0x80 && r <= 0x9f {
			b.WriteByte(0x1b)
			b.WriteRune(r - 0x40)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// consoleLines turns a service's output into plain lines: terminal control
// sequences, control, direction and invisible characters removed, each line
// cut to consoleLineRunes characters. Each message is cleaned on its own: a
// sequence cut across two messages loses its start in the first, and the
// rest of it shows as text, never as a control.
func consoleLines(s string) []string {
	s = strings.ToValidUTF8(s, "�")
	s = sevenBit(s)
	s = ansiString.ReplaceAllString(s, "")
	s = ansiCSI.ReplaceAllString(s, "")
	s = ansiOther.ReplaceAllString(s, "")
	s = strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var out []string
	for _, l := range strings.Split(s, "\n") {
		// A carriage return redraws the line: keep what was drawn last.
		if i := strings.LastIndex(l, "\r"); i >= 0 {
			l = l[i+1:]
		}
		l = strings.Map(func(r rune) rune {
			switch {
			case r == '\t':
				return ' '
			case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), invisible(r):
				return -1
			}
			return r
		}, l)
		if utf8.RuneCountInString(l) > consoleLineRunes {
			l = string([]rune(l)[:consoleLineRunes]) + "…"
		}
		out = append(out, l)
	}
	return out
}

// cleanStatus is a status word or close reason as plain text of up to 60
// characters.
func cleanStatus(s string) string {
	l := consoleLines(s)
	if len(l) == 0 {
		return ""
	}
	if r := []rune(l[0]); len(r) > 60 {
		return string(r[:60])
	}
	return l[0]
}

// mustRecord refuses a way in that cannot be recorded when everything on
// the Server must be (docs/REMOTE-ACCESS.md, "What recording covers").
func (m *Module) mustRecord(w http.ResponseWriter, r *http.Request, environmentID string) bool {
	// The access policies of the Server's own connection apply too, and a
	// way in that cannot keep their controls is refused (Remote Access).
	if m.WayIn != nil {
		if err := m.WayIn(r, environmentID); err != nil {
			platform.Error(w, 403, err.Error())
			return true
		}
	}
	if m.RecordingRequired == nil {
		return false
	}
	required, err := m.RecordingRequired(r.Context(), environmentID)
	if err != nil {
		platform.Error(w, 500, "Could not check the recording rules")
		return true
	}
	if required {
		platform.Error(w, 403, "Every session on this Server must be recorded, and this one cannot be. Open a terminal instead.")
		return true
	}
	return false
}
