package flows

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestAgentConfiguration: a configuration taken from an agent in one Flow
// gives another Flow's agent its settings and tools, beside its own, and
// the run's graph still reads as it was drawn.
func TestAgentConfiguration(t *testing.T) {
	from := nested()
	lead := from.node("agent")
	lead.Parameters["system"], lead.Parameters["prompt"], lead.Parameters["memory"] = "Be brief.", "Never kept", "conversation"
	c, err := configFrom(from, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if c.Credential != "cred-1" || c.Parameters["system"] != "Be brief." || c.Parameters["prompt"] != nil || c.Parameters["memory"] != nil {
		t.Fatalf("settings: %+v", c)
	}
	if len(c.Tools) != 2 || len(c.Edges) != 2 || c.Edges[0].Source != configRoot || c.Edges[1].Source != "helper" {
		t.Fatalf("tools: %+v %+v", c.Tools, c.Edges)
	}
	if err := c.check(context.Background()); err != nil {
		t.Fatal(err)
	}

	model := newScripted(t,
		claudeReply("tool_use", useBlock("a1", "helper", `{"task":"Add 2 and 3"}`), useBlock("a2", "add_numbers", `{"a":1,"b":1}`)),
		claudeReply("tool_use", useBlock("b1", "add_numbers", `{"a":2,"b":3}`)),
		claudeReply("end_turn", textBlock("It is 5.")),
		claudeReply("end_turn", textBlock("Done")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	// The other Flow's agent has a tool with the same name as one of the
	// configuration's helper.
	g := *agentGraph(map[string]any{configParam: "saved"}, adder())
	g.node("agent").Credentials = nil
	drawn := nodeFingerprint(&g, g.node("agent"))
	full := cloneGraph(g)
	full.Before = map[string]Node{}
	names := map[string]bool{}
	at := 0
	for i, n := range full.Nodes {
		names[strings.ToLower(n.Name)] = true
		if n.ID == "agent" {
			at = i
		}
	}
	m.applyConfig(&full, at, c, names)
	if err := checkGraph(&full); err != nil {
		t.Fatal(err)
	}
	r, _, err := runAgent(t, m, &full, map[string]any{"chatInput": "go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rec("agent").outputs[0][0].JSON["output"]; got != "Done" {
		t.Fatalf("output = %v", got)
	}
	if s := fmt.Sprint(model.sent[0]["system"]); !strings.Contains(s, "Be brief.") {
		t.Fatalf("system = %s", s)
	}
	if tools := model.sent[0]["tools"].([]any); len(tools) != 2 {
		t.Fatalf("tools = %v", tools)
	}
	// The helper's own tool keeps its name for the model though the node
	// was renamed beside this Flow's.
	if s := fmt.Sprint(model.sent[1]["tools"]); !strings.Contains(s, "name:add_numbers") {
		t.Fatalf("helper's tools = %s", s)
	}
	back := full.asDrawn()
	if len(back.Nodes) != len(g.Nodes) || len(back.Edges) != len(g.Edges) || nodeFingerprint(&back, back.node("agent")) != drawn {
		t.Fatalf("drawn: %+v", back)
	}

	// What a configuration cannot hold.
	for want, bad := range map[string]AgentConfig{
		"keeps its own":            {Parameters: map[string]any{"prompt": "x"}},
		"not connected":            {Tools: []Node{adder()}},
		"cannot use":               {Tools: []Node{{ID: "x", Name: "X", Type: agentType, Parameters: map[string]any{configParam: "y"}}}},
		"holds only":               {Edges: []Edge{{ID: "e", Source: configRoot, Target: "x"}}},
		"max reply tokens is 1 to": {Parameters: map[string]any{"maxTokens": -1.0}},
	} {
		if err := bad.check(context.Background()); err == nil || !strings.Contains(fmt.Sprint(err, problems(err)), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if _, err := configFrom(&g, "agent"); err == nil {
		t.Error("a configuration was made from an agent that uses one")
	}
}

// TestTryConfiguration: an evaluation runs a Flow with a configuration's
// edited settings, whatever version the Flow stays on.
func TestTryConfiguration(t *testing.T) {
	g := *agentGraph(map[string]any{configParam: "saved", configVersionParam: 1}, adder())
	m := &Module{}
	try := &EvalConfiguration{ID: "saved", Config: AgentConfig{Credential: "cred-2", Parameters: map[string]any{"model": "claude-opus-5-6", "system": "Be kind."}}}
	out, err := m.tryConfig(context.Background(), g, try)
	if err != nil {
		t.Fatal(err)
	}
	n := out.node("agent")
	if n.Parameters["system"] != "Be kind." || n.Credentials["credential"] != "cred-2" || n.Parameters[configParam] != nil || n.Parameters[configVersionParam] != nil || n.Parameters["prompt"] == nil {
		t.Fatalf("agent %+v", n)
	}
	if paramString(g.node("agent"), configParam) != "saved" {
		t.Fatal("the Flow itself was changed")
	}
	try.ID = "another"
	if _, err = m.tryConfig(context.Background(), g, try); err == nil {
		t.Fatal("a Flow that does not use it was run")
	}
	try.ID, try.Config.Parameters["prompt"] = "saved", "Mine"
	if _, err = m.tryConfig(context.Background(), g, try); err == nil {
		t.Fatal("a configuration with a prompt was taken")
	}
	coder := &Node{Type: coderType}
	if !changesThings(coder) {
		t.Fatal("evaluations run coding agents by default")
	}
}
