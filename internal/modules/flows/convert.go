package flows

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Conversion is an OpenFlow definition as a graph, with what stopped it
// converting (Problems) and what changed on the way (Warnings).
type Conversion struct {
	Graph    Graph    `json:"graph"`
	Problems []string `json:"problems"`
	Warnings []string `json:"warnings"`
}

// Convert turns an OpenFlow definition into a graph, one way. Steps become
// nodes in a chain; branches become a Switch or fanned-out connections
// joined by a Merge; for loops become Split Out, the loop's nodes run per
// item, and Aggregate. Converted expressions keep OpenFlow's variables:
// results.<step> is the node with that step's ID, and flow_input.iter a
// loop's iteration. While loops, stop conditions and early return need an
// exit a graph does not have, and stop the conversion.
func Convert(def OpenFlow) Conversion {
	c := &converter{ids: map[string]bool{}, names: map[string]bool{}, parallel: map[int]int{}}
	c.g = Graph{Summary: def.Summary, Description: def.Description, Schema: def.Schema, Nodes: []Node{}, Edges: []Edge{},
		Notes: def.Value.Notes, PinData: map[string][]Item{}}
	// Steps keep their IDs, so claim them first.
	_ = walk(def.Value.Modules, "", func(m *Step, _ string) error {
		c.ids[m.ID] = true
		return nil
	})
	if def.Value.EarlyReturn != "" {
		c.problem("Early return (%s) does not convert yet: a graph returns when it ends", def.Value.EarlyReturn)
	}
	start := c.add(Node{ID: c.id("start"), Name: c.name("Start"), Type: "trigger.manual"}, 0, 0)
	c.seq(def.Value.Modules, []tail{{node: start.ID}}, 0, 140, 0)
	if fm := def.Value.FailureModule; fm != nil {
		on := c.add(Node{ID: c.id("on_failure"), Name: c.name("On Failure"), Type: "trigger.error"}, 520, 0)
		fm := *fm
		if fm.ID == "" || c.ids[fm.ID] && c.g.node(fm.ID) != nil {
			fm.ID = c.id("failure")
		}
		c.ids[fm.ID] = true
		c.seq([]Step{fm}, []tail{{node: on.ID}}, 0, 140, 520)
	}
	for _, gr := range def.Value.Groups {
		kept := []string{}
		for _, id := range gr.Modules {
			if c.g.node(id) != nil {
				kept = append(kept, id)
			}
		}
		gr.Modules = kept
		c.g.Groups = append(c.g.Groups, gr)
	}
	if len(c.g.PinData) == 0 {
		c.g.PinData = nil
	}
	if c.problems == nil {
		c.problems = []string{}
	}
	if c.warnings == nil {
		c.warnings = []string{}
	}
	return Conversion{Graph: c.g, Problems: c.problems, Warnings: c.warnings}
}

type converter struct {
	g        Graph
	ids      map[string]bool
	names    map[string]bool
	edges    int
	problems []string
	warnings []string
	// parallel is each loop depth's parallelism.
	parallel map[int]int
}

// tail is an output a sequence ends at, which the next step connects to.
type tail struct{ node, handle string }

func (c *converter) problem(format string, args ...any) {
	if len(c.problems) < 50 {
		c.problems = append(c.problems, fmt.Sprintf(format, args...))
	}
}

func (c *converter) warn(format string, args ...any) {
	w := fmt.Sprintf(format, args...)
	for _, have := range c.warnings {
		if have == w {
			return
		}
	}
	if len(c.warnings) < 50 {
		c.warnings = append(c.warnings, w)
	}
}

// id is want, or want with a number when it is taken.
func (c *converter) id(want string) string {
	if len(want) > 56 {
		want = want[:56]
	}
	id := want
	for i := 2; c.ids[id]; i++ {
		id = want + "_" + strconv.Itoa(i)
	}
	c.ids[id] = true
	return id
}

func (c *converter) name(want string) string {
	want = strings.TrimSpace(want)
	if r := []rune(want); len(r) > 72 {
		want = string(r[:72])
	}
	name := want
	for i := 2; c.names[strings.ToLower(name)]; i++ {
		name = want + " " + strconv.Itoa(i)
	}
	c.names[strings.ToLower(name)] = true
	return name
}

func (c *converter) add(n Node, x, y float64) *Node {
	n.Position = [2]float64{x, y}
	if n.Parameters == nil {
		n.Parameters = map[string]any{}
	}
	c.g.Nodes = append(c.g.Nodes, n)
	return &c.g.Nodes[len(c.g.Nodes)-1]
}

