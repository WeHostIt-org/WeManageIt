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

// fakeBackend records what reaches the terminal. With echo set it plays a
// terminal whose line discipline echoes what is typed (a shell prompt);
// off, a password prompt.
type fakeBackend struct {
	mu   sync.Mutex
	got  bytes.Buffer
	s    *session
	echo bool
}

func (f *fakeBackend) Read([]byte) (int, error) { select {} }
func (f *fakeBackend) Write(p []byte) (int, error) {
	f.mu.Lock()
	n, err := f.got.Write(p)
	echo := f.echo
	f.mu.Unlock()
	if echo && f.s != nil {
		var out []byte
		for _, c := range p {
			switch c {
			case '\r':
				out = append(out, '\r', '\n')
			case 0x7f:
				out = append(out, '\b', ' ', '\b')
			case 0x03:
				out = append(out, '^', 'C', '\r', '\n')
			default:
				if c >= 0x20 {
					out = append(out, c)
				}
			}
		}
		f.s.output(out)
	}
	return n, err
}
func (f *fakeBackend) Resize(int, int) error { return nil }
func (f *fakeBackend) Close() error          { return nil }
func (f *fakeBackend) ExitCode() int         { return -1 }
func (f *fakeBackend) setEcho(on bool) {
	f.mu.Lock()
	f.echo = on
	f.mu.Unlock()
}
func (f *fakeBackend) take() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.got.String()
	f.got.Reset()
	return s
}

// output is what pump does with the terminal's output for the policy.
func (s *session) output(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.commands) > 0 {
		s.echo.write(p)
	}
}

func sharedSession(m *Module, owner string) (*session, *fakeBackend) {
	b := &fakeBackend{echo: true}
	s := &session{backend: b, subs: map[chan []byte]bool{}}
	b.s = s
	s.info = Info{ID: "t1", OwnerID: owner, State: "running", ConnectionID: "c1"}
	m.sessions = map[string]*session{"t1": s}
	return s, b
}

// commandLog keeps what the command policy reported.
type commandLog struct {
	mu    sync.Mutex
	lines []string
	input bytes.Buffer
}

func (c *commandLog) Input(p []byte) {
	c.mu.Lock()
	c.input.Write(p)
	c.mu.Unlock()
}
func (c *commandLog) Recorded() bool    { return true }
func (c *commandLog) Secrets(...string) {}
func (c *commandLog) Output([]byte)     {}
func (c *commandLog) Resize(int, int)   {}
func (c *commandLog) End(int, string)   {}
func (c *commandLog) Command(_, _, line, action, _ string) {
	c.mu.Lock()
	c.lines = append(c.lines, action+":"+line)
	c.mu.Unlock()
}
func (c *commandLog) got() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.lines...)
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
	if err := m.typed(s, "guest", "Guest", []byte("ls\r"), true); err != nil || b.got.String() != "ls\r" {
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
	if err := m.typed(s, "owner", "Owner", []byte("rm -rf x\r"), false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.got.String(), "\r") || !strings.HasSuffix(b.got.String(), "\x03") {
		t.Fatalf("a denied line never reaches Enter: %q", b.got.String())
	}
	if !bytes.Contains(s.scroll, []byte("command policy refused")) {
		t.Fatalf("the session says so: %q", s.scroll)
	}
}

// policySession is a session with a command policy and a log of what it
// reported.
func policySession(t *testing.T, rules ...CommandRule) (*Module, *session, *fakeBackend, *commandLog) {
	t.Helper()
	m := &Module{}
	s, b := sharedSession(m, "owner")
	log := &commandLog{}
	s.commands, s.rec = rules, log
	return m, s, b, log
}

func TestCommandPolicyJudgesEchoedLines(t *testing.T) {
	m, s, b, log := policySession(t, rule(`^shutdown\b`, CommandDeny, 0), rule(`^reboot`, CommandAlert, 0))
	// Typed with a typo fixed by backspace, an arrow key in between.
	for _, k := range []string{"shutx", "\x7f", "down ", "-h now", "\r"} {
		if err := m.typed(s, "owner", "Owner", []byte(k), false); err != nil {
			t.Fatal(err)
		}
	}
	got := b.take()
	if !strings.HasSuffix(got, "\x03") || strings.Contains(got, "\r") {
		t.Fatalf("the Enter of a denied line becomes Ctrl+C: %q", got)
	}
	if l := log.got(); len(l) != 1 || l[0] != "deny:shutdown -h now" {
		t.Fatalf("reported %q", l)
	}
	// Pasted with its Enter in one frame: the Enter waits for the echo.
	if err := m.typed(s, "owner", "Owner", []byte("reboot\r"), false); err != nil {
		t.Fatal(err)
	}
	if got := b.take(); got != "reboot\r" {
		t.Fatalf("an alert line goes through: %q", got)
	}
	if l := log.got(); len(l) != 2 || l[1] != "alert:reboot" {
		t.Fatalf("reported %q", l)
	}
	// Ctrl+U clears the line, so what follows is judged alone.
	_ = m.typed(s, "owner", "Owner", []byte("shutdown\x15ls\r"), false)
	if len(log.got()) != 2 {
		t.Fatalf("reported %q", log.got())
	}
	// A line longer than the bound is kept bounded.
	_ = m.typed(s, "owner", "Owner", []byte(strings.Repeat("a", 3*maxLine)), false)
	if len(s.lines["owner"].b) > maxLine || len(s.echo.line) > 2*maxLine {
		t.Fatalf("line grew to %d, echo to %d", len(s.lines["owner"].b), len(s.echo.line))
	}
}

