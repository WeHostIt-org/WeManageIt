package terminals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// Protocol is the browser and CLI subprotocol for attaching to a terminal.
const Protocol = "wmi.terminal.v1"

func control(ctx context.Context, conn *websocket.Conn, c terminal.Control) error {
	b, _ := json.Marshal(c)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, b)
}

// attach streams the scrollback and live output to a WebSocket and forwards
// keystrokes and resizes. Several administrators may attach at once; closing
// the connection detaches without ending the session.
func (m *Module) attach(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if err := platform.WebSocketOrigin(r, m.Secure); err != nil {
		status := 403
		if errors.Is(err, platform.ErrWebSocketQuery) {
			status = 400
		}
		platform.Error(w, status, err.Error())
		return
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), Protocol) {
		platform.Error(w, 400, "Request the "+Protocol+" WebSocket subprotocol")
		return
	}
	s := m.findFor(r, r.PathValue("id"))
	if s == nil {
		platform.Error(w, 404, "Terminal not found")
		return
	}
	// A desktop's drawing cannot be replayed to a second browser: a
	// graphical session opens in one tab, once. The tab claims it here,
	// under the lock and before anything else, so two at once cannot both
	// pass; from here on, however this attachment ends, so does the desktop.
	s.mu.Lock()
	state, attached, graphical, opened, service := s.info.State, s.info.Attached, s.info.Graphical != "", s.opened, s.info.Service
	claimed := graphical && state != "starting" && attached == 0 && !opened
	if claimed {
		s.opened = true
	}
	s.mu.Unlock()
	if service != "" {
		platform.Error(w, 409, "This session has no terminal: open it from Remote Connections")
		return
	}
	if state == "starting" {
		platform.Error(w, 409, "The terminal is still starting")
		return
	}
	if graphical && !claimed {
		platform.Error(w, 409, "This desktop is open in another tab, or was closed; open the connection again")
		return
	}
	if claimed {
		// Closing the tab, or being refused, ends the desktop session.
		defer m.end(s.info.ID, "The browser tab closed")
	}
	// Reattaching is opening again: the access policies (Remote Access)
	// decide as they would for a new terminal.
	s.mu.Lock()
	connID, envID := s.info.ConnectionID, s.info.EnvironmentID
	s.mu.Unlock()
	policy := m.policyCheck(person(r), connID, envID)
	if err := policy(r.Context()); err != nil {
		refuse(w, err)
		return
	}
	m.mu.Lock()
	if m.attached >= maxAttachments || attached >= maxPerSession {
		m.mu.Unlock()
		platform.Error(w, 429, "Terminal connection limit reached")
		return
	}
	m.attached++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.attached--
		m.mu.Unlock()
	}()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Protocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != Protocol {
		conn.Close(websocket.StatusPolicyViolation, Protocol+" required")
		return
	}
	conn.SetReadLimit(1 << 20)
	platform.Audit(m.DB, r, "terminal.attach", s.info.ID, "success")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The attachment ends when the person loses the access that let them
	// attach, even while the session itself goes on.
	s.mu.Lock()
	env, target, via, own := s.info.EnvironmentID, s.info.Target, serverVia(s.info.Via, s.info.Login), s.check
	s.mu.Unlock()
	server := ""
	check := own
	if check == nil {
		if e, _, err := m.Environments.Get(r.Context(), env); err == nil && strings.HasPrefix(e.Endpoint, "agent://") && via != "teleport" {
			server = env
		}
		check = m.stillAllowed(env, target, via)
	}
	forget := m.live().Add(platform.LiveSocket{Kind: "terminal-attach", UserID: platform.CurrentUser(r).ID, Grant: platform.LiveGrant(r), Agent: server,
		Check: both(check, m.policyLive(person(r), connID, envID)),
		Close: func(reason string) {
			conn.Close(websocket.StatusPolicyViolation, platform.CloseReason(reason))
			cancel()
		}})
	defer forget()
	snapshot, ch := m.subscribe(s, true, 512)

	if len(snapshot) > 0 && conn.Write(ctx, websocket.MessageBinary, snapshot) != nil {
		if ch != nil {
			m.unsubscribe(s, ch)
		}
		return
	}
	if ch == nil {
		m.sendExit(ctx, conn, s)
		return
	}
	defer m.unsubscribe(s, ch)
	me := platform.CurrentUser(r)
	go func() {
		defer cancel()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			s.mu.Lock()
			backend, running := s.backend, s.info.State == "running"
			s.info.LastActivity = time.Now()
			s.mu.Unlock()
			if !running {
				continue
			}
			if kind == websocket.MessageBinary {
				if graphical {
					// Typed input of a desktop (key events) is never recorded.
					if _, err := backend.Write(data); err != nil {
						return
					}
					continue
				}
				// In a session Remote Access launched or records, only its
				// owner and the people they let type may type; everyone
				// else sees it read only.
				// The right is checked inside typed, under the session's lock.
				_ = m.typed(s, me.ID, me.Username, data, false)
				continue
			}
			var c terminal.Control
			if json.Unmarshal(data, &c) == nil && c.Type == "resize" {
				// Only the owner's window sizes a session others watch or
				// type in.
				s.mu.Lock()
				may := s.mayResize(me.ID)
				s.mu.Unlock()
				if !may {
					continue
				}
				cols, rows := terminal.Size(c.Cols, c.Rows)
				s.resize(cols, rows)
				_ = backend.Resize(cols, rows)
			}
		}
	}()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			pingCtx, stop := context.WithTimeout(ctx, 15*time.Second)
			err := conn.Ping(pingCtx)
			stop()
			if err != nil {
				return
			}
		case chunk, ok := <-ch:
			if !ok {
				if ended(s) {
					m.sendExit(ctx, conn, s)
				} else {
					conn.Close(websocket.StatusTryAgainLater, "Terminal output fell behind; reconnect to continue")
				}
				return
			}
			if conn.Write(ctx, websocket.MessageBinary, chunk) != nil {
				return
			}
		}
	}
}