func (c *converter) connect(from []tail, to, handle string) {
	for _, t := range from {
		c.edges++
		c.g.Edges = append(c.g.Edges, Edge{ID: "e" + strconv.Itoa(c.edges), Source: t.node, SourceHandle: t.handle, Target: to, TargetHandle: handle})
	}
}

// value is an OpenFlow input as a node parameter: a static value as it
// is, an expression as {{ }}.
func (c *converter) value(t InputTransform, loop int) any {
	if t.Type != "javascript" {
		if s, ok := t.Value.(string); ok && strings.Contains(s, "{{") {
			b, _ := json.Marshal(s)
			return "{{ " + string(b) + " }}"
		}
		return t.Value
	}
	return c.expr(t.Expr, loop)
}

// expr is an OpenFlow expression as a template.
func (c *converter) expr(e string, loop int) string {
	if loop > 0 {
		e = strings.ReplaceAll(e, "flow_input.iter", "$iter")
	}
	if strings.Contains(e, "resume_urls") {
		c.warn("Expressions that use resume_urls do not convert; approval links are in the approval's notification instead")
	}
	if strings.Contains(e, "}}") {
		e = strings.ReplaceAll(e, "}}", "} }")
		c.warn("Expressions with }} were written with } } so the template reads them")
	}
	return "{{ " + strings.TrimSpace(e) + " }}"
}

func (c *converter) inputs(ts map[string]InputTransform, loop int) map[string]any {
	out := map[string]any{}
	for name, t := range ts {
		out[name] = c.value(t, loop)
	}
	return out
}

// seq converts steps in order from the tails before them, at x, y; it
// returns the tails after them and the next free y.
func (c *converter) seq(mods []Step, from []tail, loop int, y, x float64) ([]tail, float64) {
	for i := range mods {
		from, y = c.step(&mods[i], from, loop, y, x)
	}
	return from, y
}

// settings are an OpenFlow step's options as node settings.
func (c *converter) settings(m *Step, loop int) NodeSettings {
	s := NodeSettings{Timeout: m.Timeout, Priority: m.Priority, Tag: m.Value.Tag}
	if m.ContinueOnError {
		s.OnError = "continue"
	}
	if r := m.Retry; r != nil {
		if r.Constant != nil && r.Constant.Attempts > 0 {
			s.Retry = &GraphRetry{Attempts: r.Constant.Attempts, Seconds: r.Constant.Seconds}
		}
		if e := r.Exponential; e != nil && e.Attempts > 0 {
			s.Retry = &GraphRetry{Attempts: e.Attempts, Seconds: e.Seconds, Multiplier: e.Multiplier}
		}
	}
	if m.SkipIf != nil {
		s.SkipIf = c.expr(m.SkipIf.Expr, loop)
	}
	return s
}

