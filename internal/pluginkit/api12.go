package pluginkit

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Plugin API 12 adds live consoles: a service's output that Core relays to
// the browser over a WebSocket as plain text, and, for people who may, a
// line of input sent back. Core does the relaying, not the plugin, so it
// can enforce what a console needs:
//
//   - consoles[].open is a read handler Core alone runs, when a person
//     opens the console and again when its credential needs renewing. It
//     returns a ConsoleSpec: the WebSocket to dial and the messages that
//     authenticate, send input and carry output. Whatever it returns (a
//     short-lived token, say) stays in Core: the browser never sees it, and
//     no other path may run the handler.
//   - right and enabledBy guard watching, as API 11's guard actions; the
//     input's own right and enabledBy guard sending a line, checked for
//     every line. Both are checked again while the console is open, and it
//     closes when either goes.
//   - Core dials the WebSocket through its checked dialer, strips terminal
//     control sequences from the output, bounds its size and rate, bounds
//     input lines and their rate, asks the Change Calendar for input when
//     change is set, and audits who opened the console and every line sent.
//
// A console's host is whatever its open handler names, within what Core
// allows: an address the connection names, on its port, or a port the
// console declares (Reaches). Installing a plugin with a console asks the
// administrator's consent for it and each port (console:<id>[:port:<n>]).

// Console is a live console a plugin declares.
type Console struct {
	ID        string        `json:"id"`
	Label     string        `json:"label"`
	Open      string        `json:"open"`
	Right     string        `json:"right"`
	EnabledBy string        `json:"enabledBy"`
	Input     *ConsoleInput `json:"input,omitempty"`
	// Audit names the open handler's inputs recorded with the console's
	// audit entries, such as the server.
	Audit []string `json:"audit,omitempty"`
	// Ports are the ports the console's socket may use on a host other
	// than the connection's own addresses (up to 8). Without them a console
	// reaches only an address the connection names, on its port. They are
	// part of the console's grants, so adding one asks consent again.
	Ports []int `json:"ports,omitempty"`
	// PortsField names a text field of the connection listing, comma
	// separated, which of Ports this connection's console may use (API 15):
	// Core refuses any other port on a host other than the connection's
	// own addresses.
	PortsField string `json:"portsField,omitempty"`
	// TenantRole opens the console to the tenants of a scoped plugin, for
	// watching only: the least tenant role that may (API 24). The right is
	// for the platform's people; the switch holds for tenants too.
	TenantRole string `json:"tenantRole,omitempty"`
}

// defaultPort is a ws, wss, http or https address's port.
func defaultPort(u *url.URL) int {
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return -1
		}
		return n
	}
	switch u.Scheme {
	case "wss", "https":
		return 443
	case "ws", "http":
		return 80
	}
	return -1
}

// Reaches says whether a console may dial target: an address the
// connection names (own), on that address's port, or any host on a port
// the console declares. Core still applies its dialer's address rules.
func (c Console) Reaches(target *url.URL, own []string, values map[string]string) error {
	if target == nil || target.Hostname() == "" {
		return fmt.Errorf("the console's address names no host")
	}
	port := defaultPort(target)
	if port < 1 || port > 65535 {
		return fmt.Errorf("the console's address has no valid port")
	}
	for _, raw := range own {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err == nil && strings.EqualFold(u.Hostname(), target.Hostname()) && defaultPort(u) == port {
			return nil
		}
	}
	listed, err := c.ListedPorts(values)
	if err != nil {
		return err
	}
	for _, p := range c.Ports {
		if p == port {
			if listed != nil && !listed[port] {
				return fmt.Errorf("the console's address uses port %d, which this connection's console ports do not list", port)
			}
			return nil
		}
	}
	return fmt.Errorf("the console's address uses port %d, which is neither the connection's own address nor a port the plugin declares for this console", port)
}

// ConsoleInput is who may send a line to a console, and how much.
type ConsoleInput struct {
	Right     string `json:"right"`
	EnabledBy string `json:"enabledBy"`
	// Max is the longest line (1-1000, 200 by default); PerMinute the most
	// lines a minute (1-60, 20 by default).
	Max       int  `json:"max,omitempty"`
	PerMinute int  `json:"perMinute,omitempty"`
	Change    bool `json:"change,omitempty"`
}

// MaxLine is the longest input line the console takes.
func (c ConsoleInput) MaxLine() int {
	if c.Max > 0 {
		return c.Max
	}
	return 200
}

