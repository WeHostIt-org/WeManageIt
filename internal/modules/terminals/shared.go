package terminals

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/terminal"
)

// Shared typing (Remote Access RA5): the owner of a session Remote Access
// tracks may let another person type in it. Everyone else who attaches or
// watches sees it read only. The owner chooses each person and can take
// typing back at once; who types is shown to everyone in the session (an
// announcement and the session's Typists) and kept in the recording as a
// marker each time the person typing changes.

// Typist is a person the owner lets type in a session.
type Typist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Commands from the command policy (Remote Access RA5): patterns checked
// against each line typed in a terminal session. They are a guard rail,
// not a security boundary: what reaches the shell another way (history,
// completion, pasting into an editor, scripts) is not seen.

// CommandRule is one pattern of the command policy: deny refuses a line
// that matches, alert lets it through and tells administrators, allow
// lets through only lines that match an allow rule of the same Group (one
// access policy) when that group has any.
type CommandRule struct {
	Pattern string
	Action  string
	Group   int
	Re      *regexp.Regexp
}

// Command policy actions.
const (
	CommandAllow = "allow"
	CommandDeny  = "deny"
	CommandAlert = "alert"
)

// maxLine bounds a line the command policy tracks: past it the line is
// judged as it stands.
const maxLine = 4096

// CheckCommand judges one typed line: deny when a deny rule matches, or
// when allow rules exist and none matches; alert when an alert rule
// matches; "" to let it through quietly. pattern names the rule.
//
// Text of several lines (a command run through the API) is judged line by
// line: a deny on any line refuses it all, and any alert is reported.
func CheckCommand(rules []CommandRule, text string) (action, pattern string) {
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' }) {
		switch a, p := checkLine(rules, line); a {
		case CommandDeny:
			return a, p
		case CommandAlert:
			if action == "" {
				action, pattern = a, p
			}
		}
	}
	return action, pattern
}

// checkLine judges one line.
func checkLine(rules []CommandRule, line string) (action, pattern string) {
	line = strings.TrimSpace(line)
	if line == "" || len(rules) == 0 {
		return "", ""
	}
	// allowed holds, per group with allow rules, whether one matched.
	allowed := map[int]bool{}
	alert := ""
	for _, r := range rules {
		if r.Re == nil {
			continue
		}
		switch r.Action {
		case CommandDeny:
			if r.Re.MatchString(line) {
				return CommandDeny, r.Pattern
			}
		case CommandAllow:
			if !allowed[r.Group] {
				allowed[r.Group] = r.Re.MatchString(line)
			}
		case CommandAlert:
			if alert == "" && r.Re.MatchString(line) {
				alert = r.Pattern
			}
		}
	}
	for _, ok := range allowed {
		if !ok {
			return CommandDeny, "(not on the allow list)"
		}
	}
	if alert != "" {
		return CommandAlert, alert
	}
	return "", ""
}

// lineBuf follows what one person types into a shell's line: printable
// text, backspace, Ctrl+U and Ctrl+C. Escape sequences (arrows, history)
// are skipped, which is why the policy is only a guard rail. start is the
// terminal's count of printed characters when the line began, so the line
// counts as echoed only by output that came after it was typed.
type lineBuf struct {
	b     []byte
	esc   int // 0 none, 1 after ESC, 2 inside a CSI or SS3 sequence
	start uint64
}

// verdict is one finished line and what the policy said of it.
type verdict struct {
	line, action, pattern string
}

// take follows typed bytes up to the first Enter outside an escape
// sequence. It returns how many bytes it consumed (the Enter excluded) and
// whether it stopped at an Enter. printed is the terminal's count of
// printed characters now.
func (l *lineBuf) take(data []byte, printed uint64) (n int, enter bool) {
	for i, c := range data {
		switch {
		case l.esc == 1:
			if c == '[' || c == 'O' {
				l.esc = 2
			} else {
				l.esc = 0
			}
			continue
		case l.esc == 2:
			if c >= 0x40 && c <= 0x7e {
				l.esc = 0
			}
			continue
		}
		switch c {
		case '\r', '\n':
			return i, true
		case 0x1b:
			l.esc = 1
		case 0x7f, 0x08:
			if len(l.b) > 0 {
				_, size := utf8.DecodeLastRune(l.b)
				l.b = l.b[:len(l.b)-size]
			}
		case 0x15, 0x03:
			l.b = l.b[:0]
		default:
			if (c >= 0x20 || c == '\t') && len(l.b) < maxLine {
				if len(l.b) == 0 {
					l.start = printed
				}
				l.b = append(l.b, c)
			}
		}
	}
	return len(data), false
}

