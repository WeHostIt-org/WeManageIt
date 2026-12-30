package flows

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/pluginkit"
)

// Flow kinds: OpenFlow, a nested sequence of steps, and graph, nodes
// joined by edges that the Builder draws.
const (
	KindOpenFlow = "openflow"
	KindGraph    = "graph"
)

// Graph is a graph Flow's definition: nodes, the edges between their
// handles, and positions on the canvas. Field names follow React Flow's.
type Graph struct {
	Summary     string          `json:"summary,omitempty"`
	Description string          `json:"description,omitempty"`
	Schema      *actions.Schema `json:"schema,omitempty"`
	Nodes       []Node          `json:"nodes"`
	Edges       []Edge          `json:"edges"`
	Settings    GraphSettings   `json:"settings"`
	// PinData replaces nodes' output in test runs, never in production.
	PinData map[string][]Item `json:"pinData,omitempty"`
	Notes   []Note            `json:"notes,omitempty"`
	// Groups' modules are node IDs.
	Groups []Group `json:"groups,omitempty"`
	// Before holds, in a run's graph, the agents a configuration was filled
	// in on as they were drawn (agentconfigs.go).
	Before map[string]Node `json:"before,omitempty"`
}

// Node is one node of a graph.
type Node struct {
	// ID is the node's stable key; Name is what people and expressions
	// ($node["Name"]) call it.
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	TypeVersion int        `json:"typeVersion,omitempty"`
	Position    [2]float64 `json:"position"`
	// Parameters are the node type's settings; strings may hold {{ }}
	// expressions.
	Parameters map[string]any `json:"parameters,omitempty"`
	// Credentials map the node type's credential slots to credentials.
	Credentials map[string]string `json:"credentials,omitempty"`
	Settings    NodeSettings      `json:"settings"`
}

