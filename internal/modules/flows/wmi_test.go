package flows

import (
	"fmt"
	"strings"
	"testing"
)

func problemsOf(t NodeType, params map[string]any) string {
	var out []string
	t.Check(&Node{Type: t.Spec().Type, Parameters: params}, func(f string, a ...any) {
		out = append(out, strings.TrimSpace(fmt.Sprintf(f, a...)))
	})
	return strings.Join(out, "|")
}

func TestWMINodeChecks(t *testing.T) {
	cases := []struct {
		node   NodeType
		params map[string]any
		want   string
	}{
		{procedureNode{}, map[string]any{}, "choose the Procedure"},
		{procedureNode{}, map[string]any{"procedure": "p", "approvalTimeout": 10}, "between a minute and 30 days"},
		{stackNode{}, map[string]any{"operation": "explode", "stack": "web"}, "choose an operation"},
		{stackNode{}, map[string]any{"operation": "status"}, "choose the Stack"},
		{commandNode{}, map[string]any{"servers": "a", "command": "ls\nrm"}, "one line"},
		{commandNode{}, map[string]any{"servers": "a", "command": "ls", "timeout": 0}, "1 to 600 seconds"},
		{crowdsecBanNode{}, map[string]any{"servers": "web"}, "give the address"},
		{crowdsecBanNode{}, map[string]any{"address": "203.0.113.9"}, "choose the Servers or connections"},
		{crowdsecBanNode{}, map[string]any{"address": "203.0.113.9", "servers": "web", "type": "drop"}, "choose a type"},
		{incidentNode{}, map[string]any{"operation": "create"}, "give the incident a title"},
		{incidentNode{}, map[string]any{"operation": "resolve"}, "say which incident"},
		{incidentNode{}, map[string]any{"operation": "create", "title": "x", "severity": 9}, "severity is 1 to 4"},
		{alertNode{}, map[string]any{"mode": "shout", "title": "x"}, "notify, raise or resolve"},
		{alertNode{}, map[string]any{"mode": "notify"}, "give the alert a title"},
		{runbookNode{}, map[string]any{"runbook": "r", "subjectKind": "stack"}, "choose the Server or Stack"},
		{inventoryNode{}, map[string]any{"operation": "impact", "asset": "a"}, "choose the operation to assess"},
		{observeNode{}, map[string]any{"query": "up", "source": "traces"}, "metrics or logs"},
		{sloNode{}, map[string]any{}, "say which SLO"},
		{sloNode{}, map[string]any{"slo": "Shop", "minimum": 101}, "0 to 100 percent"},
		{readinessNode{}, map[string]any{}, "say which service"},
		{readinessNode{}, map[string]any{"service": "Shop", "minimum": -1}, "0 to 100"},
		{observeWriteNode{}, map[string]any{"kind": "metric"}, "name the metric"},
		{observeWriteNode{}, map[string]any{"kind": "log"}, "write the log line"},
		{observeWriteNode{}, map[string]any{"kind": "trace"}, "a metric or a log"},
		{eventTrigger{}, map[string]any{}, "choose the events"},
		{iacPlanNode{}, map[string]any{}, "choose the environment"},
		{iacPlaybookNode{}, map[string]any{"tags": "nginx"}, "choose the environment"},
		{eventTrigger{}, map[string]any{"events": []any{"incident.triggered", "stack.exploded"}}, `unknown event "stack.exploded"`},
	}
	for _, tc := range cases {
		if got := problemsOf(tc.node, tc.params); !strings.Contains(got, tc.want) {
			t.Errorf("%s %v: want %q, got %q", tc.node.Spec().Type, tc.params, tc.want, got)
		}
	}
	// Good parameters have no problems; Stack status needs no Approval
	// settings.
	for _, tc := range []struct {
		node   NodeType
		params map[string]any
	}{
		{procedureNode{}, map[string]any{"procedure": "p"}},
		{stackNode{}, map[string]any{"operation": "status", "stack": "web", "approvalTimeout": 1}},
		{commandNode{}, map[string]any{"servers": []any{"a", "b"}, "command": "uptime"}},
		{crowdsecBanNode{}, map[string]any{"address": "{{ $json.fields.srcip }}", "connections": "Edge"}},
		{incidentNode{}, map[string]any{"operation": "list"}},
		{alertNode{}, map[string]any{"mode": "resolve", "key": "k"}},
		{eventTrigger{}, map[string]any{"events": "incident.triggered, alert.opened"}},
		{iacPlanNode{}, map[string]any{"environment": "e1"}},
		{iacPlaybookNode{}, map[string]any{"environment": "e1", "limit": "web-1", "tags": "nginx"}},
	} {
		if got := problemsOf(tc.node, tc.params); got != "" {
			t.Errorf("%s %v: %s", tc.node.Spec().Type, tc.params, got)
		}
	}
}

func TestWMINodeRegistry(t *testing.T) {
	// The infrastructure nodes run once for all their items, so one
	// Approval covers a run; the others may run per item.
	for _, typ := range []string{"wmi.procedure", "wmi.stack", "wmi.server.command", "wmi.crowdsec.ban"} {
		s := nodeTypes[typ].Spec()
		if s.PerItem || s.Mode != "once" || !strings.Contains(paramNames(s), "approvers") || !wantsStepUp(&Node{Type: typ}) {
			t.Errorf("%s: %+v", typ, s)
		}
	}
	if s := nodeTypes["core.approval"].Spec(); s.Title != "Wait for Approval" || s.Group != "wmi" {
		t.Errorf("approval %+v", s)
	}
	if s := nodeTypes["wmi.action"].Spec(); !strings.Contains(paramNames(s), "approvers") || !s.ChildJob {
		t.Errorf("action %+v", s)
	}
	// The IaC nodes only plan or check: no apply parameter, and per item.
	for _, typ := range []string{"wmi.iac.plan", "wmi.iac.playbook"} {
		s := nodeTypes[typ].Spec()
		if !s.PerItem || strings.Contains(paramNames(s), "apply") || !strings.Contains(s.Description, "never") {
			t.Errorf("%s: %+v", typ, s)
		}
	}
	if _, out := (changeCheckNode{}).Ports(nil); strings.Join(out, ",") != "allowed,blocked" {
		t.Errorf("change check outputs %v", out)
	}
}

