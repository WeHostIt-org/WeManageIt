package kuma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Live reads a running Kuma 1.x or 2.x through its Socket.IO API, as Kuma's
// own web client does: Engine.IO v4 over a WebSocket, the login event, and
// the lists Kuma sends after login. The credentials are used for this read
// only.
type Live struct {
	// Address is Kuma's base URL, such as https://kuma.example.org.
	Address  string
	Username string
	Password string
	// Token is the 2FA code, when Kuma asks for one.
	Token string
	// HistoryDays asks for each monitor's heartbeats over that many days
	// (0 for none, at most 365).
	HistoryDays int
	// HTTP dials the WebSocket and reads status pages' public JSON.
	HTTP *http.Client
	// Wait is how long to wait for each answer (default 20 seconds); the
	// caller's context bounds the whole read.
	Wait time.Duration
}

// Errors a login can end with.
var (
	ErrTwoFactor    = errors.New("Uptime Kuma asks for a 2FA code: enter the current code from your authenticator")
	ErrBadTwoFactor = errors.New("Uptime Kuma did not accept the 2FA code; enter a fresh one")
	ErrLogin        = errors.New("Uptime Kuma refused the user name or password")
)

// socket is one Engine.IO v4 / Socket.IO connection.
type socket struct {
	conn   *websocket.Conn
	wait   time.Duration
	mu     sync.Mutex
	next   int
	acks   map[int]chan []json.RawMessage
	events map[string][]json.RawMessage
	got    chan string
	done   chan struct{}
	err    error
}

func (l Live) wait() time.Duration {
	if l.Wait > 0 {
		return l.Wait
	}
	return 20 * time.Second
}

// endpoint turns Kuma's address into its Socket.IO WebSocket address.
func endpoint(address string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" {
		return "", errors.New("Enter Uptime Kuma's address, such as https://kuma.example.org")
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", errors.New("The address starts with http:// or https://")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/socket.io/"
	u.RawQuery = "EIO=4&transport=websocket"
	u.Fragment = ""
	return u.String(), nil
}

func (l Live) dial(ctx context.Context) (*socket, error) {
	addr, err := endpoint(l.Address)
	if err != nil {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, l.wait())
	defer cancel()
	conn, res, err := websocket.Dial(dctx, addr, &websocket.DialOptions{HTTPClient: l.HTTP})
	if err != nil {
		if res != nil {
			return nil, fmt.Errorf("Uptime Kuma did not open its live connection (HTTP %d); check the address", res.StatusCode)
		}
		return nil, fmt.Errorf("Could not connect to Uptime Kuma: %v", trimErr(err))
	}
	conn.SetReadLimit(256 << 20)
	s := &socket{conn: conn, wait: l.wait(), acks: map[int]chan []json.RawMessage{}, events: map[string][]json.RawMessage{}, got: make(chan string, 64), done: make(chan struct{})}
	// Engine.IO open packet, then the Socket.IO namespace connect.
	_, open, err := conn.Read(dctx)
	if err != nil || len(open) == 0 || open[0] != '0' {
		conn.CloseNow()
		return nil, errors.New("The address does not answer like Uptime Kuma (no Engine.IO handshake)")
	}
	if err := conn.Write(dctx, websocket.MessageText, []byte("40")); err != nil {
		conn.CloseNow()
		return nil, fmt.Errorf("Could not talk to Uptime Kuma: %v", trimErr(err))
	}
	for {
		_, msg, err := conn.Read(dctx)
		if err != nil {
			conn.CloseNow()
			return nil, errors.New("Uptime Kuma did not accept the Socket.IO connection")
		}
		m := string(msg)
		if m == "2" {
			_ = conn.Write(dctx, websocket.MessageText, []byte("3"))
			continue
		}
		if strings.HasPrefix(m, "44") {
			conn.CloseNow()
			return nil, fmt.Errorf("Uptime Kuma refused the connection: %s", strings.TrimPrefix(m, "44"))
		}
		if strings.HasPrefix(m, "40") {
			break
		}
		if strings.HasPrefix(m, "42") {
			s.event(m[2:])
		}
	}
	go s.read(ctx)
	return s, nil
}

