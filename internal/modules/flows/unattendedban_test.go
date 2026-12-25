package flows

import (
	"strings"
	"testing"
	"time"
)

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