// echoLine follows the terminal's current output line well enough to tell
// whether a typed line was echoed: printable text written at the cursor,
// carriage return, newline, backspace and the cursor and erase sequences
// shells use to redraw a line. printed counts every character written.
type echoLine struct {
	line    []rune
	cursor  int
	printed uint64
	esc     int // 0 none, 1 after ESC, 2 CSI, 3 OSC or string
	params  []byte
	partial []byte // an incomplete UTF-8 sequence
}

func (e *echoLine) put(r rune) {
	for len(e.line) < e.cursor {
		e.line = append(e.line, ' ')
	}
	if e.cursor < len(e.line) {
		e.line[e.cursor] = r
	} else {
		e.line = append(e.line, r)
	}
	e.cursor++
	e.printed++
	if len(e.line) > 2*maxLine {
		cut := len(e.line) - maxLine
		e.line = append(e.line[:0], e.line[cut:]...)
		e.cursor = max(0, e.cursor-cut)
	}
}

func (e *echoLine) csi(final byte) {
	n := 0
	for _, c := range e.params {
		if c >= '0' && c <= '9' && n < 10000 {
			n = n*10 + int(c-'0')
		} else if c == ';' {
			break
		}
	}
	one := max(n, 1)
	switch final {
	case 'K':
		switch n {
		case 0:
			if e.cursor < len(e.line) {
				e.line = e.line[:e.cursor]
			}
		case 1:
			for i := 0; i < e.cursor && i < len(e.line); i++ {
				e.line[i] = ' '
			}
		default:
			e.line = e.line[:0]
		}
	case 'J':
		if n == 0 && e.cursor < len(e.line) {
			e.line = e.line[:e.cursor]
		} else if n >= 2 {
			e.line = e.line[:0]
		}
	case 'C':
		e.cursor = min(e.cursor+one, 2*maxLine)
	case 'D':
		e.cursor = max(0, e.cursor-one)
	case 'G':
		e.cursor = min(one-1, 2*maxLine)
	case 'P':
		if e.cursor < len(e.line) {
			end := min(len(e.line), e.cursor+one)
			e.line = append(e.line[:e.cursor], e.line[end:]...)
		}
	case '@':
		if e.cursor < len(e.line) {
			blanks := make([]rune, min(one, maxLine))
			for i := range blanks {
				blanks[i] = ' '
			}
			e.line = append(e.line[:e.cursor], append(blanks, e.line[e.cursor:]...)...)
		}
	case 'H', 'f', 'A', 'B', 'E', 'F':
		// Another line: start over.
		e.line, e.cursor = e.line[:0], 0
	}
}

// write follows terminal output.
func (e *echoLine) write(p []byte) {
	if len(e.partial) > 0 {
		p = append(append([]byte(nil), e.partial...), p...)
		e.partial = e.partial[:0]
	}
	for len(p) > 0 {
		c := p[0]
		switch e.esc {
		case 1:
			p = p[1:]
			switch c {
			case '[':
				e.esc, e.params = 2, e.params[:0]
			case ']', 'P', '_', '^':
				e.esc = 3
			default:
				e.esc = 0
			}
			continue
		case 2:
			p = p[1:]
			if c >= 0x40 && c <= 0x7e {
				e.esc = 0
				e.csi(c)
			} else if len(e.params) < 32 {
				e.params = append(e.params, c)
			}
			continue
		case 3:
			p = p[1:]
			if c == 0x07 {
				e.esc = 0
			} else if c == 0x1b {
				e.esc = 1
			}
			continue
		}
		if c < 0x80 {
			p = p[1:]
			switch {
			case c == 0x1b:
				e.esc = 1
			case c == '\r':
				e.cursor = 0
			case c == '\n':
				e.line, e.cursor = e.line[:0], 0
			case c == 0x08:
				e.cursor = max(0, e.cursor-1)
			case c >= 0x20 && c != 0x7f:
				e.put(rune(c))
			}
			continue
		}
		if !utf8.FullRune(p) {
			e.partial = append(e.partial[:0], p...)
			return
		}
		r, size := utf8.DecodeRune(p)
		p = p[size:]
		if r == 0x9b {
			e.esc, e.params = 2, e.params[:0]
			continue
		}
		if r != utf8.RuneError && r >= 0xa0 {
			e.put(r)
		}
	}
}

// echoed reports whether a typed line shows on the terminal's current
// line, printed after the line began: a shell echoes what is typed at its
// prompt, while a password prompt (sudo, ssh, a database client) prints
// nothing of it.
func (e *echoLine) echoed(l *lineBuf) bool {
	typed := []rune(strings.TrimRight(string(l.b), " "))
	if len(typed) == 0 {
		return false
	}
	if e.printed-l.start < uint64(len(typed)) {
		return false
	}
	shown := []rune(strings.TrimRight(string(e.line), " "))
	if len(shown) < len(typed) {
		return false
	}
	return string(shown[len(shown)-len(typed):]) == string(typed)
}