func trimErr(err error) string {
	s := err.Error()
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// read handles pings, events and acknowledgements until the connection ends.
func (s *socket) read(ctx context.Context) {
	defer close(s.done)
	for {
		_, msg, err := s.conn.Read(ctx)
		if err != nil {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			return
		}
		m := string(msg)
		switch {
		case m == "2":
			_ = s.conn.Write(ctx, websocket.MessageText, []byte("3"))
		case strings.HasPrefix(m, "42"):
			s.event(m[2:])
		case strings.HasPrefix(m, "43"):
			rest := m[2:]
			i := 0
			for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
				i++
			}
			id, _ := strconv.Atoi(rest[:i])
			var args []json.RawMessage
			_ = json.Unmarshal([]byte(rest[i:]), &args)
			s.mu.Lock()
			ch := s.acks[id]
			delete(s.acks, id)
			s.mu.Unlock()
			if ch != nil {
				ch <- args
			}
		case strings.HasPrefix(m, "41"), m == "1":
			s.mu.Lock()
			s.err = errors.New("Uptime Kuma closed the connection")
			s.mu.Unlock()
			return
		}
	}
}

func (s *socket) event(payload string) {
	// An event may carry an ack ID before the array; events sent by Kuma
	// after login do not ask for one.
	i := 0
	for i < len(payload) && payload[i] >= '0' && payload[i] <= '9' {
		i++
	}
	var args []json.RawMessage
	if json.Unmarshal([]byte(payload[i:]), &args) != nil || len(args) == 0 {
		return
	}
	var name string
	if json.Unmarshal(args[0], &name) != nil {
		return
	}
	s.mu.Lock()
	s.events[name] = args[1:]
	s.mu.Unlock()
	select {
	case s.got <- name:
	default:
	}
}

// call emits an event with an acknowledgement and waits for the answer.
func (s *socket) call(ctx context.Context, name string, args ...any) (json.RawMessage, error) {
	parts := []any{name}
	parts = append(parts, args...)
	body, err := json.Marshal(parts)
	if err != nil {
		return nil, err
	}
	ch := make(chan []json.RawMessage, 1)
	s.mu.Lock()
	id := s.next
	s.next++
	s.acks[id] = ch
	s.mu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, s.wait)
	defer cancel()
	if err := s.conn.Write(wctx, websocket.MessageText, []byte("42"+strconv.Itoa(id)+string(body))); err != nil {
		return nil, fmt.Errorf("Could not ask Uptime Kuma for %s: %v", name, trimErr(err))
	}
	select {
	case a := <-ch:
		if len(a) == 0 {
			return json.RawMessage("null"), nil
		}
		return a[0], nil
	case <-s.done:
		return nil, fmt.Errorf("Uptime Kuma closed the connection while answering %s", name)
	case <-wctx.Done():
		s.mu.Lock()
		delete(s.acks, id)
		s.mu.Unlock()
		if ctx.Err() != nil {
			return nil, errors.New("Reading Uptime Kuma took too long")
		}
		return nil, fmt.Errorf("Uptime Kuma did not answer %s within %s", name, s.wait)
	}
}

// awaitEvents waits until every required event arrived, then a little
// longer for the optional ones (older Kuma versions send fewer lists).
func (s *socket) awaitEvents(ctx context.Context, required, optional []string) error {
	have := func(names []string) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, n := range names {
			if _, ok := s.events[n]; !ok {
				return false
			}
		}
		return true
	}
	deadline := time.NewTimer(s.wait)
	defer deadline.Stop()
	for !have(required) {
		select {
		case <-s.got:
		case <-s.done:
			return errors.New("Uptime Kuma closed the connection after login")
		case <-deadline.C:
			return fmt.Errorf("Uptime Kuma did not send its monitor list within %s", s.wait)
		case <-ctx.Done():
			return errors.New("Reading Uptime Kuma took too long")
		}
	}
	settle := time.NewTimer(1500 * time.Millisecond)
	defer settle.Stop()
	for !have(optional) {
		select {
		case <-s.got:
		case <-settle.C:
			return nil
		case <-s.done:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
	return nil
}

func (s *socket) eventArg(name string) (json.RawMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.events[name]
	if !ok || len(a) == 0 {
		return nil, false
	}
	return a[0], true
}

func (s *socket) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.conn.Write(ctx, websocket.MessageText, []byte("41"))
	s.conn.Close(websocket.StatusNormalClosure, "")
}

type loginAnswer struct {
	OK            bool   `json:"ok"`
	Msg           string `json:"msg"`
	TokenRequired bool   `json:"tokenRequired"`
}