// Watch streams a session to someone Remote Access lets watch it, read
// only: nothing they send reaches the terminal. What they see comes from
// feed, Remote Access's masked copy of the output, not from the terminal
// itself, and watchers have their own limits there: they never count as
// attached nor take a terminal's connection slots. Remote Access checks the
// right before calling it, and check again while it lasts; started audits
// the watch before the socket opens.
func (m *Module) Watch(w http.ResponseWriter, r *http.Request, id string, check func(context.Context) error, started func() error, feed func() (WatchFeed, error)) {
	if err := platform.WebSocketOrigin(r, m.Secure); err != nil {
		status := 403
		if errors.Is(err, platform.ErrWebSocketQuery) {
			status = 400
		}
		platform.Error(w, status, err.Error())
		return
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), Protocol) {
		platform.Error(w, 400, "Request the "+Protocol+" WebSocket subprotocol")
		return
	}
	s := m.find(id)
	if s == nil {
		platform.Error(w, 409, "The session has ended")
		return
	}
	s.mu.Lock()
	graphical := s.info.Graphical != ""
	s.mu.Unlock()
	f, err := feed()
	if err != nil {
		var re *RemoteError
		if errors.As(err, &re) {
			platform.Error(w, re.Status, re.Message)
		} else {
			platform.Error(w, 409, err.Error())
		}
		return
	}
	defer f.Stop()
	if graphical != (f.Desktop != nil) {
		platform.Error(w, 409, "The session cannot be watched this way")
		return
	}
	if err := started(); err != nil {
		platform.Error(w, 500, "Could not record the watch in the audit trail")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Protocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != Protocol {
		conn.Close(websocket.StatusPolicyViolation, Protocol+" required")
		return
	}
	conn.SetReadLimit(4 << 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	forget := m.live().Add(platform.LiveSocket{Kind: "terminal-watch", UserID: platform.CurrentUser(r).ID, Grant: platform.LiveGrant(r),
		Check: check,
		Close: func(reason string) {
			conn.Close(websocket.StatusPolicyViolation, platform.CloseReason(reason))
			cancel()
		}})
	defer forget()
	if graphical {
		watchDesktop(ctx, cancel, conn, f.Desktop)
		if ended(s) {
			m.sendExit(context.Background(), conn, s)
		}
		return
	}
	if len(f.Backlog) > 0 && conn.Write(ctx, websocket.MessageBinary, f.Backlog) != nil {
		return
	}
	me := platform.CurrentUser(r)
	go func() {
		// Input reaches the terminal only from a person its owner lets type
		// (shared typing), checked on every message; anything else a
		// watcher sends is dropped.
		defer cancel()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if kind != websocket.MessageBinary {
				continue
			}
			// typed checks the right under the session's lock.
			_ = m.typed(s, me.ID, me.Username, data, true)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case chunk, ok := <-f.Output:
			if !ok {
				// The feed closes as the session ends, a moment before the
				// terminal records its exit.
				for i := 0; i < 20 && !ended(s); i++ {
					time.Sleep(100 * time.Millisecond)
				}
				if ended(s) {
					m.sendExit(ctx, conn, s)
				} else {
					conn.Close(websocket.StatusTryAgainLater, "Watching fell behind; reconnect to continue")
				}
				return
			}
			if conn.Write(ctx, websocket.MessageBinary, chunk) != nil {
				return
			}
		}
	}
}

// ended reports whether the session finished. The state changes in the same
// critical section that closes subscriber channels, so it is reliable there.
func ended(s *session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info.State == "exited"
}

