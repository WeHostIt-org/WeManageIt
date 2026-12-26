package iac

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
)

func policyDiff() Diff {
	return Diff{Summary: Summary{Add: 1, Destroy: 1}, Changes: []ResourceChange{
		{Address: "fake_database.main", Type: "fake_database", Action: "create", After: map[string]any{"password": SensitiveValue, "region": "eu"}},
		{Address: "fake_network.edge", Type: "fake_network", Action: "delete"},
	}}
}

func policyLoaded() loaded {
	var l loaded
	l.Project.ID, l.Project.Name, l.Project.Path, l.Tool = "p1", "network", "network", "tofu"
	l.Environment.ID, l.Environment.Name = "e1", "production"
	l.Run.ID, l.Run.Trigger = "r1", "manual"
	return l
}

func TestRegoPolicy(t *testing.T) {
	// A busy machine takes longer than Core's two seconds; the slow policy
	// below sets its own limit.
	defer SetPolicyTimeout(maxPolicyTimeout)()
	ctx := context.Background()
	input, complete := policyInput(policyLoaded(), policyDiff(), &CostEstimate{Currency: "USD", Monthly: "142.50", Diff: "42.50"})
	if !complete {
		t.Fatal("a whole plan is incomplete")
	}
	src := `package wmi

deny contains msg if {
	some c in input.changes
	c.action == "delete"
	input.environment.name == "production"
	msg := sprintf("%s is destroyed in production", [c.address])
}

warn contains msg if {
	to_number(input.cost.diff) > 10
	msg := "The plan adds more than 10 a month"
}
`
	deny, warn, err := evalRego(ctx, "t.rego", src, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(deny) != 1 || deny[0] != "fake_network.edge is destroyed in production" || len(warn) != 1 {
		t.Fatalf("deny %q warn %q", deny, warn)
	}
	// A policy sees masked values only.
	leak := `package wmi
deny contains v if { some c in input.changes; v := c.after.password }`
	if deny, _, err = evalRego(ctx, "t.rego", leak, input); err != nil || len(deny) != 1 || deny[0] != SensitiveValue {
		t.Fatalf("masked %q %v", deny, err)
	}

	// The evaluator refuses the network and its runtime (print calls are
	// dropped, as print statements are not enabled), other
	// packages and oversized policies.
	for name, bad := range map[string]string{
		"http":    `package wmi` + "\n" + `deny contains x if { r := http.send({"method": "get", "url": "https://example.com"}); x := r.body }`,
		"runtime": `package wmi` + "\n" + `deny contains x if { x := opa.runtime().env.HOME }`,
		"dns":     `package wmi` + "\n" + `deny contains x if { x := net.lookup_ip_addr("example.com") }`,
		"package": `package other` + "\n" + `deny contains "x"`,
		"syntax":  `package wmi` + "\n" + `deny contains`,
		"size":    `package wmi` + "\n#" + strings.Repeat("x", maxPolicyBytes),
	} {
		if err := checkRego("t.rego", bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// A policy that runs too long is stopped.
	slow := `package wmi
deny contains "slow" if {
	every x in numbers.range(1, 4000) {
		every y in numbers.range(1, 4000) {
			x + y > 0
		}
	}
}`
	defer SetPolicyTimeout(20 * time.Millisecond)()
	start := time.Now()
	if _, _, err = evalRego(ctx, "t.rego", slow, input); err == nil || !strings.Contains(err.Error(), "longer than 20ms") || time.Since(start) > policyStart+10*time.Second {
		t.Fatalf("slow policy: %v after %s", err, time.Since(start))
	}
}

// TestPolicyStopped: a check that gave no verdict says which limit it met,
// and one that met none is not blamed on the policy.
func TestPolicyStopped(t *testing.T) {
	failed := errors.New("exit status 2")
	for _, c := range []struct {
		err          error
		stderr, want string
	}{
		{failed, "runtime: out of memory: cannot allocate 67108864-byte block (503316480 in use)\nfatal error: out of memory\n", "more than 512 MB of memory"},
		{failed, "runtime: VirtualAlloc of 8388608 bytes failed with errno=1455\nfatal error: out of memory\n", "more than 512 MB of memory"},
		{failed, "fatal error: runtime: cannot allocate memory\n", "more than 512 MB of memory"},
		{errors.New("exit status 66"), "==23777==ERROR: ThreadSanitizer failed to allocate 0x8000000 (134217728) bytes at address 218040000000 (errno: 12)\n", "more than 512 MB of memory"},
		{failed, "runtime: epollcreate failed with 24\nfatal error: runtime: netpollinit failed\n", "its evaluator failed"},
		{errors.New("signal: killed"), "", "short of memory"},
		{nil, "", "its evaluator failed"},
	} {
		if got := stoppedError(c.err, c.stderr).Error(); !strings.Contains(got, c.want) {
			t.Errorf("%q: %q, want %q", c.stderr, got, c.want)
		}
	}
	for out, want := range map[string]bool{"": false, "{\"started\":true}\n": false, "{\"started\":true}\n{\"limited\":true}\n": true, "{\"error\":\"x\"}\n": true, "{\"started\":true}\n{\"den": false} {
		if _, ok := readVerdict([]byte(out)); ok != want {
			t.Errorf("%q: %v", out, ok)
		}
	}

	// What a child writes comes through io.Copy: its first line still ends
	// the time it has to start, and what Core keeps is bounded.
	calls := 0
	out := &childOutput{capped: capped{max: 5}, started: func() { calls++ }}
	if _, err := io.Copy(out, struct{ io.Reader }{strings.NewReader("0123456789\n0123456789\n")}); err != nil || calls != 1 || out.String() != "01234" {
		t.Errorf("started %d times, kept %q, %v", calls, out.String(), err)
	}

	// A host too busy to start the evaluator is not a slow policy.
	old := policyStart
	defer func() { policyStart = old }()
	policyStart = time.Nanosecond
	if err := checkRego("t.rego", "package wmi\n"); err == nil || !strings.Contains(err.Error(), "did not start within 1ns") {
		t.Errorf("a late start: %v", err)
	}
	policyStart = maxPolicyTimeout
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 5 {
		if _, _, err := evalRego(ctx, "t.rego", "package wmi\n", nil); err == nil || !strings.Contains(err.Error(), "the run ended") {
			t.Errorf("an ended run: %v", err)
		}
	}
}

// TestPolicyLimit: Core gives a policy two seconds, and a child takes no
// limit past the longest one.
func TestPolicyLimit(t *testing.T) {
	if policyTimeout != 2*time.Second {
		t.Fatalf("the limit is %s", policyTimeout)
	}
	for millis, want := range map[int64]time.Duration{0: 2 * time.Second, -1: 2 * time.Second, 20: 20 * time.Millisecond, 2000: 2 * time.Second, 30_000: 30 * time.Second, 1 << 62: 30 * time.Second} {
		if got := childLimit(millis); got != want {
			t.Errorf("%d: %s, not %s", millis, got, want)
		}
	}
	restore := SetPolicyTimeout(time.Hour)
	if policyTimeout != maxPolicyTimeout {
		t.Errorf("raised to %s", policyTimeout)
	}
	if restore(); policyTimeout != 2*time.Second {
		t.Errorf("put back to %s", policyTimeout)
	}
}

func TestPolicyVerdicts(t *testing.T) {
	for _, c := range []struct {
		deny, warn []string
		err        error
		enforced   bool
		want       string
	}{
		{nil, nil, nil, true, "pass"},
		{[]string{"x"}, nil, nil, true, "fail"},
		{[]string{"x"}, nil, nil, false, "warn"},
		{nil, []string{"y"}, nil, true, "warn"},
		{nil, nil, context.DeadlineExceeded, true, "error"},
	} {
		if got, _ := verdict(c.deny, c.warn, c.err, c.enforced); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
	many := make([]any, 50)
	for i := range many {
		many[i] = map[string]any{"msg": "m"}
	}
	if got := messages(many); len(got) != maxPolicyMessages+1 {
		t.Fatalf("messages %d", len(got))
	}
}

func TestRepoPolicies(t *testing.T) {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	add := func(name, body string) {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
		tw.Write([]byte(body))
	}
	add("work/network/policy/tags.rego", "package wmi\n")
	add("work/network/policy/tags_test.rego", "package wmi\n")
	add("work/network/policy/sub/deep.rego", "package wmi\n")
	add("work/network/policy/readme.md", "x")
	add("work/other/policy/x.rego", "package wmi\n")
	tw.Close()
	path := filepath.Join(t.TempDir(), "src.tar")
	os.WriteFile(path, b.Bytes(), 0o600)
	got, err := repoPolicies(path, "network")
	if err != nil || len(got) != 1 || got["tags.rego"] == "" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestParseCost(t *testing.T) {
	e, err := parseCost([]byte(iactest.FakeCost))
	if err != nil {
		t.Fatal(err)
	}
	if e.Monthly != "142.50" || e.Past != "100.00" || e.Diff != "42.50" || e.Currency != "USD" || e.Unsupported != 1 {
		t.Fatalf("%+v", e)
	}
	if len(e.Resources) != 2 || e.Resources[0].Name != "fake_database.main" {
		t.Fatalf("resources %+v", e.Resources)
	}
	for _, bad := range []string{"", "nope", `{"currency":"USD"}`} {
		if _, err := parseCost([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if s := "1e400"; money(&s) != "0" {
		t.Fatal("an out-of-range amount was kept")
	}
}

func TestDriftOf(t *testing.T) {
	d := policyDiff()
	d.Changes = append(d.Changes, ResourceChange{Address: "fake_thing.same", Action: "no-op"})
	res, sig, n := driftOf(d)
	if n != 2 || len(res) != 2 || res[0] != "create fake_database.main" {
		t.Fatalf("%v %d", res, n)
	}
	d.Changes[0], d.Changes[1] = d.Changes[1], d.Changes[0]
	if _, sig2, _ := driftOf(d); sig2 != sig {
		t.Fatal("the signature depends on order")
	}
	a := Diff{Tasks: []TaskGroup{{Task: "Install nginx", Status: "changed", Hosts: []string{"web1"}}, {Task: "Ping", Status: "ok", Hosts: []string{"web1"}}}}
	if res, _, n := driftOf(a); n != 1 || res[0] != "change Install nginx on web1" {
		t.Fatalf("ansible %v", res)
	}
	var l loaded
	l.Run.Trigger, l.Run.Kind = "schedule", "plan"
	if !driftRun(l) {
		t.Fatal("a scheduled plan is a drift check")
	}
	l.Tool, l.Run.HostAccess = "ansible", "none"
	if driftRun(l) {
		t.Fatal("a check that reached no host is not a drift check")
	}
	l.Run.HostAccess = "check_login"
	if !driftRun(l) {
		t.Fatal("a scheduled check on the hosts is a drift check")
	}
	l.Run.Untrusted = true
	if driftRun(l) {
		t.Fatal("an untrusted run is not a drift check")
	}
}