// Read logs in and collects Kuma's monitors, notifications, proxies, Docker
// hosts, remote browsers, tags, maintenance windows, status pages and,
// when asked, heartbeat history.
func (l Live) Read(ctx context.Context) (Inventory, error) {
	if l.Username == "" || l.Password == "" {
		return Inventory{}, errors.New("Enter Uptime Kuma's user name and password")
	}
	if l.HistoryDays < 0 || l.HistoryDays > 365 {
		return Inventory{}, errors.New("History is 1 to 365 days, or none")
	}
	s, err := l.dial(ctx)
	if err != nil {
		return Inventory{}, err
	}
	defer s.close()
	raw, err := s.call(ctx, "login", map[string]any{"username": l.Username, "password": l.Password, "token": l.Token})
	if err != nil {
		return Inventory{}, err
	}
	// Kuma answers {ok, token}, {tokenRequired: true} without ok, or
	// {ok: false, msg}: 2.x sends i18n keys (authIncorrectCreds,
	// authInvalidToken), 1.x English text ("Incorrect username or
	// password.", "Invalid Token!") — server.js, socket "login".
	var login loginAnswer
	_ = json.Unmarshal(raw, &login)
	if !login.OK {
		switch {
		case login.TokenRequired && l.Token == "":
			return Inventory{}, ErrTwoFactor
		case login.TokenRequired, login.Msg == "authInvalidToken", login.Msg == "Invalid Token!":
			return Inventory{}, ErrBadTwoFactor
		case login.Msg == "" || login.Msg == "authIncorrectCreds" || strings.Contains(strings.ToLower(login.Msg), "incorrect"):
			return Inventory{}, ErrLogin
		}
		return Inventory{}, fmt.Errorf("Uptime Kuma refused the login: %s", clip(login.Msg, 200))
	}
	if err := s.awaitEvents(ctx, []string{"monitorList", "notificationList"},
		[]string{"proxyList", "dockerHostList", "apiKeyList", "maintenanceList", "statusPageList", "remoteBrowserList", "info"}); err != nil {
		return Inventory{}, err
	}
	inv := Inventory{Source: "live", Address: l.Address, Notes: []string{}}
	list := func(name string) []Object {
		a, ok := s.eventArg(name)
		if !ok {
			return nil
		}
		var v any
		if json.Unmarshal(a, &v) != nil {
			return nil
		}
		return objects(v)
	}
	if a, ok := s.eventArg("info"); ok {
		var info Object
		if json.Unmarshal(a, &info) == nil {
			inv.Version = info.Str("version")
		}
	}
	inv.Monitors = list("monitorList")
	for _, n := range list("notificationList") {
		inv.Notifications = append(inv.Notifications, notification(n))
	}
	inv.Proxies = list("proxyList")
	inv.DockerHosts = list("dockerHostList")
	inv.RemoteBrowsers = list("remoteBrowserList")
	inv.APIKeys = len(list("apiKeyList"))

	// Tags have their own request.
	var tags []Object
	if raw, err := s.call(ctx, "getTags"); err == nil {
		var ans struct {
			OK   bool     `json:"ok"`
			Tags []Object `json:"tags"`
		}
		if json.Unmarshal(raw, &ans) == nil && ans.OK {
			tags = ans.Tags
		}
	}
	inv.Tags = tagsFromMonitors(inv.Monitors, tags)

	// Maintenance windows, with their monitors and status pages.
	for _, w := range list("maintenanceList") {
		id, _ := strconv.Atoi(w.ID())
		ids := []string{}
		if raw, err := s.call(ctx, "getMonitorMaintenance", id); err == nil {
			var ans struct {
				OK       bool     `json:"ok"`
				Monitors []Object `json:"monitors"`
			}
			if json.Unmarshal(raw, &ans) == nil && ans.OK {
				for _, m := range ans.Monitors {
					ids = append(ids, m.ID())
				}
			}
		}
		w["monitors"] = ids
		pages := []string{}
		if raw, err := s.call(ctx, "getMaintenanceStatusPage", id); err == nil {
			var ans struct {
				OK          bool     `json:"ok"`
				StatusPages []Object `json:"statusPages"`
			}
			if json.Unmarshal(raw, &ans) == nil && ans.OK {
				for _, p := range ans.StatusPages {
					pages = append(pages, p.ID())
				}
			}
		}
		w["statusPages"] = pages
		inv.Maintenance = append(inv.Maintenance, w)
	}

	// Status pages: settings through getStatusPage, groups and the pinned
	// incident from the page's public JSON.
	for _, p := range list("statusPageList") {
		slug := p.Str("slug")
		if slug == "" {
			continue
		}
		page := StatusPage{Config: p, Domains: []string{}}
		if raw, err := s.call(ctx, "getStatusPage", slug); err == nil {
			var ans struct {
				OK     bool   `json:"ok"`
				Config Object `json:"config"`
			}
			if json.Unmarshal(raw, &ans) == nil && ans.OK && ans.Config != nil {
				for k, v := range ans.Config {
					page.Config[k] = v
				}
			}
		}
		var domains []string
		if page.Config.JSON(&domains, "domainNameList") {
			page.Domains = domains
		}
		if err := l.publicPage(ctx, slug, &page); err != nil {
			inv.Notes = append(inv.Notes, fmt.Sprintf("The groups of status page %s could not be read: %v.", slug, err))
		}
		inv.StatusPages = append(inv.StatusPages, page)
	}
	inv.DockerHosts = dockerHostsFromMonitors(inv.Monitors, inv.DockerHosts)

	if l.HistoryDays > 0 {
		inv.HistoryDays = l.HistoryDays
		inv.Beats = map[string][]Beat{}
		failed, capped, skipped, budget := 0, 0, 0, MaxBeats
		for _, m := range inv.Monitors {
			if budget == 0 {
				skipped++
				continue
			}
			id, _ := strconv.Atoi(m.ID())
			raw, err := s.call(ctx, "getMonitorBeats", id, l.HistoryDays*24)
			if err != nil {
				if ctx.Err() != nil {
					return Inventory{}, err
				}
				failed++
				continue
			}
			var ans struct {
				OK   bool     `json:"ok"`
				Msg  string   `json:"msg"`
				Data []Object `json:"data"`
			}
			if json.Unmarshal(raw, &ans) != nil || !ans.OK {
				failed++
				continue
			}
			beats := make([]Beat, 0, min(len(ans.Data), MaxMonitorBeats))
			for _, o := range ans.Data {
				if b, ok := beatFrom(o); ok {
					beats = append(beats, b)
				}
			}
			ans.Data = nil
			beats, cut := newestBeats(beats, min(MaxMonitorBeats, budget))
			if cut {
				capped++
			}
			budget -= len(beats)
			inv.Beats[m.ID()] = beats
		}
		if failed > 0 {
			inv.Notes = append(inv.Notes, fmt.Sprintf("The history of %d monitor(s) could not be read.", failed))
		}
		if capped > 0 || skipped > 0 {
			inv.Notes = append(inv.Notes, fmt.Sprintf("History is limited to %d beats per monitor and %d in all, the newest kept: %d monitor(s) were cut short and %d have none.",
				MaxMonitorBeats, MaxBeats, capped, skipped))
		}
	}
	return inv, nil
}