func (m *Module) sendExit(ctx context.Context, conn *websocket.Conn, s *session) {
	s.mu.Lock()
	code := -1
	if s.info.ExitCode != nil {
		code = *s.info.ExitCode
	}
	s.mu.Unlock()
	_ = control(ctx, conn, terminal.Control{Type: "exit", Code: &code})
	conn.Close(websocket.StatusNormalClosure, "")
}

const maxCommandOutput = 1 << 20

// execute runs one command line in the session's shell and returns its
// output and exit status. Markers are split in the typed line so the
// terminal's echo of the command can never be mistaken for them.
func (m *Module) execute(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Command
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = 60
	}
	in.Command = strings.TrimSpace(in.Command)
	if in.Command == "" || len(in.Command) > 4096 || strings.ContainsAny(in.Command, "\r\n") || in.TimeoutSeconds < 1 || in.TimeoutSeconds > 600 {
		platform.Error(w, 400, "Send one command line of up to 4096 bytes (combine commands with ; or &&) and a timeout of 1–600 seconds")
		return
	}
	s := m.findFor(r, r.PathValue("id"))
	if s == nil {
		platform.Error(w, 404, "Terminal not found")
		return
	}
	s.mu.Lock()
	console := s.check != nil
	s.mu.Unlock()
	if console {
		// A console may be at a login prompt or in any program: type in it.
		platform.Error(w, 409, "Commands cannot be sent to a guest console; attach and type in it")
		return
	}
	me := platform.CurrentUser(r)
	s.mu.Lock()
	may, rules, rec, graphical, running := s.typingAllowed(me.ID, false), s.commands, s.rec, s.info.Graphical != "", s.info.State == "running"
	s.mu.Unlock()
	// An ended session refuses everyone alike; typingAllowed is false then
	// too, which is not a matter of who asks.
	if !running {
		platform.Error(w, 409, "The terminal has ended")
		return
	}
	if !may || graphical {
		platform.Error(w, 403, "Only the person who opened this session may run commands in it")
		return
	}
	if action, pattern := CheckCommand(rules, in.Command); action != "" {
		if c, ok := rec.(interface {
			Command(userID, name, line, action, pattern string)
		}); ok {
			c.Command(me.ID, me.Username, in.Command, action, pattern)
		}
		if action == CommandDeny {
			platform.Error(w, 403, "The command policy refused this command")
			return
		}
	}
	if !s.exec.TryLock() {
		platform.Error(w, 409, "Another command is running in this terminal")
		return
	}
	defer s.exec.Unlock()
	_, ch := m.subscribe(s, false, 4096)
	if ch == nil {
		platform.Error(w, 409, "The terminal has ended")
		return
	}
	defer m.unsubscribe(s, ch)
	id := token()
	begin := []byte("__WMI_BEGIN_" + id + "__")
	end := regexp.MustCompile(`\r?\n__WMI_END_` + id + `_(\d+)__`)
	line := fmt.Sprintf("printf '%%s%%s\\n' __WMI_BEGIN_ %s__; %s; printf '\\n%%s%%s_%%d__\\n' __WMI_END_ %s \"$?\"\n", id, in.Command, id)
	s.mu.Lock()
	backend := s.backend
	s.info.LastActivity = time.Now()
	s.mu.Unlock()
	s.input([]byte(line))
	if _, err := backend.Write([]byte(line)); err != nil {
		platform.Error(w, 502, "Could not write to the terminal")
		return
	}
	platform.Audit(m.DB, r, "terminal.execute", s.info.ID, "success")
	timeout := time.NewTimer(time.Duration(in.TimeoutSeconds) * time.Second)
	defer timeout.Stop()
	var buf bytes.Buffer
	result := Result{}
	output := func() string {
		data := buf.Bytes()
		i := bytes.Index(data, begin)
		if i < 0 {
			return ""
		}
		data = data[i+len(begin):]
		data = bytes.TrimPrefix(bytes.TrimPrefix(data, []byte("\r")), []byte("\n"))
		if loc := end.FindIndex(data); loc != nil {
			data = data[:loc[0]]
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	for {
		select {
		case chunk, ok := <-ch:
			if !ok {
				if ended(s) {
					platform.Error(w, 409, "The terminal ended before the command finished")
				} else {
					platform.Error(w, 503, "Command output was too fast to capture")
				}
				return
			}
			if buf.Len() < maxCommandOutput+1024 {
				buf.Write(chunk)
			}
			data := buf.Bytes()
			if i := bytes.Index(data, begin); i >= 0 {
				if match := end.FindSubmatch(data[i:]); match != nil {
					var code int
					fmt.Sscanf(string(match[1]), "%d", &code)
					result.ExitCode = &code
					result.Output = output()
					platform.JSON(w, 200, result)
					return
				}
			}
		case <-timeout.C:
			result.TimedOut = true
			result.Output = output()
			platform.JSON(w, 200, result)
			return
		case <-r.Context().Done():
			return
		}
	}
}
