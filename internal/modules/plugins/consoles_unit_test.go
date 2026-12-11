package plugins

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// TestConsoleLinesHostile feeds output a hostile service could send and
// checks only plain text is left: no escape or control character, no
// string sequence payload (a clipboard write, a hyperlink, DCS), no 8-bit
// C1 control, no direction or invisible character, valid UTF-8, and lines
// within the cut.
func TestConsoleLinesHostile(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m":                                 "red",
		"a\x1b]52;c;ZXZpbA==\x07b":                           "ab", // OSC 52 clipboard write
		"a\x1b]8;;https://evil.test\x1b\\link\x1b]8;;\x1b\\": "alink",
		"a\x1bPq#0;2;0;0;0#0~~\x1b\\b":                       "ab", // DCS (sixel)
		"a\x1b_payload\x1b\\b":                               "ab", // APC
		"a\x1b^privacy\x1b\\b":                               "ab", // PM
		"a\x1bXstart\x1b\\b":                                 "ab", // SOS
		"a\u009b31mred":                                      "ared",
		"a\u009d0;title\u009cb":                              "ab",
		"a\u0090q\u009cb":                                    "ab",
		"x\x1b]0;cut off at the end":                         "x",
		"over\xc0\xaflong":                                   "over�long",
		"bad\xff":                                            "bad�",
		"a\u202eb\u2066c\u200bd\ufeffe\u00adf\U000E0041g":    "abcdefg",
		"one\u2028two\u2029three":                            "onetwothree",
		"tab\there":                                          "tab here",
		"progress 10%\rprogress 99%":                         "progress 99%",
	} {
		got := strings.Join(consoleLines(in), "|")
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("é", consoleLineRunes+10) + "\x1b[0m"
	l := consoleLines(long)
	if len(l) != 1 || utf8.RuneCountInString(l[0]) != consoleLineRunes+1 || !utf8.ValidString(l[0]) {
		t.Fatalf("cut: %d runes", utf8.RuneCountInString(l[0]))
	}
	// Nothing that is a control or invisible survives any input.
	for _, in := range []string{"\x1b", "\x1b[", "\x1b]", "\u009b", "\u0085x", "\x00\x01\x7f", "\x1b\x1b[1;2", "\xe2\x80"} {
		for _, line := range consoleLines("a" + in + "b") {
			if strings.ContainsAny(line, "\x1b\x00\x7f") || strings.ContainsFunc(line, func(r rune) bool { return r < 0x20 || (r >= 0x7f && r <= 0x9f) || invisible(r) }) {
				t.Errorf("%q left %q", in, line)
			}
		}
	}
	if s := cleanStatus(strings.Repeat("é", 100)); utf8.RuneCountInString(s) != 60 || !utf8.ValidString(s) {
		t.Fatalf("status cut: %q", s)
	}
	if r := platform.CloseReason(strings.Repeat("é", 100)); !utf8.ValidString(r) || len(r) > 120 {
		t.Fatalf("close reason: %q", r)
	}
}

// TestConsoleLimits: a person cannot pile up tickets or open consoles
// without end, nor can one plugin or all of them together, and each
// release gives exactly one place back.
func TestConsoleLimits(t *testing.T) {
	ann, bob := platform.ID(), platform.ID()
	defer consoleTickets.Range(func(k, v any) bool {
		if u := v.(consoleTicket).user; u == ann || u == bob {
			consoleTickets.Delete(k)
		}
		return true
	})
	exp := time.Now().Add(time.Minute)
	for i := 0; i < consoleTicketsPerUser; i++ {
		if err := storeTicket(platform.ID(), consoleTicket{user: ann, expires: exp}); err != nil {
			t.Fatal(err)
		}
	}
	if err := storeTicket(platform.ID(), consoleTicket{user: ann, expires: exp}); err == nil {
		t.Fatal("a ninth waiting ticket was kept")
	}
	if err := storeTicket(platform.ID(), consoleTicket{user: bob, expires: exp}); err != nil {
		t.Fatalf("another person is not held up: %v", err)
	}
	// Expired tickets do not count.
	old := platform.ID()
	consoleTickets.Store(old, consoleTicket{user: bob, expires: time.Now().Add(-time.Second)})
	if err := storeTicket(platform.ID(), consoleTicket{user: bob, expires: exp}); err != nil {
		t.Fatal(err)
	}
	if _, ok := consoleTickets.Load(old); ok {
		t.Fatal("an expired ticket was kept")
	}

	var held []func()
	for i := 0; i < consolesPerUser; i++ {
		r, err := reserveConsole(ann, "p1")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, r)
	}
	if _, err := reserveConsole(ann, "p2"); err == nil {
		t.Fatal("a fifth console for one person")
	}
	held[0]()
	held[0]() // twice gives back one place only
	r, err := reserveConsole(ann, "p2")
	if err != nil {
		t.Fatal(err)
	}
	held = append(held[1:], r)
	if _, err := reserveConsole(ann, "p2"); err == nil {
		t.Fatal("a released place was given back twice")
	}
	for i := 0; i < consolesPerPlugin-consolesPerUser+1; i++ {
		r, err := reserveConsole(platform.ID(), "p1")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, r)
	}
	if _, err := reserveConsole(bob, "p1"); err == nil || !strings.Contains(err.Error(), "This plugin") {
		t.Fatalf("plugin limit: %v", err)
	}
	for _, r := range held {
		r()
	}
	consoleOpenMu.Lock()
	left := len(consoleOpen)
	consoleOpenMu.Unlock()
	if left != 0 {
		t.Fatalf("counts left: %d", left)
	}
}

// TestConsolePendingBound: while a slow browser holds up flushing, what
// waits for it stays within consolePending, and the rest is counted.
func TestConsolePendingBound(t *testing.T) {
	s := &consoleSession{}
	line := strings.Repeat("x", consoleLineRunes)
	for i := 0; i < 50; i++ {
		// Each second's worth of lines, as if a new second began.
		s.second = s.second.Add(-2e9)
		lines := make([]string, consoleLinesPerSec)
		for j := range lines {
			lines[j] = line
		}
		s.add(lines)
	}
	if s.pendingBytes > consolePending || s.dropped == 0 || len(s.pending)*len(line) > consolePending {
		t.Fatalf("pending %d bytes, %d lines, %d dropped", s.pendingBytes, len(s.pending), s.dropped)
	}
}
