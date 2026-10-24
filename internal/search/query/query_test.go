package query

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	cases := []struct{ in, want string }{
		{"nginx", "nginx"},
		{"type:container state:exited", "type:container state:exited"},
		{"tag:prod -type:stack (postgres OR mysql)", "tag:prod NOT type:stack (postgres OR mysql)"},
		{"a AND b", "a b"},
		{"a OR b c", "a OR (b c)"},
		{`"connection refused"`, `"connection refused"`},
		{`server:"web 01"`, `server:"web 01"`},
		{"ngin*", "ngin*"},
		{`/timeout after \d+s/`, `/timeout after \d+s/`},
		{"expires:<14d", "expires:<14d"},
		{"at:>=-24h", "at:>=-24h"},
		{"at:2026-10-20..2026-10-22", "at:[2026-10-20 TO 2026-10-22]"},
		{"port:[80 TO 443]", "port:[80 TO 443]"},
		{"NOT NOT a", "a"},
		{"in:audit actor:alice action:stack.*", "in:audit actor:alice action:stack.*"},
		{"web-01", "web-01"},
		{"a -b", "a NOT b"},
		{"10.0.0.5", "10.0.0.5"},
		{"Server:Web", "server:Web"},
	}
	for _, c := range cases {
		n, err := Parse(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got := String(n); got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		in string
		at int
	}{
		{`"open`, 0},
		{"(a b", 0},
		{"a )", 2},
		{"a OR", 2},
		{"AND a", 0},
		{"*nginx", 0},
		{"a*b*", 0},
		{"//", 0},
		{"port:[80 443]", 5},
		{"NOT", 0},
		{"x:", 0},
		{strings.Repeat("(", 7) + "a" + strings.Repeat(")", 7), 6},
	}
	for _, c := range cases {
		_, err := Parse(c.in)
		var e *Error
		if !errors.As(err, &e) {
			t.Errorf("%q: want an error, got %v", c.in, err)
			continue
		}
		if e.At != c.at {
			t.Errorf("%q: error %q at %d, want %d", c.in, e.Message, e.At, c.at)
		}
	}
	if _, err := Parse(strings.Repeat("a ", 33)); err == nil {
		t.Error("33 terms should be refused")
	}
	if _, err := Parse(strings.Repeat("a", MaxLength+1)); err == nil {
		t.Error("an overlong query should be refused")
	}
}

func TestEmpty(t *testing.T) {
	for _, s := range []string{"", "   "} {
		if n, err := Parse(s); n != nil || err != nil {
			t.Errorf("%q: %v %v", s, n, err)
		}
	}
}

func TestWithoutAndFields(t *testing.T) {
	n, _ := Parse("in:logs server:db level:error refused")
	if got := Fields(n, "in"); len(got) != 1 || got[0] != "logs" {
		t.Errorf("Fields: %v", got)
	}
	if got := String(Without(n, "in")); got != "server:db level:error refused" {
		t.Errorf("Without: %q", got)
	}
	if Without(&Term{Field: "in", Value: "x"}, "in") != nil {
		t.Error("Without should drop a lone term")
	}
}

func TestBounds(t *testing.T) {
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	check := func(q string, from, to time.Time) {
		t.Helper()
		n, err := Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		f, tt, err := Bounds(n.(*Term), now)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if !f.Equal(from) || !tt.Equal(to) {
			t.Errorf("%s: got %v..%v, want %v..%v", q, f, tt, from, to)
		}
	}
	check("at:>-24h", now.Add(-24*time.Hour), time.Time{})
	check("at:-1h", now.Add(-time.Hour), time.Time{})
	check("expires:<14d", time.Time{}, now.Add(14*24*time.Hour).Add(0))
	day := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	check("at:2026-10-20", day, day.Add(24*time.Hour-time.Microsecond))
	check("at:2026-10-20..now", day, now)
	n, _ := Parse("at:yesterday")
	if _, _, err := Bounds(n.(*Term), now); err == nil {
		t.Error("yesterday should be refused")
	}
}

// FuzzParse checks that the parser never panics and that what it prints
// parses back to the same tree.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"nginx", `a OR (b -c) "x y" f:/re\/x/ n:[1 TO 2] t:>-1h`, "x:y*", "((a))"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := Parse(s)
		if err != nil || n == nil {
			return
		}
		again, err := Parse(String(n))
		var e *Error
		if errors.As(err, &e) && (strings.HasPrefix(e.Message, "Queries nest") || len(String(n)) > MaxLength) {
			// Printing adds parentheses around AND inside OR.
			return
		}
		if err != nil {
			t.Fatalf("%q printed as %q, which does not parse: %v", s, String(n), err)
		}
		if String(again) != String(n) {
			t.Fatalf("%q: %q then %q", s, String(n), String(again))
		}
	})
}
