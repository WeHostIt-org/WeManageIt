package flows

import (
	"strings"
	"testing"
	"time"

	"github.com/dlclark/regexp2/v2"
)

func TestEvaluateStringCaps(t *testing.T) {
	for _, expr := range []string{
		`"ab".repeat(1e8)`,
		`"x".padStart(1e9)`,
		`"x".padEnd(1e9, "yz")`,
		`new Array(1e8).join("x")`,
		`Array.prototype.join.call({length: 1e9})`,
		`(() => { const a = "x".repeat(1 << 19); return [a, a, a].join("") })()`,
		`"x".repeat(1 << 19).concat("x".repeat(1 << 19), "y")`,
	} {
		start := time.Now()
		if _, err := evaluate(expr, nil); err == nil || !strings.Contains(err.Error(), "would make a string longer") {
			t.Errorf("%s: got %v, want a length error", expr, err)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s: took %s", expr, d)
		}
	}
	for expr, want := range map[string]any{
		`"ab".repeat(3)`:              "ababab",
		`"7".padStart(3, "0")`:        "007",
		`"7".padEnd(3)`:               "7  ",
		`[1, null, [2, 3]].join("-")`: "1--2,3",
		`String([1, [2]])`:            "1,2",
		`(() => { const a = [1]; a.push(a); return a.join() })()`: "1,",
		`"a".concat("b", 1)`: "ab1",
	} {
		if got, err := evaluate(expr, nil); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", expr, got, err, want)
		}
	}
}

// TestEvaluateBacktracking checks a catastrophic regular expression returns
// in about the timeout, and its goroutine then ends on its own because
// regexp2 matches are bounded too.
func TestEvaluateBacktracking(t *testing.T) {
	if regexp2.DefaultMatchTimeout > exprTimeout {
		t.Fatalf("regexp2.DefaultMatchTimeout = %s", regexp2.DefaultMatchTimeout)
	}
	start := time.Now()
	_, _ = evaluate(`/^(?=a)(a+)+$/.test("a".repeat(40) + "!")`, nil)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s, want about %s", d, exprTimeout)
	}
	deadline := time.Now().Add(10 * time.Second)
	for exprStuck.Load() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d abandoned evaluations still running", exprStuck.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestEvaluateStuckLimit(t *testing.T) {
	exprStuck.Add(exprMaxStuck)
	defer exprStuck.Add(-exprMaxStuck)
	if _, err := evaluate("1", nil); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("got %v, want a refusal", err)
	}
}