// publicPage reads a page's groups and pinned incident from Kuma's public
// GET /api/status-page/<slug>.
func (l Live) publicPage(ctx context.Context, slug string, page *StatusPage) error {
	base := strings.TrimRight(strings.TrimSpace(l.Address), "/")
	base = strings.Replace(strings.Replace(base, "wss://", "https://", 1), "ws://", "http://", 1)
	client := l.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	rctx, cancel := context.WithTimeout(ctx, l.wait())
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, "GET", base+"/api/status-page/"+url.PathEscape(slug), nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return errors.New(trimErr(err))
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var ans struct {
		Incident        Object `json:"incident"`
		PublicGroupList []struct {
			Name        string   `json:"name"`
			MonitorList []Object `json:"monitorList"`
		} `json:"publicGroupList"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&ans); err != nil {
		return errors.New("not Kuma's status page JSON")
	}
	page.Incident = ans.Incident
	for _, g := range ans.PublicGroupList {
		group := Group{Name: g.Name, Monitors: []GroupMonitor{}}
		for _, m := range g.MonitorList {
			group.Monitors = append(group.Monitors, GroupMonitor{ID: m.ID(), SendURL: m.Bool("sendUrl")})
		}
		page.Groups = append(page.Groups, group)
	}
	return nil
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
