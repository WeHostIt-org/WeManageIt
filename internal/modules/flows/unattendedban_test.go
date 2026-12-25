package flows

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestMayAllowUnattended: only a person with a role of their own, who may
// ban, where a recent sign-in can be asked for.
func TestMayAllowUnattended(t *testing.T) {
	u := platform.User{ID: "u", Role: "admin"}
	can := true
	m := &Module{StepUp: func(http.ResponseWriter, *http.Request) bool { return true }, WMI: &WMI{MayBan: func(_ context.Context, id string) bool { return can && id == "u" }}}
	ctx := t.Context()
	if !m.mayAllowUnattended(ctx, u) || !m.mayAllowUnattended(platform.WithDelegation(ctx, platform.Delegation{Grant: "g", Role: "admin"}), u) {
		t.Fatal("an administrator may not")
	}
	for name, ctx := range map[string]context.Context{
		"delegated": platform.WithDelegation(ctx, platform.Delegation{Grant: "workspace:w:flows", Role: "operator"}),
		"raised":    platform.WithDelegation(ctx, platform.Delegation{Role: "operator"}),
		"a Flow":    platform.WithFlowRun(ctx, "f"),
	} {
		if m.mayAllowUnattended(ctx, u) {
			t.Errorf("%s may", name)
		}
	}
	can = false
	if m.mayAllowUnattended(ctx, u) {
		t.Error("someone who may not ban may")
	}
	can, m.StepUp = true, nil
	if m.mayAllowUnattended(ctx, u) {
		t.Error("allowed without a sign-in to ask for")
	}
}

// TestGateBinding: an Approval is bound to what the operations are, not to
// how they read or are ordered.
func TestGateBinding(t *testing.T) {
	a, b := gateOp{Label: "Ban x on Edge", Exact: "f1"}, gateOp{Label: "Stop web", Method: "POST", Path: "/api/stacks/1/stop"}
	same := gateBinding([]gateOp{a, b})
	renamed := a
	renamed.Label = "Ban x on Renamed"
	if gateBinding([]gateOp{b, renamed}) != same {
		t.Error("a name or the order changes it")
	}
	other := b
	other.Path = "/api/stacks/2/stop"
	for _, ops := range [][]gateOp{{a}, {a, b, b}, {a, other}, {{Label: a.Label, Exact: "f2"}, b}} {
		if gateBinding(ops) == same {
			t.Errorf("%+v is bound alike", ops)
		}
	}
	if !slices.IsSorted(strings.Split(same, "\n")) {
		t.Error("not sorted")
	}
}

// TestUnattendedLimits: off by default, plain values only, and a ban
// outside any limit is named.
func TestUnattendedLimits(t *testing.T) {
	node := func(p map[string]any) *Node {
		return &Node{ID: "ban", Name: "Ban", Type: "wmi.crowdsec.ban", Parameters: p}
	}
	if _, on, bad := unattendedLimits(node(map[string]any{"address": "x"})); on || bad != nil {
		t.Fatal("on without being asked for")
	}
	l, on, bad := unattendedLimits(node(map[string]any{"unattended": true}))
	if !on || bad != nil || l.PerHour != 10 || l.Longest != 24*time.Hour || len(l.Types) != 1 || l.Types[0] != "ban" || l.Ranges {
		t.Fatalf("defaults %+v %v", l, bad)
	}
	for name, p := range map[string]map[string]any{
		"switch":    {"unattended": "{{ $json.on }}"},
		"none":      {"unattended": true, "maxBansPerHour": 0.0},
		"part":      {"unattended": true, "maxBansPerHour": 1.5},
		"many":      {"unattended": true, "maxBansPerHour": 1001.0},
		"number":    {"unattended": true, "maxBansPerHour": "{{ 5 }}"},
		"long":      {"unattended": true, "maxDuration": "366d"},
		"short":     {"unattended": true, "maxDuration": "10s"},
		"duration":  {"unattended": true, "maxDuration": "{{ $json.d }}"},
		"no type":   {"unattended": true, "allowedTypes": []any{}},
		"bad type":  {"unattended": true, "allowedTypes": []any{"drop"}},
		"any range": {"unattended": true, "allowRanges": "yes"},
	} {
		p["address"], p["servers"] = "203.0.113.7", "edge"
		if _, _, bad := unattendedLimits(node(p)); len(bad) != 1 || checkProblems("wmi.crowdsec.ban", p) == "" {
			t.Errorf("%s: %v", name, bad)
		}
	}
	l, _, _ = unattendedLimits(node(map[string]any{"unattended": true, "maxDuration": "7d", "allowedTypes": []any{"ban", "captcha"}}))
	for _, c := range []struct{ value, duration, typ, want string }{
		{"203.0.113.7", "168h0m0s", "captcha", ""},
		{"2001:db8::1", "1h0m0s", "ban", ""},
		{"203.0.113.7", "168h0m1s", "ban", "longer than"},
		{"203.0.113.7", "1h0m0s", "throttle", "allowed types"},
		{"203.0.113.0/24", "1h0m0s", "ban", "is a range"},
		{"203.0.113.7", "", "ban", "longer than"},
	} {
		why := l.outside(crowdsecRequest{Value: c.value, Params: map[string]any{"duration": c.duration, "type": c.typ}})
		if (c.want == "") != (why == "") || !strings.Contains(why, c.want) {
			t.Errorf("%+v: %q", c, why)
		}
	}
	if l.Ranges = true; l.outside(crowdsecRequest{Value: "203.0.113.0/24", Params: map[string]any{"duration": "1h", "type": "ban"}}) != "" {
		t.Error("an allowed range was refused")
	}
	g := &Graph{Nodes: []Node{*node(map[string]any{"unattended": true}), {ID: "other", Type: "wmi.crowdsec.ban"}, {ID: "x", Type: "core.noop", Parameters: map[string]any{"unattended": true}}}}
	if got := unattendedNodes(g); len(got) != 1 || got["ban"] == "" || len(unattendedNodes(nil)) != 0 {
		t.Errorf("nodes %v", got)
	}
}