func (c *converter) step(m *Step, from []tail, loop int, y, x float64) ([]tail, float64) {
	v := &m.Value
	label := m.Summary
	if label == "" {
		label = m.ID
	}
	if m.StopAfterIf != nil {
		c.problem("Step %s: stop conditions do not convert yet; a graph ends when no node is left to run", m.ID)
	}
	if m.CacheTTL > 0 {
		c.warn("Step %s: cached results are not kept in graph Flows yet; the node runs every time", m.ID)
	}
	if m.DeleteAfterUse {
		c.warn("Step %s: deleting the result after use is not available in graph Flows yet", m.ID)
	}
	block := v.Type == "forloopflow" || v.Type == "whileloopflow" || v.Type == "branchone" || v.Type == "branchall"
	if block && m.SkipIf != nil {
		c.problem("Step %s: skip conditions on loops and branches do not convert yet", m.ID)
	}
	if block && (m.Retry != nil || m.Timeout > 0 || m.ContinueOnError) {
		c.warn("Step %s: a loop or branch's retries, timeout and continue on error apply to its steps in a graph", m.ID)
	}
	// An approval takes the step's ID, so results.<step> is its response
	// as before; the step itself becomes <step>_step.
	nodeID := m.ID
	if m.Suspend != nil && !block && v.Type != "identity" {
		nodeID = c.id(m.ID + "_step")
	}
	params := map[string]any{}
	typ := ""
	switch v.Type {
	case "rawscript":
		typ = "core.code"
		params["language"], params["code"] = v.Language, v.Content
		if v.Runtime != "" {
			params["runtime"] = v.Runtime
		}
		if v.Settings != nil {
			var s map[string]any
			b, _ := json.Marshal(v.Settings)
			_ = json.Unmarshal(b, &s)
			params["settings"] = s
		}
	case "script":
		typ = "wmi.action"
		params["action"] = v.Path
	case "flow":
		typ = "core.subflow"
		params["flow"] = v.Path
	case "plugin":
		typ = "plugin.step"
		params["step"] = v.Path
		if v.Connection != "" {
			params["connection"] = v.Connection
		}
	case "identity":
		typ = "core.noop"
		if m.Suspend != nil {
			typ = "core.approval"
		}
	case "forloopflow":
		return c.loop(m, from, loop, y, x, label)
	case "branchone", "branchall":
		return c.branches(m, from, loop, y, x, label)
	case "whileloopflow":
		c.problem("Step %s: while loops do not convert yet: a graph cannot loop back", m.ID)
		return from, y
	default:
		c.problem("Step %s: unknown step type %s", m.ID, v.Type)
		return from, y
	}
	if len(v.InputTransforms) > 0 {
		params["inputs"] = c.inputs(v.InputTransforms, loop)
	}
	n := Node{ID: nodeID, Name: c.name(label), Type: typ, TypeVersion: 1, Parameters: params, Settings: c.settings(m, loop)}
	if typ != "core.noop" && typ != "core.approval" {
		// An OpenFlow step's next step runs whatever it returned.
		n.Settings.AlwaysOutputData = true
		if loop > 0 {
			n.Settings.Mode = "perItem"
			n.Settings.ItemParallelism = c.loopParallelism(loop)
		}
	}
	if typ == "core.approval" {
		approvalParams(n.Parameters, m, loop, c)
	}
	if m.Mock != nil && m.Mock.Enabled {
		c.g.PinData[n.ID] = itemsOf(m.Mock.ReturnValue)
	}
	c.add(n, x, y)
	c.connect(from, n.ID, "")
	y += 140
	from = []tail{{node: n.ID}}
	if m.Suspend != nil && typ != "core.approval" {
		from, y = c.approval(m, from, loop, y, x, label)
	}
	return c.sleep(m, from, loop, y, x, label)
}

// loopParallelism is how many items the loop at depth loop runs at once.
func (c *converter) loopParallelism(loop int) int {
	if p := c.parallel[loop]; p > 0 {
		return p
	}
	return 1
}

func approvalParams(p map[string]any, m *Step, loop int, c *converter) {
	s := m.Suspend
	title := m.Summary
	if title == "" {
		title = "Approve " + m.ID
	}
	p["title"] = title
	if s.Description != "" {
		p["description"] = s.Description
	}
	if s.Timeout > 0 {
		p["timeout"] = s.Timeout
	}
	if s.ResumeForm != nil && s.ResumeForm.Schema != nil {
		p["form"] = s.ResumeForm.Schema
	}
	if s.UserGroupsRequired != nil {
		p["groups"] = c.value(*s.UserGroupsRequired, loop)
	}
	if s.UserAuthRequired {
		p["requireAuth"] = true
	}
	if s.SelfApprovalDisabled {
		p["disallowSelf"] = true
	}
}

// approval adds a step's approval after it, with the step's ID.
func (c *converter) approval(m *Step, from []tail, loop int, y, x float64, label string) ([]tail, float64) {
	id := m.ID
	if c.g.node(id) != nil {
		id = c.id(m.ID + "_approval")
	}
	n := Node{ID: id, Name: c.name("Approve " + label), Type: "core.approval", TypeVersion: 1, Parameters: map[string]any{}}
	approvalParams(n.Parameters, m, loop, c)
	c.add(n, x, y)
	c.connect(from, n.ID, "")
	return []tail{{node: n.ID}}, y + 140
}

// sleep adds a step's sleep after it.
func (c *converter) sleep(m *Step, from []tail, loop int, y, x float64, label string) ([]tail, float64) {
	if m.Sleep == nil {
		return from, y
	}
	n := Node{ID: c.id(m.ID + "_sleep"), Name: c.name("Wait After " + label), Type: "core.wait", TypeVersion: 1,
		Parameters: map[string]any{"seconds": c.value(*m.Sleep, loop)}}
	c.add(n, x, y)
	c.connect(from, n.ID, "")
	return []tail{{node: n.ID}}, y + 140
}