// NodeSettings are the settings every node has.
type NodeSettings struct {
	// Disabled passes the node's input through without running it.
	Disabled bool `json:"disabled,omitempty"`
	// Mode is once (for all items together) or perItem; empty is the node
	// type's default.
	Mode string `json:"mode,omitempty"`
	// ItemParallelism is how many items a perItem node runs at once.
	ItemParallelism int `json:"itemParallelism,omitempty"`
	// AlwaysOutputData emits one empty item when the node outputs none.
	AlwaysOutputData bool `json:"alwaysOutputData,omitempty"`
	// ExecuteOnce runs the node for its first input item only.
	ExecuteOnce bool `json:"executeOnce,omitempty"`
	// OnError is stop (fail the run), continue (pass the input items on
	// with the error) or errorOutput (send them to an extra error handle).
	OnError string      `json:"onError,omitempty"`
	Retry   *GraphRetry `json:"retry,omitempty"`
	// SkipIf passes the input through without running the node when its
	// expression is true for the first input item.
	SkipIf   string `json:"skipIf,omitempty"`
	Timeout  int    `json:"timeout,omitempty"`
	Tag      string `json:"tag,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Notes    string `json:"notes,omitempty"`
	// Tool is how an AI Agent sees the node when it is one of its tools.
	Tool *ToolSettings `json:"tool,omitempty"`
}

// GraphRetry repeats a failed node: Attempts more times, waiting Seconds
// and then Multiplier times longer each time.
type GraphRetry struct {
	Attempts   int     `json:"attempts"`
	Seconds    int     `json:"seconds,omitempty"`
	Multiplier float64 `json:"multiplier,omitempty"`
}

// Edge joins a node's output handle to another's input handle; empty
// handles are the first ones.
type Edge struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	SourceHandle string `json:"sourceHandle,omitempty"`
	Target       string `json:"target"`
	TargetHandle string `json:"targetHandle,omitempty"`
}

// GraphSettings are a graph Flow's own settings.
type GraphSettings struct {
	// Concurrency is how many runs of the saved Flow may be active at once
	// (1 serialises them); 0 is the default, 10.
	Concurrency int `json:"concurrency,omitempty"`
	// Parallelism is how many nodes of one run run at once; 0 is 4.
	Parallelism int `json:"parallelism,omitempty"`
	// ErrorFlow is the ID of a Flow to run once a run has failed for good.
	ErrorFlow string `json:"errorFlow,omitempty"`
	Timezone  string `json:"timezone,omitempty"`
	// Retry queues failed runs again.
	Retry *RunRetry `json:"retry,omitempty"`
}

// RunRetry retries a failed run up to Attempts times, waiting Minutes
// before the first and doubling after each, from the failed node or, with
// From "start", from the start.
type RunRetry struct {
	Attempts int    `json:"attempts"`
	Minutes  int    `json:"minutes"`
	From     string `json:"from,omitempty"`
}

var retryMinutes = []int{1, 5, 15, 60}

const (
	maxNodes             = 500
	maxEdges             = 2000
	maxHandles           = 32
	defaultConcurrency   = 10
	maxConcurrency       = 100
	defaultParallelism   = 4
	maxGraphParallelism  = 16
	maxGraphDefinitionSz = 4 << 20
)

var (
	nodeID      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	onErrors    = []string{"", "stop", "continue", "errorOutput"}
	nodeModes   = []string{"", "once", "perItem"}
	errorHandle = "error"
)

func (s GraphSettings) concurrency() int {
	if s.Concurrency <= 0 {
		return defaultConcurrency
	}
	return min(s.Concurrency, maxConcurrency)
}

func (s GraphSettings) parallelism() int {
	if s.Parallelism <= 0 {
		return defaultParallelism
	}
	return min(s.Parallelism, maxGraphParallelism)
}

// ports are a node's input and output handles, the error handle included
// when the node sends failures there.
func ports(n *Node) (in, out []string) {
	t, ok := nodeType(n.Type)
	if !ok {
		return nil, nil
	}
	in, out = t.Ports(n)
	if n.Settings.OnError == "errorOutput" {
		out = append(slices.Clip(out), errorHandle)
	}
	return in, out
}

// handleIndex is a handle's position among a node's handles; empty is the
// first.
func handleIndex(handles []string, h string) int {
	if h == "" {
		if len(handles) > 0 {
			return 0
		}
		return -1
	}
	return slices.Index(handles, h)
}

// checkGraph validates a graph's shape: node types and their parameters,
// handles, cycles and limits. References (Actions, Flows, plugin steps)
// are checked when it is saved or run.
func checkGraph(g *Graph) error {
	c := &checker{ids: map[string]bool{}}
	if utf8.RuneCountInString(g.Summary) > 200 || utf8.RuneCountInString(g.Description) > 2000 {
		c.problem("Keep the summary to 200 and the description to 2000 characters")
	}
	if err := g.Schema.Validate(); err != nil {
		c.problem("Inputs: %v", err)
	}
	if len(g.Nodes) > maxNodes {
		c.problem("A Flow has at most %d nodes", maxNodes)
	}
	if len(g.Edges) > maxEdges {
		c.problem("A Flow has at most %d connections", maxEdges)
	}
	if s := g.Settings; s.Concurrency < 0 || s.Concurrency > maxConcurrency {
		c.problem("Allow 1 to %d runs at once", maxConcurrency)
	}
	if s := g.Settings; s.Parallelism < 0 || s.Parallelism > maxGraphParallelism {
		c.problem("Run 1 to %d nodes at once", maxGraphParallelism)
	}
	if rt := g.Settings.Retry; rt != nil && (rt.Attempts < 1 || rt.Attempts > 5 || !slices.Contains(retryMinutes, rt.Minutes) || (rt.From != "" && rt.From != "node" && rt.From != "start")) {
		c.problem("Retry failed runs 1 to 5 times, waiting 1, 5, 15 or 60 minutes, from the failed node or the start")
	}
	if tz := g.Settings.Timezone; tz != "" && exprZone(tz) == nil {
		c.problem("Unknown time zone %q; use an IANA name such as Europe/London, UTC, or an offset such as UTC+2", tz)
	}
	names := map[string]bool{}
	byID := map[string]*Node{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		where := "Node " + n.Name
		if n.Name == "" {
			where = "Node " + n.ID
		}
		switch {
		case !nodeID.MatchString(n.ID):
			c.problem("Node IDs are lower-case letters, digits and underscores, starting with a letter: %q", n.ID)
		case byID[n.ID] != nil:
			c.problem("Two nodes have the ID %s", n.ID)
		}
		byID[n.ID] = n
		n.Name = strings.TrimSpace(n.Name)
		switch {
		case n.Name == "" || utf8.RuneCountInString(n.Name) > 80:
			c.problem("%s: a name is 1 to 80 characters", where)
		case names[strings.ToLower(n.Name)]:
			c.problem("Two nodes are called %s", n.Name)
		}
		names[strings.ToLower(n.Name)] = true
		t, ok := nodeType(n.Type)
		if !ok && strings.HasPrefix(n.Type, "plugin:") && n.Type != "plugin.step" {
			plugin, _, _ := pluginkit.ParseNodeType(n.Type)
			c.problem("%s: the plugin %s that adds this node is not installed", where, plugin)
			continue
		}
		if !ok {
			c.problem("%s: unknown node type %q", where, n.Type)
			continue
		}
		s := &n.Settings
		if !slices.Contains(onErrors, s.OnError) {
			c.problem("%s: on error, stop, continue or use the error output", where)
		}
		if !slices.Contains(nodeModes, s.Mode) {
			c.problem("%s: run once for all items or once per item", where)
		}
		if s.ItemParallelism < 0 || s.ItemParallelism > maxParallelism {
			c.problem("%s: run at most %d items at once", where, maxParallelism)
		}
		if s.Timeout < 0 || s.Timeout > maxStepTimeout {
			c.problem("%s: a timeout is at most 24 hours", where)
		}
		if s.Priority < -100 || s.Priority > 100 {
			c.problem("%s: priority is -100 to 100", where)
		}
		if len(s.Tag) > 50 || strings.ContainsAny(s.Tag, " ,") {
			c.problem("%s: a worker tag is up to 50 characters without spaces or commas", where)
		}
		if len(s.Notes) > 10000 {
			c.problem("%s: keep notes under 10,000 characters", where)
		}
		if r := s.Retry; r != nil && (r.Attempts < 0 || r.Attempts > 20 || r.Seconds < 0 || r.Seconds > 3600 || r.Multiplier < 0 || r.Multiplier > 10) {
			c.problem("%s: retry up to 20 times, waiting up to an hour, with a multiplier up to 10", where)
		}
		if s.SkipIf != "" {
			if err := graphExpressions.Check(s.SkipIf); err != nil {
				c.problem("%s skip condition: %v", where, err)
			}
		}
		for slot, ref := range n.Credentials {
			if !slices.ContainsFunc(t.Spec().Credentials, func(cs CredentialSlot) bool { return cs.Name == slot }) {
				c.problem("%s: no credential slot %s", where, slot)
			}
			if ref == "" || len(ref) > 200 {
				c.problem("%s: choose a credential for %s", where, slot)
			}
		}
		in, out := ports(n)
		if len(in) > maxHandles || len(out) > maxHandles {
			c.problem("%s: a node has at most %d inputs and %d outputs", where, maxHandles, maxHandles)
		}
		t.Check(n, func(format string, args ...any) { c.problem(where+": "+format, args...) })
		checkParams(expressionParams(t, n), func(err error) { c.problem("%s: %v", where, err) })
	}
	edgeIDs := map[string]bool{}
	seen := map[[4]string]bool{}
	for _, e := range g.Edges {
		src, dst := byID[e.Source], byID[e.Target]
		if e.ID == "" || len(e.ID) > 100 || edgeIDs[e.ID] {
			c.problem("Every connection needs its own ID of up to 100 characters")
		}
		edgeIDs[e.ID] = true
		if src == nil || dst == nil {
			c.problem("Connection %s joins a node that does not exist", e.ID)
			continue
		}
		if e.Source == e.Target {
			c.problem("Node %s is connected to itself", src.Name)
			continue
		}
		if isToolEdge(byID, e) {
			checkToolEdge(g, byID, e, c.problem)
			continue
		}
		_, out := ports(src)
		in, _ := ports(dst)
		if handleIndex(out, e.SourceHandle) < 0 {
			c.problem("Connection %s: %s has no output %q", e.ID, src.Name, e.SourceHandle)
		}
		if handleIndex(in, e.TargetHandle) < 0 {
			c.problem("Connection %s: %s has no input %q", e.ID, dst.Name, e.TargetHandle)
		}
		key := [4]string{e.Source, e.SourceHandle, e.Target, e.TargetHandle}
		if seen[key] {
			c.problem("%s and %s are connected twice the same way", src.Name, dst.Name)
		}
		seen[key] = true
	}
	for i := range g.Nodes {
		if n := &g.Nodes[i]; n.Type == agentType {
			checkAgentTools(g, n, c.problem)
		}
	}
	if cycle := findCycle(g); len(cycle) > 0 {
		names := make([]string, len(cycle))
		for i, id := range cycle {
			names[i] = byID[id].Name
		}
		c.problem("Connections cannot loop back except into a Loop Over Items node's Back input: %s", strings.Join(names, " → "))
	} else {
		checkLoops(g, byID, c.problem)
	}
	for id := range g.PinData {
		if byID[id] == nil {
			c.problem("Pinned data names a node that does not exist: %s", id)
		} else if len(g.PinData[id]) > maxNodeItems {
			c.problem("Pin at most %d items", maxNodeItems)
		}
	}
	if len(g.Notes) > 200 || len(g.Groups) > 100 {
		c.problem("A Flow has at most 200 notes and 100 groups")
	}
	for _, n := range g.Notes {
		if len(n.Text) > 10000 {
			c.problem("Keep notes under 10,000 characters")
		}
	}
	for _, gr := range g.Groups {
		for _, id := range gr.Modules {
			if byID[id] == nil {
				c.problem("Group %s names a node that does not exist: %s", gr.Summary, id)
			}
		}
	}
	if len(c.problems) > 0 {
		return &Problems{List: c.problems}
	}
	return nil
}

// expressionParams are a node's parameters that may hold expressions:
// all but scripts, whose {{ is their own.
func expressionParams(t NodeType, n *Node) map[string]any {
	out := make(map[string]any, len(n.Parameters))
	for k, v := range n.Parameters {
		out[k] = v
	}
	for _, p := range t.Spec().Parameters {
		if p.Type == "code" {
			delete(out, p.Name)
		}
	}
	return out
}

// checkParams compiles every expression in a node's parameters.
func checkParams(v any, problem func(error)) {
	switch x := v.(type) {
	case string:
		if strings.Contains(x, "{{") {
			if err := graphExpressions.Check(x); err != nil {
				problem(err)
			}
		}
	case map[string]any:
		for _, e := range x {
			checkParams(e, problem)
		}
	case []any:
		for _, e := range x {
			checkParams(e, problem)
		}
	}
}

// findCycle returns the nodes of a cycle, or nil when the graph has none;
// an edge into a loop node's back input is not one (graphloop.go).
func findCycle(g *Graph) []string {
	byID := map[string]*Node{}
	for i := range g.Nodes {
		byID[g.Nodes[i].ID] = &g.Nodes[i]
	}
	next := map[string][]string{}
	for _, e := range g.flowEdges() {
		if !isBackEdge(byID, e) {
			next[e.Source] = append(next[e.Source], e.Target)
		}
	}
	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var stack []string
	var found []string
	var visit func(id string) bool
	visit = func(id string) bool {
		color[id] = grey
		stack = append(stack, id)
		for _, to := range next[id] {
			switch color[to] {
			case grey:
				at := slices.Index(stack, to)
				found = append(append([]string{}, stack[at:]...), to)
				return true
			case white:
				if visit(to) {
					return true
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[id] = black
		return false
	}
	for _, n := range g.Nodes {
		if color[n.ID] == white && visit(n.ID) {
			return found
		}
	}
	return nil
}

// downstream are the nodes reachable from id, id included.
func downstream(g *Graph, id string) map[string]bool {
	next := map[string][]string{}
	for _, e := range g.flowEdges() {
		next[e.Source] = append(next[e.Source], e.Target)
	}
	out := map[string]bool{}
	var visit func(string)
	visit = func(n string) {
		if out[n] {
			return
		}
		out[n] = true
		for _, to := range next[n] {
			visit(to)
		}
	}
	visit(id)
	return out
}

// upstream are the nodes id depends on, id included.
func upstream(g *Graph, id string) map[string]bool {
	prev := map[string][]string{}
	for _, e := range g.flowEdges() {
		prev[e.Target] = append(prev[e.Target], e.Source)
	}
	out := map[string]bool{}
	var visit func(string)
	visit = func(n string) {
		if out[n] {
			return
		}
		out[n] = true
		for _, from := range prev[n] {
			visit(from)
		}
	}
	visit(id)
	return out
}

// node finds a node by ID.
func (g *Graph) node(id string) *Node {
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}
