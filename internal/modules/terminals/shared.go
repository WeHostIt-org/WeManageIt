package terminals

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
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
func CheckCommand(rules []CommandRule, line string) (action, pattern string) {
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
// are skipped, which is why the policy is only a guard rail.
type lineBuf struct {
	b   []byte
	esc int // 0 none, 1 after ESC, 2 inside a CSI or SS3 sequence
}

// verdict is one finished line and what the policy said of it.
type verdict struct {
	line, action, pattern string
}

// feed passes typed bytes through the policy: lines a deny rule refuses
// have their Enter replaced by Ctrl+C, so the shell drops them. It returns
// what to send on and the lines judged.
func (l *lineBuf) feed(rules []CommandRule, data []byte) ([]byte, []verdict) {
	out := make([]byte, 0, len(data))
	var judged []verdict
	for _, c := range data {
		switch {
		case l.esc == 1:
			if c == '[' || c == 'O' {
				l.esc = 2
			} else {
				l.esc = 0
			}
			out = append(out, c)
			continue
		case l.esc == 2:
			if c >= 0x40 && c <= 0x7e {
				l.esc = 0
			}
			out = append(out, c)
			continue
		}
		switch c {
		case '\r', '\n':
			action, pattern := CheckCommand(rules, string(l.b))
			if action != "" {
				judged = append(judged, verdict{line: string(l.b), action: action, pattern: pattern})
			}
			l.b = l.b[:0]
			if action == CommandDeny {
				out = append(out, 0x03)
				continue
			}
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
				l.b = append(l.b, c)
			}
		}
		out = append(out, c)
	}
	return out, judged
}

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

// typed sends one person's keystrokes to a session: the command policy,
// the recording (with a marker when the person typing changes in a shared
// session), then the terminal.
func (m *Module) typed(s *session, userID, name string, data []byte) error {
	s.mu.Lock()
	backend, rec, rules := s.backend, s.rec, s.commands
	marker := ""
	if s.shared && s.lastTypist != userID {
		marker = "Typed by " + name
	}
	s.lastTypist = userID
	s.info.LastActivity = time.Now()
	var judged []verdict
	if len(rules) > 0 && s.info.Graphical == "" {
		if s.lines == nil {
			s.lines = map[string]*lineBuf{}
		}
		lb := s.lines[userID]
		if lb == nil {
			lb = &lineBuf{}
			s.lines[userID] = lb
		}
		data, judged = lb.feed(rules, data)
	}
	recorded, id := s.info.Recorded, s.info.ID
	s.mu.Unlock()
	if rec != nil {
		if mk, ok := rec.(interface{ Marker(string) }); ok && marker != "" {
			mk.Marker(marker)
		}
		rec.Input(data)
	}
	for _, v := range judged {
		if c, ok := rec.(interface {
			Command(userID, name, line, action, pattern string)
		}); ok {
			c.Command(userID, name, v.line, v.action, v.pattern)
		}
		if v.action == CommandDeny {
			m.announce(id, "\r\n\x1b[2m[The command policy refused this line]\x1b[0m\r\n", recorded)
		}
	}
	if backend == nil {
		return errNoSession
	}
	_, err := backend.Write(data)
	return err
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