// Rate is the most input lines the console takes a minute.
func (c ConsoleInput) Rate() int {
	if c.PerMinute > 0 {
		return c.PerMinute
	}
	return 20
}

// ConsoleOf finds a declared console by its ID.
func (m *Manifest) ConsoleOf(id string) (Console, bool) {
	for _, c := range m.Consoles {
		if c.ID == id {
			return c, true
		}
	}
	return Console{}, false
}

// IsConsoleOpen says whether a handler opens a console, which only Core
// may run.
func (m *Manifest) IsConsoleOpen(handler string) bool {
	for _, c := range m.Consoles {
		if c.Open == handler {
			return true
		}
	}
	return false
}

// AuditDetail is what a console's audit entries record of its input.
func (c Console) AuditDetail(args map[string]any) string {
	return Handler{Audit: c.Audit}.AuditDetail(args)
}

// ConsoleSpec is what a console's open handler returns.
type ConsoleSpec struct {
	// Socket is the ws or wss address Core dials; Origin, if set, the
	// Origin header it sends; Protocols the sub-protocols it asks for.
	Socket    string   `json:"socket"`
	Origin    string   `json:"origin,omitempty"`
	Protocols []string `json:"protocols,omitempty"`
	// Auth is the message sent first, and again with a renewed spec's.
	Auth json.RawMessage `json:"auth,omitempty"`
	// After are messages sent once after Auth, such as asking for history.
	After []json.RawMessage `json:"after,omitempty"`
	// Input is the message a line is sent in: every string in it equal to
	// "{line}" becomes the line.
	Input json.RawMessage `json:"input,omitempty"`
	// Output says which messages carry text or a status word, and where.
	Output []ConsoleMatch `json:"output"`
	// Renew lists messages that mean the credential is running out: Core
	// runs the open handler again and sends the new Auth.
	Renew []map[string]string `json:"renew,omitempty"`
}

// ConsoleMatch picks messages by top-level string fields (When) and reads
// the text or status at a path such as args.0.
type ConsoleMatch struct {
	When   map[string]string `json:"when"`
	Text   string            `json:"text,omitempty"`
	Status string            `json:"status,omitempty"`
}

var (
	consolePath  = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}(\.[A-Za-z0-9_]{1,40}){0,4}$`)
	tokenPattern = regexp.MustCompile(`^[!#$%&'*+.^_|~0-9A-Za-z-]{1,100}$`)
)

// CheckSpec checks an open handler's answer before Core dials anything.
func (s *ConsoleSpec) CheckSpec() error {
	if len(s.Socket) > 2000 || !strings.HasPrefix(s.Socket, "wss://") && !strings.HasPrefix(s.Socket, "ws://") {
		return fmt.Errorf("the console's socket must be a ws or wss address")
	}
	if s.Origin != "" && !strings.HasPrefix(s.Origin, "https://") && !strings.HasPrefix(s.Origin, "http://") || len(s.Origin) > 300 || strings.ContainsAny(s.Origin, "\r\n") {
		return fmt.Errorf("the console's origin must be an http or https origin")
	}
	if len(s.Protocols) > 4 {
		return fmt.Errorf("the console asks for up to 4 sub-protocols")
	}
	for _, p := range s.Protocols {
		if !tokenPattern.MatchString(p) {
			return fmt.Errorf("a console sub-protocol is a token")
		}
	}
	if len(s.After) > 4 {
		return fmt.Errorf("the console sends up to 4 messages after its auth")
	}
	for _, raw := range append([]json.RawMessage{s.Auth, s.Input}, s.After...) {
		if len(raw) > 0 && (len(raw) > 8192 || !json.Valid(raw)) {
			return fmt.Errorf("the console's messages are JSON of up to 8 KiB")
		}
	}
	if len(s.Output) == 0 || len(s.Output) > 16 || len(s.Renew) > 4 {
		return fmt.Errorf("the console names 1-16 output matches and up to 4 renew matches")
	}
	for _, o := range s.Output {
		if len(o.When) == 0 || len(o.When) > 4 || (o.Text == "") == (o.Status == "") {
			return fmt.Errorf("each console output match names 1-4 fields and either text or status")
		}
		for _, p := range []string{o.Text, o.Status} {
			if p != "" && !consolePath.MatchString(p) {
				return fmt.Errorf("a console output path is like args.0")
			}
		}
	}
	return nil
}

// Matches says whether a message's top-level fields equal every field of
// when.
func Matches(msg map[string]any, when map[string]string) bool {
	for k, v := range when {
		s, ok := msg[k].(string)
		if !ok || s != v {
			return false
		}
	}
	return len(when) > 0
}