// echoWait is how long an Enter waits for the terminal to echo its line
// (a line pasted with its Enter arrives before the echo).
const echoWait = 400 * time.Millisecond

// Errors of shared typing.
var (
	errNoSession = errors.New("The session has ended")
	errNotOwner  = errors.New("Only the person who opened the session chooses who may type in it")
)

// consent reports whether other people need the owner's consent to type
// in a session: every session Remote Access launched or records. Other
// terminals stay shared among administrators as before.
func consent(i Info) bool { return i.ConnectionID != "" || i.Recorded }

// mayType reports whether a person may type in a session now.
func (s *session) mayType(userID string) bool {
	if s.info.Service != "" {
		return false
	}
	if userID == s.info.OwnerID || !consent(s.info) {
		return true
	}
	_, ok := s.typists[userID]
	return ok
}

// Invite lets a person type in a session its owner opened. ownerID must
// be the session's owner. The session announces it to everyone in it.
func (m *Module) Invite(id, ownerID string, t Typist) error {
	s := m.find(id)
	if s == nil {
		return errNoSession
	}
	s.mu.Lock()
	switch {
	case s.info.State != "running":
		s.mu.Unlock()
		return errNoSession
	case s.info.OwnerID != ownerID:
		s.mu.Unlock()
		return errNotOwner
	case s.info.Graphical != "" || s.info.Service != "":
		s.mu.Unlock()
		return errors.New("Only terminal sessions can be shared for typing")
	case t.ID == ownerID:
		s.mu.Unlock()
		return errors.New("You already type in your own session")
	case len(s.typists) >= maxTypists:
		if _, ok := s.typists[t.ID]; !ok {
			s.mu.Unlock()
			return errors.New("Up to 3 other people may type in one session")
		}
	}
	if s.typists == nil {
		s.typists = map[string]string{}
	}
	s.typists[t.ID] = t.Name
	s.shared = true
	s.info.Typists = typistList(s.typists)
	recorded := s.info.Recorded
	s.mu.Unlock()
	m.announce(id, "\r\n\x1b[2m["+clean(t.Name)+" may now type in this session]\x1b[0m\r\n", recorded)
	return nil
}

// Uninvite takes typing back from a person at once. ownerID must be the
// session's owner, or empty when Core takes it back (the person lost the
// right).
func (m *Module) Uninvite(id, ownerID, userID string) error {
	s := m.find(id)
	if s == nil {
		return errNoSession
	}
	s.mu.Lock()
	if ownerID != "" && s.info.OwnerID != ownerID {
		s.mu.Unlock()
		return errNotOwner
	}
	name, ok := s.typists[userID]
	delete(s.typists, userID)
	delete(s.lines, userID)
	s.info.Typists = typistList(s.typists)
	recorded, running := s.info.Recorded, s.info.State == "running"
	s.mu.Unlock()
	if ok && running {
		m.announce(id, "\r\n\x1b[2m["+clean(name)+" may no longer type in this session]\x1b[0m\r\n", recorded)
	}
	return nil
}

// Typing reports whether a person may type in a session now, for Remote
// Access's live check of watchers who may type.
func (m *Module) Typing(id, userID string) bool {
	s := m.find(id)
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.typists[userID]
	return ok
}

// Owner names a session's owner, for Remote Access.
func (m *Module) Owner(id string) (string, bool) {
	s := m.find(id)
	if s == nil {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info.OwnerID, true
}

const maxTypists = 3

func typistList(m map[string]string) []Typist {
	out := []Typist{}
	for id, name := range m {
		out = append(out, Typist{ID: id, Name: name})
	}
	sortTypists(out)
	return out
}

func sortTypists(t []Typist) {
	for i := 1; i < len(t); i++ {
		for j := i; j > 0 && strings.ToLower(t[j].Name) < strings.ToLower(t[j-1].Name); j-- {
			t[j], t[j-1] = t[j-1], t[j]
		}
	}
}

// clean keeps a name printable inside a terminal announcement.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0x9b {
			return -1
		}
		return r
	}, s)
}

// errMayNotType: the person may not type in the session now.
var errMayNotType = errors.New("You may not type in this session")

// typingAllowed reports, under s.mu, whether a person's keys reach the
// session. Through the watch socket, where the owner's typists type, the
// owner and their typists; through attach, only the owner, or anyone in a
// session that needs no consent: a typist (an administrator too) types
// only through the watch socket, which Remote Access checks.
func (s *session) typingAllowed(userID string, watch bool) bool {
	if s.info.State != "running" || s.info.Service != "" {
		return false
	}
	if watch {
		return s.mayType(userID)
	}
	return userID == s.info.OwnerID || !consent(s.info)
}

