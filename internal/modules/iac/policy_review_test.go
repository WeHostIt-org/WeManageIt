package iac

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/ast"

	"wemanageit/internal/platform"
)

// Regression: json.match_schema and json.verify_schema resolved file://
// references on Core's disk. Only allowed builtins compile now, when a
// policy is saved and when it is evaluated.
func TestPolicyBuiltinsAllowList(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "secret.json")
	if err := os.WriteFile(f, []byte(`{"type":"object","required":["hunter2-secret-key"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	u := "file:///" + strings.ReplaceAll(f, `\`, "/")
	for name, src := range map[string]string{
		"match_schema":  `deny contains msg if { r := json.match_schema({}, {"$ref": "` + u + `"}); msg := sprintf("%v", [r]) }`,
		"verify_schema": `deny contains msg if { r := json.verify_schema({"$ref": "` + u + `"}); msg := sprintf("%v", [r]) }`,
		"http":          `deny contains x if { r := http.send({"method": "get", "url": "https://example.com"}); x := r.body }`,
		"runtime":       `deny contains x if { x := opa.runtime().env.HOME }`,
		"dns":           `deny contains x if { x := net.lookup_ip_addr("example.com") }`,
		"jwt":           `deny contains x if { [_, x, _] := io.jwt.decode_verify("a.b.c", {"cert": "x"}) }`,
		"crypto":        `deny contains x if { x := crypto.x509.parse_certificates("x") }`,
	} {
		src = "package wmi\n" + src
		if err := checkRego("t.rego", src); err == nil {
			t.Errorf("%s: saved", name)
		}
		deny, _, err := evalRego(context.Background(), "repo-x.rego", src, map[string]any{})
		if err == nil || strings.Contains(strings.Join(deny, " ")+err.Error(), "hunter2") {
			t.Errorf("%s: evaluated: %q %v", name, deny, err)
		}
	}
	// Every allowed name is a builtin of this version.
	known := map[string]bool{}
	for _, b := range ast.CapabilitiesForThisVersion().Builtins {
		known[b.Name] = true
	}
	for n := range allowedBuiltins {
		if !known[n] {
			t.Errorf("allowed builtin %s does not exist", n)
		}
	}
}

// Regression: an evaluation's memory was not bounded. It runs in a child
// process with a memory limit: a policy that builds a huge value fails, and
// Core goes on.
func TestPolicyMemoryBounded(t *testing.T) {
	// Memory stops it, not the time: copies of a megabyte reach the limit
	// in moments on a busy machine too. (Only the first is formatted, which
	// is slow under the race detector.)
	defer SetPolicyTimeout(maxPolicyTimeout)()
	src := `package wmi
deny contains "big" if {
	pad := sprintf("%01000000d", [0])
	xs := [concat("-", [pad, sprintf("%d", [x])]) | some x in numbers.range(1, 100000)]
	count(xs) > 0
}`
	start := time.Now()
	deny, _, err := evalRego(context.Background(), "t.rego", src, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "of memory") {
		t.Fatalf("a policy took unbounded memory: %q %v", deny, err)
	}
	if time.Since(start) > policyTimeout+policyStart+5*time.Second {
		t.Fatalf("the evaluation was not stopped in time: %s", time.Since(start))
	}
	// Core is still here and evaluates the next one.
	if deny, _, err := evalRego(context.Background(), "t.rego", "package wmi\ndeny contains \"ok\"", map[string]any{}); err != nil || len(deny) != 1 {
		t.Fatalf("after: %q %v", deny, err)
	}
}

// Regression: policies saw at most 1000 changes, and a plan with more
// passed them. They now get every masked change, values that had to be
// cut are named, and a plan too large to give in full fails enforced
// policies.
func TestPolicyInputComplete(t *testing.T) {
	defer SetPolicyTimeout(maxPolicyTimeout)()
	changes := []map[string]any{}
	for i := range maxChanges + 5 {
		changes = append(changes, map[string]any{"address": "fake_thing.n" + itoa(i), "mode": "managed", "type": "fake_thing", "name": "n",
			"change": map[string]any{"actions": []string{"create"}, "after": map[string]any{"i": i}}})
	}
	big := strings.Repeat("y", maxValue*5)
	changes = append(changes, map[string]any{"address": "fake_thing.big", "mode": "managed", "type": "fake_thing", "name": "big",
		"change": map[string]any{"actions": []string{"create"}, "after": map[string]any{"data": big}}},
		map[string]any{"address": "fake_thing.secret", "mode": "managed", "type": "fake_thing", "name": "secret",
			"change": map[string]any{"actions": []string{"create"}, "after": map[string]any{"note": "has s3cr3t-value", "ok": "x"}}})
	raw, _ := json.Marshal(map[string]any{"resource_changes": changes})
	d, err := parsePlan(raw, []string{"s3cr3t-value"})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || len(d.Changes) != maxChanges {
		t.Fatalf("kept %d truncated %v", len(d.Changes), d.Truncated)
	}
	input, complete := policyInput(policyLoaded(), d, nil)
	if !complete || input["truncated"] != false {
		t.Fatalf("complete %v", complete)
	}
	all := input["changes"].([]ResourceChange)
	if len(all) != maxChanges+7 {
		t.Fatalf("policies see %d changes", len(all))
	}
	cut := map[string][]string{}
	for _, c := range all {
		if len(c.Cut) > 0 {
			cut[c.Address] = c.Cut
		}
	}
	if strings.Join(cut["fake_thing.big"], ",") != "after" || strings.Join(cut["fake_thing.secret"], ",") != "after.note" || input["valuesCut"] != 2 {
		t.Fatalf("cut %v %v", cut, input["valuesCut"])
	}
	// The last change is seen even past the kept ones.
	src := `package wmi
deny contains c.address if { some c in input.changes; c.address == "fake_thing.secret" }`
	deny, _, err := evalRego(context.Background(), "t.rego", src, input)
	if err != nil || len(deny) != 1 {
		t.Fatalf("deny %q %v", deny, err)
	}

	// A diff read back from storage, cut at maxChanges, is incomplete: an
	// enforced policy fails without being evaluated.
	stored := Diff{Changes: d.Changes, Truncated: true}
	if _, complete := policyInput(policyLoaded(), stored, nil); complete {
		t.Fatal("a truncated diff is complete")
	}
	_, _, err = evalComplete(context.Background(), false, "t.rego", "package wmi\n", nil)
	if !errors.Is(err, errIncomplete) {
		t.Fatalf("incomplete: %v", err)
	}
	if outcome, _ := verdict(nil, nil, err, true); outcome != "error" {
		t.Fatalf("enforced on an incomplete plan: %s", outcome)
	}
	// A plan whose changes are over the input limit is incomplete too.
	if over := (Diff{allCut: true}); func() bool { _, c := policyInput(policyLoaded(), over, nil); return c }() {
		t.Fatal("a cut plan is complete")
	}
}

// Regression: Try Policy had no rate limit.
func TestTryPolicyRateLimit(t *testing.T) {
	now := time.Now()
	for i := range tryPerMinute {
		if !tryAllowed("u-rate", now.Add(time.Duration(i)*time.Second)) {
			t.Fatalf("try %d refused", i)
		}
	}
	if tryAllowed("u-rate", now.Add(20*time.Second)) {
		t.Fatal("over the limit")
	}
	if !tryAllowed("u-other", now) {
		t.Fatal("another person is limited")
	}
	if !tryAllowed("u-rate", now.Add(70*time.Second)) {
		t.Fatal("still limited a minute later")
	}
}

// Regression: AI clients could save and remove policies, revoke waivers
// and try policies. Each is a person's, and Try Policy an administrator's.
func TestPolicyRoutesRefuseAI(t *testing.T) {
	m := &Module{}
	admin := platform.User{ID: "u-admin", Username: "admin", Role: "admin"}
	for _, c := range []struct {
		name string
		h    http.HandlerFunc
	}{{"save", m.savePolicy}, {"remove", m.removePolicy}, {"revoke", m.revokeWaiver}, {"try", m.testPolicy}, {"waive", m.createWaiver}} {
		r := httptest.NewRequest("POST", "/api/iac/policies", strings.NewReader(`{}`))
		r.SetPathValue("id", "7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6e")
		ctx := platform.WithAIPrincipal(platform.WithUser(r.Context(), admin), platform.AIPrincipal{Kind: "key", ID: "k1", UserID: admin.ID, Tier: "act"})
		w := httptest.NewRecorder()
		c.h(w, r.WithContext(ctx))
		if w.Code != 403 || !strings.Contains(w.Body.String(), "AI clients") {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
	}
}