// loop converts a for loop: Split Out, its steps per item, and Aggregate
// with the loop's ID, whose result is the list of the iterations'.
func (c *converter) loop(m *Step, from []tail, loop int, y, x float64, label string) ([]tail, float64) {
	v := &m.Value
	if loop > 0 {
		c.problem("Step %s: loops inside loops do not convert yet", m.ID)
		return from, y
	}
	split := Node{ID: c.id(m.ID + "_split"), Name: c.name(label + " Items"), Type: "core.splitOut", TypeVersion: 1,
		Parameters: map[string]any{"list": c.value(*v.Iterator, loop), "withIndex": true}}
	if split.Parameters["list"] == nil {
		split.Parameters["list"] = "{{ [] }}"
	}
	if s, ok := split.Parameters["list"].(string); !ok || !strings.Contains(s, "{{") {
		b, _ := json.Marshal(split.Parameters["list"])
		split.Parameters["list"] = "{{ " + string(b) + " }}"
	}
	c.add(split, x, y)
	c.connect(from, split.ID, "")
	y += 140
	c.parallel[loop+1] = 1
	if v.Parallel {
		c.parallel[loop+1] = maxParallelism
		if v.Parallelism > 0 {
			c.parallel[loop+1] = v.Parallelism
		}
	}
	before := len(c.g.Nodes)
	tails, y := c.seq(v.Modules, []tail{{node: split.ID}}, loop+1, y, x+40)
	if v.SkipFailures {
		for i := before; i < len(c.g.Nodes); i++ {
			c.g.Nodes[i].Settings.OnError = "continue"
		}
	}
	for i := before; i < len(c.g.Nodes); i++ {
		if t := c.g.Nodes[i].Type; t == "core.merge" {
			c.warn("Step %s: inside a loop, results of a branch step read the whole loop's", m.ID)
		}
	}
	agg := Node{ID: m.ID, Name: c.name(label), Type: "core.aggregate", TypeVersion: 1, Parameters: map[string]any{"field": "items", "includeEmpty": true, "legacyResult": "list"}}
	c.add(agg, x, y)
	c.connect(tails, agg.ID, "")
	y += 140
	from = []tail{{node: agg.ID}}
	if m.Suspend != nil {
		from, y = c.approval(m, from, loop, y, x, label)
	}
	return c.sleep(m, from, loop, y, x, label)
}

// branches converts branchone (a Switch) and branchall (fanned out); a
// Merge with the step's ID joins them.
func (c *converter) branches(m *Step, from []tail, loop int, y, x float64, label string) ([]tail, float64) {
	v := &m.Value
	inputs := len(v.Branches)
	one := v.Type == "branchone"
	if one {
		inputs++
	}
	if inputs > 10 {
		c.problem("Step %s: a Merge joins at most 10 branches", m.ID)
		return from, y
	}
	inputs = max(inputs, 2)
	var sw *Node
	if one {
		rules := []any{}
		for _, b := range v.Branches {
			rule := map[string]any{"condition": c.expr(b.Expr, loop)}
			if b.Summary != "" {
				rule["name"] = b.Summary
			}
			rules = append(rules, rule)
		}
		sw = c.add(Node{ID: c.id(m.ID + "_switch"), Name: c.name(label + " Switch"), Type: "core.switch", TypeVersion: 1,
			Parameters: map[string]any{"rules": rules, "fallback": true}}, x, y)
		c.connect(from, sw.ID, "")
		y += 140
	}
	swID := ""
	if sw != nil {
		swID = sw.ID
	}
	ends := make([][]tail, inputs)
	bottom := y
	for k, b := range v.Branches {
		start := from
		if one {
			start = []tail{{node: swID, handle: "out" + strconv.Itoa(k)}}
		}
		before := len(c.g.Nodes)
		var by float64
		ends[k], by = c.seq(b.Modules, start, loop, y, x+float64(k)*280)
		if b.SkipFailure {
			for i := before; i < len(c.g.Nodes); i++ {
				c.g.Nodes[i].Settings.OnError = "continue"
			}
		}
		bottom = max(bottom, by)
	}
	if one {
		k := len(v.Branches)
		var by float64
		ends[k], by = c.seq(v.Default, []tail{{node: swID, handle: "fallback"}}, loop, y, x+float64(k)*280)
		bottom = max(bottom, by)
	}
	legacy := "list"
	if one {
		legacy = "last"
	}
	merge := c.add(Node{ID: m.ID, Name: c.name(label), Type: "core.merge", TypeVersion: 1,
		Parameters: map[string]any{"mode": "append", "inputs": inputs, "legacyResult": legacy}}, x, bottom)
	for k := range ends {
		c.connect(ends[k], merge.ID, "in"+strconv.Itoa(k))
	}
	y = bottom + 140
	from = []tail{{node: m.ID}}
	if m.Suspend != nil {
		from, y = c.approval(m, from, loop, y, x, label)
	}
	return c.sleep(m, from, loop, y, x, label)
}