// Passwords typed at a prompt that does not echo (sudo, ssh, database
// clients) are never judged, reported or refused, under any rule.
func TestCommandPolicyLeavesPasswordsAlone(t *testing.T) {
	prompts := map[string]string{
		"sudo":  "[sudo] password for ops: ",
		"ssh":   "ops@db.example.com's password: ",
		"psql":  "Password for user postgres: ",
		"mysql": "Enter password: ",
	}
	for name, prompt := range prompts {
		t.Run(name, func(t *testing.T) {
			m, s, b, log := policySession(t,
				rule(`^(ls|sudo systemctl status|ssh|psql|mysql)\b`, CommandAllow, 0),
				rule(`.`, CommandAlert, 1),
				rule(`Secret`, CommandDeny, 2))
			if err := m.typed(s, "owner", "Owner", []byte("sudo systemctl status nginx\r"), false); err != nil {
				t.Fatal(err)
			}
			b.take()
			// The program asks for a password and turns echo off.
			s.output([]byte(prompt))
			b.setEcho(false)
			for _, k := range []string{"Hunter2-", "Secret!", "\r"} {
				if err := m.typed(s, "owner", "Owner", []byte(k), false); err != nil {
					t.Fatal(err)
				}
			}
			if got := b.take(); got != "Hunter2-Secret!\r" {
				t.Fatalf("the password and its Enter reach the program untouched: %q", got)
			}
			for _, l := range log.got() {
				if strings.Contains(l, "Hunter2") || strings.Contains(l, "Secret") {
					t.Fatalf("the password was reported: %q", log.got())
				}
			}
			if bytes.Contains(s.scroll, []byte("refused")) {
				t.Fatal("a password is never refused")
			}
			// Pasted with its Enter, too.
			_ = m.typed(s, "owner", "Owner", []byte("Hunter2-Secret!\r"), false)
			if got := b.take(); got != "Hunter2-Secret!\r" || len(log.got()) != 1 {
				t.Fatalf("pasted password: %q, reported %q", got, log.got())
			}
		})
	}
}

// Text sent as one command is judged line by line; a deny on any line wins.
func TestCheckCommandEachLine(t *testing.T) {
	rules := []CommandRule{rule(`^rm\b`, CommandDeny, 0), rule(`^sudo\b`, CommandAlert, 0)}
	if a, _ := CheckCommand(rules, "true\nrm -rf /tmp/x"); a != CommandDeny {
		t.Fatalf("a deny on the second line: %q", a)
	}
	if a, _ := CheckCommand(rules, "sudo ls\r\nrm x"); a != CommandDeny {
		t.Fatalf("deny wins over alert: %q", a)
	}
	if a, _ := CheckCommand(rules, "ls\nsudo ls"); a != CommandAlert {
		t.Fatalf("an alert on any line: %q", a)
	}
	allow := []CommandRule{rule(`^ls\b`, CommandAllow, 0)}
	if a, _ := CheckCommand(allow, "ls\ncat /etc/shadow"); a != CommandDeny {
		t.Fatalf("every line must be allowed: %q", a)
	}
}

// A typist's keys stop at once when typing is taken back, are refused
// through attach (only the watch socket, which Remote Access checks,
// carries a typist's keys), and only the owner's window resizes.
func TestTypingRightPerFrame(t *testing.T) {
	m := &Module{}
	s, b := sharedSession(m, "owner")
	if err := m.Invite("t1", "owner", Typist{ID: "guest", Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	if err := m.typed(s, "guest", "Guest", []byte("ls\r"), true); err != nil || b.take() != "ls\r" {
		t.Fatal("an invited typist types through the watch socket")
	}
	if err := m.typed(s, "guest", "Guest", []byte("ls\r"), false); err == nil || b.take() != "" {
		t.Fatal("a typist (an administrator too) does not type through attach")
	}
	if err := m.typed(s, "admin", "Admin", []byte("ls\r"), false); err == nil || b.take() != "" {
		t.Fatal("an administrator who was not invited does not type")
	}
	_ = m.Uninvite("t1", "owner", "guest")
	if err := m.typed(s, "guest", "Guest", []byte("ls\r"), true); err == nil || b.take() != "" {
		t.Fatal("typing taken back stops at once")
	}
	s.mu.Lock()
	owner, guest, admin := s.mayResize("owner"), s.mayResize("guest"), s.mayResize("admin")
	s.mu.Unlock()
	if !owner || guest || admin {
		t.Fatalf("resize: owner %v, guest %v, admin %v", owner, guest, admin)
	}
	// A terminal that needs no consent stays shared among administrators.
	s.info.ConnectionID, s.info.Recorded = "", false
	if err := m.typed(s, "admin", "Admin", []byte("ls\r"), false); err != nil {
		t.Fatal(err)
	}
}

func TestEchoLine(t *testing.T) {
	var e echoLine
	l := &lineBuf{}
	l.take([]byte("git status"), e.printed)
	// A shell redraws the line: prompt, text, erase, cursor moves.
	e.write([]byte("ops@edge:~$ git sta\x1b[K\rops@edge:~$ git status"))
	if !e.echoed(l) {
		t.Fatalf("echoed line %q", string(e.line))
	}
	var p echoLine
	p.write([]byte("[sudo] password for ops: "))
	pw := &lineBuf{}
	pw.take([]byte("ops: "), p.printed)
	if p.echoed(pw) {
		t.Fatal("text the prompt already showed is not an echo of the line")
	}
	// Split UTF-8 and long output stay bounded.
	var u echoLine
	u.write([]byte{0xc3})
	u.write([]byte{0xa9})
	if string(u.line) != "é" {
		t.Fatalf("utf-8 %q", string(u.line))
	}
	u.write(bytes.Repeat([]byte("x"), 10*maxLine))
	if len(u.line) > 2*maxLine {
		t.Fatalf("line grew to %d", len(u.line))
	}
}
