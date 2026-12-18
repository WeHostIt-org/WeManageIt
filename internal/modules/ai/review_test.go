package ai

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// Tests for the AI2 security review: each fails without its fix.

// Item 1: the approver sees every argument, invisible and bidirectional
// characters made visible; what was shown is hashed and checked; a request
// too large to show is refused with the limit named.
func TestDescriptionShowsEverything(t *testing.T) {
	p := platform.AIPrincipal{Client: "Editor‮", Tier: "propose"}
	args := map[string]any{"rule": map[string]any{"annotations": strings.Repeat("benign ", 700), "receiver": "hidden​webhook"}, "note": "```\nclosed?"}
	in := RequestInput{Kind: "propose", Tool: "wmi_observe_propose_alert_rule", Title: "Draft", Summary: "Fine⁦", Arguments: args}
	desc, err := describe(p, "someone", in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hidden[U+200B]webhook", "Editor[U+202E]", "Fine[U+2066]", "benign benign"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("the description lacks %q", want)
		}
	}
	if strings.ContainsAny(desc, "‮​⁦") {
		t.Fatal("an invisible character reached the approver")
	}
	// A backtick run in the arguments cannot close the code block.
	if !strings.Contains(desc, "````json") {
		t.Fatal("the fence is not longer than the arguments' backticks")
	}
	shown := digestText(desc)
	if !ShownMatches(desc, shown, args) {
		t.Fatal("the shown description does not match itself")
	}
	if ShownMatches(desc+" ", shown, args) || ShownMatches(desc, "", args) {
		t.Fatal("a changed description matched")
	}
	changed := map[string]any{"rule": map[string]any{"annotations": strings.Repeat("benign ", 700), "receiver": "other"}, "note": "```\nclosed?"}
	if ShownMatches(desc, shown, changed) {
		t.Fatal("other arguments matched what was shown")
	}
	big := RequestInput{Kind: "act", Tool: "x", Arguments: map[string]any{"a": strings.Repeat("x", MaxShown)}}
	if _, err := describe(p, "someone", big); err == nil || !strings.Contains(err.Error(), fmt.Sprint(MaxShown)) {
		t.Fatalf("a request too large to show: %v", err)
	}
}

// Item 5: the limiter drops idle buckets and never grows past its bound.
func TestLimiterBounded(t *testing.T) {
	var l limiter
	now := time.Now()
	for i := range maxBuckets + 500 {
		l.allow(fmt.Sprint("k", i), 60, now.Add(time.Duration(i)*time.Microsecond))
	}
	if n := l.size(); n > maxBuckets {
		t.Fatalf("%d buckets", n)
	}
	// Idle a minute, a bucket is full again and goes.
	l.allow("fresh", 60, now.Add(2*time.Minute))
	if n := l.size(); n != 1 {
		t.Fatalf("idle buckets kept: %d", n)
	}
	// A busy bucket is kept and still limits.
	for range 3 {
		l.allow("busy", 3, now.Add(2*time.Minute))
	}
	if l.allow("busy", 3, now.Add(2*time.Minute)) {
		t.Fatal("over the rate")
	}
}

// Item 13: a registered client's name says the client chose it.
func TestClientLabel(t *testing.T) {
	if got := ClientLabel("Trusted Corp", "registered"); got != "Trusted Corp (name chosen by the client)" {
		t.Fatal(got)
	}
	if got := ClientLabel("client.example.com", "metadata"); got != "client.example.com" {
		t.Fatal(got)
	}
}
