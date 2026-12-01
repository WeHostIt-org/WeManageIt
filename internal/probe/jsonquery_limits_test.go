//go:build !probe_lean

package probe

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dlclark/regexp2/v2"
)

func TestJSONataStringCaps(t *testing.T) {
	// Compile JSONata outside the timings below.
	_, _, _ = evalJSONata(context.Background(), "1", []byte(`{}`))
	for expr, timed := range map[string]bool{
		`$pad("x", 100000000)`:  true,
		`$pad("x", -100000000)`: true,
		// The parts are real strings built before the join is refused, so
		// how long this one takes depends on the machine.
		`$join($map([1..3], function($v){ $pad("x", 500000) }), "")`: false,
	} {
		start := time.Now()
		_, _, err := evalJSONata(context.Background(), expr, []byte(`{}`))
		if err == nil || !strings.Contains(err.Error(), "would make a string longer") {
			t.Errorf("%s: got %v, want a length error", expr, err)
		}
		// A pad's cap is checked before the string is built, so the error
		// comes back long before the deadline however slow the machine.
		if d := time.Since(start); timed && d > jsonataTimeout/2 {
			t.Errorf("%s: took %s", expr, d)
		}
	}
	for expr, want := range map[string]string{
		`$pad("x", 4)`:               "x   ",
		`$pad("x", -4, "#")`:         "###x",
		`$pad("x", -6, "ab")`:        "ababax",
		`$formatNumber(1, "000000")`: "000001",
		`$join(["a","b","c"], "-")`:  "a-b-c",
		`$join(["a","","b"], "-")`:   "a--b",
		`$join(["",""], "-")`:        "-",
		`$join(items)`:               "ab",
	} {
		got, _, err := evalJSONata(context.Background(), expr, []byte(`{"items":["a","b"]}`))
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", expr, got, err, want)
		}
	}
}

func TestJSONataInputCap(t *testing.T) {
	body := []byte(`"` + strings.Repeat("x", jsonataMaxInput) + `"`)
	if _, _, err := evalJSONata(context.Background(), "$", body); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("got %v, want an input size error", err)
	}
	if _, _, err := evalJSONata(context.Background(), strings.Repeat(" ", jsonataMaxExpr+1)+"$", []byte(`{}`)); err == nil {
		t.Fatal("long expression accepted")
	}
}

// TestJSONataBacktracking checks a catastrophic regular expression over a
// response returns in about the timeout, and its goroutine then ends on its
// own because regexp2 matches are bounded too.
func TestJSONataBacktracking(t *testing.T) {
	if regexp2.DefaultMatchTimeout > jsonataTimeout {
		t.Fatalf("regexp2.DefaultMatchTimeout = %s", regexp2.DefaultMatchTimeout)
	}
	body := []byte(`{"s":"` + strings.Repeat("a", 40) + `!"}`)
	start := time.Now()
	_, _, _ = evalJSONata(context.Background(), `$contains(s, /^(?=a)(a+)+$/)`, body)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s, want about %s", d, jsonataTimeout)
	}
	deadline := time.Now().Add(10 * time.Second)
	for jsonataStuck.Load() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d abandoned evaluations still running", jsonataStuck.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestJSONataStuckLimit(t *testing.T) {
	jsonataStuck.Add(jsonataMaxStuck)
	defer jsonataStuck.Add(-jsonataMaxStuck)
	if _, _, err := evalJSONata(context.Background(), "1", []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("got %v, want a refusal", err)
	}
}