// At reads a string at a path such as args.0 in a message.
func At(msg map[string]any, path string) (string, bool) {
	var cur any = msg
	for _, part := range strings.Split(path, ".") {
		switch v := cur.(type) {
		case map[string]any:
			cur = v[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(v) {
				return "", false
			}
			cur = v[i]
		default:
			return "", false
		}
	}
	s, ok := cur.(string)
	return s, ok
}

// WithLine is the input message with every "{line}" string replaced by the
// line, as a JSON string, so a line cannot change the message's shape.
func WithLine(template json.RawMessage, line string) (json.RawMessage, error) {
	var v any
	if err := json.Unmarshal(template, &v); err != nil {
		return nil, err
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case string:
			if t == "{line}" {
				return line
			}
			return t
		case []any:
			for i := range t {
				t[i] = walk(t[i])
			}
			return t
		case map[string]any:
			for k := range t {
				t[k] = walk(t[k])
			}
			return t
		}
		return x
	}
	return json.Marshal(walk(v))
}

// grants12 names each console and the ports it may use on other hosts:
// its host is chosen by the plugin's open handler, so adding a console or
// a port needs an administrator's consent.
func (m *Manifest) grants12() []string {
	out := []string{}
	if m.API < 12 {
		return out
	}
	for _, c := range m.Consoles {
		out = append(out, "console:"+c.ID)
		for _, p := range c.Ports {
			out = append(out, fmt.Sprintf("console:%s:port:%d", c.ID, p))
		}
	}
	return append(out, m.nodeGuardGrants()...)
}

var consoleID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// api12Problems checks what API 12 adds.
func (m *Manifest) api12Problems(conn map[string]Field, bad func(string, ...any)) {
	if len(m.Consoles) > 0 && m.API < 12 {
		bad("consoles need api 12")
	}
	if len(m.Consoles) > 4 {
		bad("consoles: up to 4")
	}
	m.nodeGuardProblems(conn, bad)
	rights := map[string]bool{}
	for _, r := range m.Rights {
		rights[r.ID] = true
	}
	boolean := func(id string) bool {
		f, ok := conn[id]
		return ok && f.Type == "boolean"
	}
	core := m.personless()
	seen := map[string]bool{}
	for i, c := range m.Consoles {
		w := fmt.Sprintf("console %d", i+1)
		if !consoleID.MatchString(c.ID) || seen[c.ID] {
			bad("%s: ids are unique, 1-32 lowercase letters, digits and hyphens", w)
		}
		seen[c.ID] = true
		if strings.TrimSpace(c.Label) == "" || len(c.Label) > 40 {
			bad("%s: a label of 1-40 characters", w)
		}
		if h, ok := m.Handlers[c.Open]; !ok || h.Mode != "read" {
			bad("%s: open names a read handler", w)
		} else if h.Guarded() || h.StepUp || h.Approval != nil {
			bad("%s: its open handler takes no guards of its own; the console's are checked", w)
		}
		if where, ok := core[c.Open]; ok {
			bad("%s: its open handler is also run from %s; Core alone runs it", w, where)
		}
		if !rights[c.Right] {
			bad("%s: right names a declared right; watching a console needs one", w)
		}
		if !boolean(c.EnabledBy) {
			bad("%s: enabledBy names a boolean field of the connection", w)
		}
		if len(c.Audit) > 8 {
			bad("%s: audit names up to 8 inputs", w)
		}
		if len(c.Ports) > 8 {
			bad("%s: ports names up to 8 ports", w)
		}
		ports := map[int]bool{}
		for _, p := range c.Ports {
			if p < 1 || p > 65535 || ports[p] {
				bad("%s: ports are unique, 1 to 65535", w)
			}
			ports[p] = true
		}
		for _, k := range c.Audit {
			if !namePattern.MatchString(k) {
				bad("%s: audit names inputs, such as server", w)
			}
		}
		if in := c.Input; in != nil {
			if !rights[in.Right] {
				bad("%s: input.right names a declared right", w)
			}
			if !boolean(in.EnabledBy) {
				bad("%s: input.enabledBy names a boolean field of the connection", w)
			}
			if in.Max < 0 || in.Max > 1000 {
				bad("%s: input.max is 1 to 1000", w)
			}
			if in.PerMinute < 0 || in.PerMinute > 60 {
				bad("%s: input.perMinute is 1 to 60", w)
			}
		}
	}
}
