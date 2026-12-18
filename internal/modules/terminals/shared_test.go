package terminals

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func rule(pattern, action string, group int) CommandRule {
	return CommandRule{Pattern: pattern, Action: action, Group: group, Re: regexp.MustCompile(pattern)}
}

func TestCheckCommand(t *testing.T) {
	rules := []CommandRule{rule(`^rm\s+-rf\s+/`, CommandDeny, 0), rule(`^sudo\b`, CommandAlert, 0)}
	for line, want := range map[string]string{"rm -rf /": CommandDeny, "  rm -rf /var": CommandDeny, "sudo ls": CommandAlert, "ls -l": "", "": ""} {
		if got, _ := CheckCommand(rules, line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
	// Allow lists are per policy: every policy with one must allow the line.
	allow := []CommandRule{rule(`^(ls|cat)\b`, CommandAllow, 1), rule(`^ls\b`, CommandAllow, 2)}
	if got, _ := CheckCommand(allow, "ls /etc"); got != "" {
		t.Fatalf("both lists allow ls: %q", got)
	}
	if got, _ := CheckCommand(allow, "cat /etc/hosts"); got != CommandDeny {
		t.Fatalf("the second list does not allow cat: %q", got)
	}
	if got, _ := CheckCommand(nil, "anything"); got != "" {
		t.Fatalf("no rules: %q", got)
	}
}

func TestLineBufDeniesEnter(t *testing.T) {
	rules := []CommandRule{rule(`^shutdown\b`, CommandDeny, 0), rule(`^reboot`, CommandAlert, 0)}
	var l lineBuf
	// Typed with a typo fixed by backspace, an arrow key in between.
	out, judged := l.feed(rules, []byte("shutx\x7fdown \x1b[D-h now\r"))
	if len(judged) != 1 || judged[0].action != CommandDeny || judged[0].line != "shutdown -h now" {
		t.Fatalf("judged %+v", judged)
	}
	if !bytes.HasSuffix(out, []byte{0x03}) || bytes.Contains(out, []byte("\r")) {
		t.Fatalf("Enter of a denied line must become Ctrl+C: %q", out)
	}
	out, judged = l.feed(rules, []byte("reboot\r"))
	if len(judged) != 1 || judged[0].action != CommandAlert || !bytes.HasSuffix(out, []byte("\r")) {
		t.Fatalf("an alert line goes through: %q %+v", out, judged)
	}
	// Ctrl+U clears the line, so what follows is judged alone.
	_, judged = l.feed(rules, []byte("shutdown\x15ls\r"))
	if len(judged) != 0 {
		t.Fatalf("judged %+v", judged)
	}
	// A line longer than the bound is kept bounded.
	l.feed(rules, []byte(strings.Repeat("a", 3*maxLine)))
	if len(l.b) > maxLine {
		t.Fatalf("line grew to %d", len(l.b))
	}
}

// fakeBackend records what reaches the terminal.
type fakeBackend struct {
	mu  sync.Mutex
	got bytes.Buffer
}

func (f *fakeBackend) Read([]byte) (int, error) { select {} }
func (f *fakeBackend) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got.Write(p)
}
func (f *fakeBackend) Resize(int, int) error { return nil }
func (f *fakeBackend) Close() error          { return nil }
func (f *fakeBackend) ExitCode() int         { return -1 }

func sharedSession(m *Module, owner string) (*session, *fakeBackend) {
	b := &fakeBackend{}
	s := &session{backend: b, subs: map[chan []byte]bool{}}
	s.info = Info{ID: "t1", OwnerID: owner, State: "running", ConnectionID: "c1"}
	m.sessions = map[string]*session{"t1": s}
	return s, b
}

func TestSharedTyping(t *testing.T) {
	m := &Module{}
	s, b := sharedSession(m, "owner")
	if s.mayType("guest") {
		t.Fatal("a guest types only once invited")
	}
	if !s.mayType("owner") {
		t.Fatal("the owner types")
	}
	if err := m.Invite("t1", "someone-else", Typist{ID: "guest", Name: "Guest"}); err == nil {
		t.Fatal("only the owner invites")
	}
	if err := m.Invite("t1", "owner", Typist{ID: "owner", Name: "Owner"}); err == nil {
		t.Fatal("the owner cannot invite themselves")
	}
	if err := m.Invite("t1", "owner", Typist{ID: "guest", Name: "Gu\x1b[2Jest"}); err != nil {
		t.Fatal(err)
	}
	if !s.mayType("guest") || !m.Typing("t1", "guest") || len(m.Typists("t1")) != 1 {
		t.Fatal("the guest may type now")
	}
	// The announcement shows the name without its control characters.
	if !bytes.Contains(s.scroll, []byte("Gu[2Jest may now type")) {
		t.Fatalf("announcement %q", s.scroll)
	}
	if err := m.typed(s, "guest", "Guest", []byte("ls\r")); err != nil || b.got.String() != "ls\r" {
		t.Fatalf("guest input %q, %v", b.got.String(), err)
	}
	for _, id := range []string{"a", "b", "c"} {
		_ = m.Invite("t1", "owner", Typist{ID: id, Name: id})
	}
	if len(m.Typists("t1")) != maxTypists {
		t.Fatalf("at most %d typists, have %d", maxTypists, len(m.Typists("t1")))
	}
	if err := m.Uninvite("t1", "owner", "guest"); err != nil || s.mayType("guest") {
		t.Fatal("the owner takes typing back at once")
	}
	m.dropTypists("t1")
	if len(m.Typists("t1")) != 0 {
		t.Fatal("a policy without shared typing takes it back from everyone")
	}
	// A service session (files, forward) has no keyboard at all.
	s.info.Service = "files"
	if s.mayType("owner") {
		t.Fatal("nobody types in a service session")
	}
	s.info.Service = ""
	s.info.Graphical = "rdp"
	if err := m.Invite("t1", "owner", Typist{ID: "guest", Name: "Guest"}); err == nil {
		t.Fatal("desktops are not shared for typing")
	}
}

func TestTypedCommandPolicy(t *testing.T) {
	m := &Module{}
	s, b := sharedSession(m, "owner")
	s.commands = []CommandRule{rule(`^rm\b`, CommandDeny, 0)}
	if err := m.typed(s, "owner", "Owner", []byte("rm -rf x\r")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.got.String(), "\r") || !strings.HasSuffix(b.got.String(), "\x03") {
		t.Fatalf("a denied line never reaches Enter: %q", b.got.String())
	}
	if !bytes.Contains(s.scroll, []byte("command policy refused")) {
		t.Fatalf("the session says so: %q", s.scroll)
	}
}