func paramNames(s NodeSpec) string {
	var out []string
	for _, p := range s.Parameters {
		out = append(out, p.Name)
	}
	return strings.Join(out, ",")
}

func TestEventTriggerMatches(t *testing.T) {
	n := &Node{Type: "trigger.wmi", Parameters: map[string]any{
		"events": []any{"incident.triggered"}, "severity": 2.0,
		"match":     map[string]any{"title": "Disk*"},
		"condition": "{{ $json.number > 10 }}",
	}}
	event := func(typ string, data map[string]any) (Event, Item) {
		return Event{Type: typ, Data: data}, Item{JSON: data}
	}
	for _, tc := range []struct {
		typ  string
		data map[string]any
		want bool
	}{
		{"incident.triggered", map[string]any{"severity": 1.0, "title": "Disk full", "number": 11.0}, true},
		{"incident.resolved", map[string]any{"severity": 1.0, "title": "Disk full", "number": 11.0}, false},
		{"incident.triggered", map[string]any{"severity": 3.0, "title": "Disk full", "number": 11.0}, false},
		{"incident.triggered", map[string]any{"severity": 1.0, "title": "CPU", "number": 11.0}, false},
		{"incident.triggered", map[string]any{"severity": 1.0, "title": "Disk full", "number": 3.0}, false},
	} {
		e, item := event(tc.typ, tc.data)
		if got := (eventTrigger{}).matches(n, e, item); got != tc.want {
			t.Errorf("%s %v: got %v", tc.typ, tc.data, got)
		}
	}
	n.Settings.Disabled = true
	if e, item := event("incident.triggered", map[string]any{"severity": 1.0, "title": "Disk", "number": 20.0}); (eventTrigger{}).matches(n, e, item) {
		t.Error("a disabled trigger matched")
	}
}

func TestWMIHelpers(t *testing.T) {
	if got := pathOf("api", "stacks", "a/b c", "deploy"); got != "/api/stacks/a%2Fb%20c/deploy" {
		t.Errorf("pathOf %s", got)
	}
	if got := pathOf("api", "runbooks", "..", "runs"); got != "/api/runbooks/%2E%2E/runs" {
		t.Errorf("pathOf dots %s", got)
	}
	type ref struct{ id, name string }
	all := []ref{{"1", "web"}, {"2", "db"}, {"3", "db"}}
	idOf, nameOf := func(r ref) string { return r.id }, func(r ref) string { return r.name }
	if r, err := pickRef("Stack", "WEB", all, idOf, nameOf); err != nil || r.id != "1" {
		t.Errorf("by name %v %v", r, err)
	}
	if r, err := pickRef("Stack", "3", all, idOf, nameOf); err != nil || r.id != "3" {
		t.Errorf("by ID %v %v", r, err)
	}
	if _, err := pickRef("Stack", "db", all, idOf, nameOf); err == nil || !strings.Contains(err.Error(), "2 Stacks are named db") {
		t.Errorf("ambiguous %v", err)
	}
	if _, err := pickRef("Stack", "cache", all, idOf, nameOf); err == nil || !strings.Contains(err.Error(), "no Stack cache") {
		t.Errorf("missing %v", err)
	}
	if got := stackLabel("deploy", "web", map[string]any{"pull": true, "services": []string{"api"}}); got != "Pull images and deploy Stack web (api)" {
		t.Errorf("label %s", got)
	}
	if got := logTail("one\ntwo\nthree", 8); got != "three" {
		t.Errorf("tail %q", got)
	}
	if !matchValue("web*", "web-1") || matchValue("web", "web-1") || !matchValue("", "") {
		t.Error("matchValue")
	}
	if got := strList("a, b,,c"); strings.Join(got, "|") != "a|b|c" {
		t.Errorf("strList %v", got)
	}
}

func TestFrameItems(t *testing.T) {
	var f frame
	f.Fields = append(f.Fields,
		struct {
			Name   string            `json:"name"`
			Type   string            `json:"type"`
			Labels map[string]string `json:"labels"`
			Values []any             `json:"values"`
		}{Name: "Time", Type: "time", Values: []any{1.0, 2.0}},
		struct {
			Name   string            `json:"name"`
			Type   string            `json:"type"`
			Labels map[string]string `json:"labels"`
			Values []any             `json:"values"`
		}{Name: "Value", Type: "number", Labels: map[string]string{"host": "a"}, Values: []any{0.5, 0.7}})
	series := frameItems(f, false)
	if len(series) != 1 || series[0].JSON["value"] != 0.7 || series[0].JSON["labels"].(map[string]any)["host"] != "a" || len(series[0].JSON["points"].([]any)) != 2 {
		t.Errorf("series %+v", series)
	}
	if rows := frameItems(f, true); len(rows) != 2 || rows[1].JSON["Value"] != 0.7 || rows[1].JSON["Time"] != 2.0 {
		t.Errorf("rows %+v", rows)
	}
}