// mayResize reports, under s.mu, whether a person's window sets the
// terminal's size: only the owner's in a session that needs consent.
func (s *session) mayResize(userID string) bool {
	return s.info.State == "running" && (userID == s.info.OwnerID || !consent(s.info))
}

// typed sends one person's keystrokes to a session: the command policy,
// the recording (with a marker when the person typing changes in a shared
// session), then the terminal. watch says the keys came through the watch
// socket. The right to type is checked under the session's lock for each
// part of the frame, so typing taken back stops at once.
//
// The command policy judges a line when its Enter arrives, and only when
// the terminal echoed it: a line typed at a password prompt (sudo, ssh, a
// database client) is not echoed, so it is neither judged nor stored, and
// its Enter goes through.
func (m *Module) typed(s *session, userID, name string, data []byte, watch bool) error {
	first := true
	for len(data) > 0 {
		s.mu.Lock()
		if !s.typingAllowed(userID, watch) {
			s.mu.Unlock()
			return errMayNotType
		}
		backend, rec, rules := s.backend, s.rec, s.commands
		if s.info.Graphical != "" {
			rules = nil
		}
		marker := ""
		if first {
			if s.shared && s.lastTypist != userID {
				marker = "Typed by " + name
			}
			s.lastTypist = userID
			first = false
		}
		s.info.LastActivity = time.Now()
		part, rest, enter := data, []byte(nil), false
		var lb *lineBuf
		if len(rules) > 0 {
			if s.lines == nil {
				s.lines = map[string]*lineBuf{}
			}
			lb = s.lines[userID]
			if lb == nil {
				lb = &lineBuf{}
				s.lines[userID] = lb
			}
			n, e := lb.take(data, s.echo.printed)
			part, rest, enter = data[:n], data[n:], e
		}
		s.mu.Unlock()
		if marker != "" {
			if mk, ok := rec.(interface{ Marker(string) }); ok {
				mk.Marker(marker)
			}
		}
		if err := send(backend, rec, part); err != nil {
			return err
		}
		if !enter {
			return nil
		}
		key := rest[:1]
		data = rest[1:]
		v, judged := judgeLine(s, lb, rules)
		if judged && v.action != "" {
			if c, ok := rec.(interface {
				Command(userID, name, line, action, pattern string)
			}); ok {
				c.Command(userID, name, v.line, v.action, v.pattern)
			}
		}
		if judged && v.action == CommandDeny {
			key = []byte{0x03}
			s.mu.Lock()
			id, recorded := s.info.ID, s.info.Recorded
			s.mu.Unlock()
			m.announce(id, "\r\n\x1b[2m[The command policy refused this line]\x1b[0m\r\n", recorded)
		}
		s.mu.Lock()
		ok := s.typingAllowed(userID, watch)
		s.mu.Unlock()
		if !ok {
			return errMayNotType
		}
		if err := send(backend, rec, key); err != nil {
			return err
		}
	}
	return nil
}

// send passes typed bytes to the recording and the terminal.
func send(backend terminal.Session, rec Recording, p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if rec != nil {
		rec.Input(p)
	}
	if backend == nil {
		return errNoSession
	}
	_, err := backend.Write(p)
	return err
}

// judgeLine finishes the line at an Enter: it waits a moment for the
// terminal to echo it, then judges it. A line that did not echo is not
// judged (judged false) and its text is dropped.
func judgeLine(s *session, lb *lineBuf, rules []CommandRule) (verdict, bool) {
	deadline := time.Now().Add(echoWait)
	for {
		s.mu.Lock()
		if len(lb.b) == 0 {
			s.mu.Unlock()
			return verdict{}, false
		}
		if s.echo.echoed(lb) {
			line := string(lb.b)
			lb.b = lb.b[:0]
			s.mu.Unlock()
			action, pattern := CheckCommand(rules, line)
			return verdict{line: line, action: action, pattern: pattern}, true
		}
		if s.info.State != "running" || !time.Now().Before(deadline) {
			lb.b = lb.b[:0]
			s.mu.Unlock()
			return verdict{}, false
		}
		s.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
}

// dropTypists takes typing back from everyone but the owner: the access
// policies no longer allow shared typing.
func (m *Module) dropTypists(id string) {
	s := m.find(id)
	if s == nil {
		return
	}
	s.mu.Lock()
	ids := make([]string, 0, len(s.typists))
	for uid := range s.typists {
		ids = append(ids, uid)
	}
	s.mu.Unlock()
	for _, uid := range ids {
		_ = m.Uninvite(id, "", uid)
	}
}

// Typists lists who may type in a session besides its owner.
func (m *Module) Typists(id string) []Typist {
	s := m.find(id)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return typistList(s.typists)
}
