package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// An AI Agent's tools are other nodes, connected from its Tools handle
// (sourceHandle tools) to theirs (targetHandle tool). Tool nodes are not
// scheduled: they run only when the model calls them, each call with the
// agent's current item as their input and the model's arguments as
// $tool.input, and each call is a record of its own below the agent's
// path (agent>tool). A tool node's settings name it to the model and
// describe its inputs.
//
// An agent can be another agent's tool: it gets a task, works on it with
// tools of its own in a conversation of its own, and gives back its reply.
// Agents go maxAgentDepth deep, counting the first.

const (
	agentType   = "ai.agent"
	toolsHandle = "tools"
	toolHandle  = "tool"
	// maxAgentDepth is how many agents deep a Flow may go.
	maxAgentDepth = 4
)

// ToolSettings are how an AI Agent sees one of its tool nodes.
type ToolSettings struct {
	// Name is the tool's name for the model: letters, digits, _ and -;
	// empty is the node's name in snake case.
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// Inputs are the arguments the model gives, read as $tool.input.<name>.
	Inputs []ToolInput `json:"inputs,omitempty"`
	// RequireApproval asks a person before each call. WeManageIt nodes that
	// make changes ask anyway.
	RequireApproval bool `json:"requireApproval,omitempty"`
}

// ToolInput is one argument of a tool.
type ToolInput struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

var (
	toolName       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	toolInputTypes = []string{"string", "number", "integer", "boolean", "object", "array"}
	// notTools are node types that cannot be an agent's tool.
	notTools = []string{loopType, "core.merge", "core.respond"}
)

// isToolEdge says an edge joins an agent's Tools handle to a tool node.
func isToolEdge(byID map[string]*Node, e Edge) bool {
	n := byID[e.Source]
	return n != nil && n.Type == agentType && e.SourceHandle == toolsHandle
}

// flowEdges are the edges that carry items: all but tool connections.
func (g *Graph) flowEdges() []Edge {
	byID := make(map[string]*Node, len(g.Nodes))
	for i := range g.Nodes {
		byID[g.Nodes[i].ID] = &g.Nodes[i]
	}
	out := make([]Edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		if !isToolEdge(byID, e) {
			out = append(out, e)
		}
	}
	return out
}

// checkToolEdge checks a tool connection: a node that can be a tool, used
// only as one.
func checkToolEdge(g *Graph, byID map[string]*Node, e Edge, problem func(string, ...any)) {
	agent, tool := byID[e.Source], byID[e.Target]
	if e.TargetHandle != toolHandle {
		problem("Connection %s: connect %s's Tools to the top of %s", e.ID, agent.Name, tool.Name)
		return
	}
	t := nodeTypes[tool.Type]
	if t == nil {
		return
	}
	if t.Spec().Trigger || slices.Contains(notTools, tool.Type) {
		problem("%s cannot be a tool of %s", tool.Name, agent.Name)
		return
	}
	for _, o := range g.Edges {
		if o.ID != e.ID && !(tool.Type == agentType && o.Source == tool.ID && isToolEdge(byID, o)) && (o.Source == tool.ID || o.Target == tool.ID) {
			problem("%s is a tool of %s, so it has no other connections", tool.Name, agent.Name)
			return
		}
	}
	if ts := tool.Settings.Tool; ts != nil {
		if ts.Name != "" && !toolName.MatchString(ts.Name) {
			problem("%s: a tool name is up to 64 letters, digits, _ and -", tool.Name)
		}
		if utf8.RuneCountInString(ts.Description) > 2000 {
			problem("%s: keep the tool description to 2000 characters", tool.Name)
		}
		seen := map[string]bool{}
		for _, in := range ts.Inputs {
			if !toolName.MatchString(in.Name) || seen[in.Name] {
				problem("%s: give each tool input its own name of letters, digits, _ and -", tool.Name)
			}
			seen[in.Name] = true
			if !slices.Contains(toolInputTypes, in.Type) {
				problem("%s: input %s is a %s", tool.Name, in.Name, strings.Join(toolInputTypes, ", "))
			}
		}
		if len(ts.Inputs) > 50 {
			problem("%s: a tool has at most 50 inputs", tool.Name)
		}
	}
}

// checkAgentTools reports tool names that clash.
func checkAgentTools(g *Graph, agent *Node, problem func(string, ...any)) {
	byID := map[string]*Node{}
	for i := range g.Nodes {
		byID[g.Nodes[i].ID] = &g.Nodes[i]
	}
	// How deep this agent is, following what it is a tool of.
	depth, at := 1, agent.ID
	for depth <= maxAgentDepth {
		up := ""
		for _, e := range g.Edges {
			if e.Target == at && isToolEdge(byID, e) {
				up = e.Source
				break
			}
		}
		if up == "" {
			break
		}
		if up == agent.ID {
			problem("%s is, in the end, a tool of itself", agent.Name)
			return
		}
		depth, at = depth+1, up
	}
	if depth > maxAgentDepth {
		problem("%s is more than %d agents deep; an agent's tools can hold agents down to that many", agent.Name, maxAgentDepth)
	}
	seen := map[string]string{}
	for _, e := range g.Edges {
		if e.Source != agent.ID || e.SourceHandle != toolsHandle || byID[e.Target] == nil || byID[e.Target].Type == mcpType {
			continue
		}
		name := toolNameOf(byID[e.Target])
		if other, ok := seen[name]; ok {
			problem("%s and %s are both tools called %s; rename one in its tool settings", other, byID[e.Target].Name, name)
		}
		seen[name] = byID[e.Target].Name
	}
}

// toolNameOf is a tool node's name for the model.
func toolNameOf(n *Node) string {
	if n.Settings.Tool != nil && n.Settings.Tool.Name != "" {
		return n.Settings.Tool.Name
	}
	var b strings.Builder
	for _, r := range strings.ToLower(n.Name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "_"):
			b.WriteByte('_')
		}
	}
	name := strings.Trim(b.String(), "_")
	if name == "" {
		name = n.ID
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// toolDefaulter is a node type with tool settings of its own, used where
// a node's say nothing, such as Vector Store Query's query input.
type toolDefaulter interface {
	defaultTool(n *Node) ToolSettings
}

// defaultTool is a node type's own tool settings, if it has any.
func defaultTool(n *Node) (ToolSettings, bool) {
	if d, ok := nodeTypes[n.Type].(toolDefaulter); ok {
		return d.defaultTool(n), true
	}
	return ToolSettings{}, false
}

// toolDescription is what the model reads about a tool node.
func toolDescription(n *Node) string {
	if n.Settings.Tool != nil && strings.TrimSpace(n.Settings.Tool.Description) != "" {
		return n.Settings.Tool.Description
	}
	if s := strings.TrimSpace(n.Settings.Notes); s != "" {
		return s
	}
	if d, ok := defaultTool(n); ok && d.Description != "" {
		return d.Description
	}
	if t := nodeTypes[n.Type]; t != nil {
		return n.Name + ": " + t.Spec().Description
	}
	return n.Name
}

// toolSchema is a tool node's inputs as a JSON schema.
func toolSchema(n *Node) map[string]any {
	props := map[string]any{}
	required := []string{}
	var inputs []ToolInput
	if n.Settings.Tool != nil {
		inputs = n.Settings.Tool.Inputs
	}
	if d, ok := defaultTool(n); ok && len(inputs) == 0 {
		inputs = d.Inputs
	}
	for _, in := range inputs {
		p := map[string]any{"type": in.Type}
		if in.Description != "" {
			p["description"] = in.Description
		}
		if in.Type == "array" {
			p["items"] = map[string]any{}
		}
		props[in.Name] = p
		if in.Required {
			required = append(required, in.Name)
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

// checkToolInput checks a model's arguments against a tool's schema: the
// required ones are there and each has its type. Streamed arguments may
// arrive cut short, so nothing runs on arguments that do not fit.
func checkToolInput(schema map[string]any, raw json.RawMessage) (map[string]any, error) {
	in := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, errors.New("the arguments are not a JSON object")
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for _, k := range llm.Required(schema) {
		if v, ok := in[k]; !ok || v == nil {
			return nil, fmt.Errorf("%s is required", k)
		}
	}
	for k, v := range in {
		p, ok := props[k].(map[string]any)
		if !ok {
			continue
		}
		want, _ := p["type"].(string)
		if !jsonTypeIs(v, want) {
			return nil, fmt.Errorf("%s should be %s", k, want)
		}
	}
	return in, nil
}

func jsonTypeIs(v any, want string) bool {
	switch want {
	case "", "any":
		return true
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	}
	return true
}

// agentTool is a tool an agent offers the model.
type agentTool struct {
	llm.Tool
	node *Node
	// mcp is the MCP server the tool is on, for MCP Client nodes.
	mcp *mcpSession
	// remote is the tool's name on the MCP server; readOnly says the
	// server marks it as one that changes nothing.
	remote   string
	readOnly bool
}

// maxToolResult is the default cap on what one tool call gives back.
const maxToolResult = 64 << 10

// toolOutcome is one tool call's result for the model.
type toolOutcome struct {
	text    string
	isError bool
	// declined says a person declined the call.
	declined bool
}

// runTool runs a tool node for one call: as a copy of the run whose
// records are below the agent's path, with the agent's item as input
// and the call's arguments as $tool.input. A failure is the model's to
// read, not the run's; only a wait (an approval) stops the agent.
func (r *graphRun) runTool(ctx context.Context, agent *NodeCall, t agentTool, callID string, input map[string]any, limit int, resumed bool) (toolOutcome, error) {
	base := strings.TrimPrefix(agent.Path, r.prefix) + ">"
	if agent.perItem {
		base = strings.TrimPrefix(agent.Path, r.prefix) + fmt.Sprintf("[%d]>", agent.Index)
	}
	path := r.prefix + base + t.node.ID
	// An earlier call keeps its record; the call a resumed run waited on
	// runs again in its own.
	if rec := r.recAt(path); rec != nil && !resumed {
		r.archive(path)
	}
	tr := *r
	tr.toolBase, tr.toolCall = base, r.callKey(callID)
	tr.extra = map[string]any{"$tool": map[string]any{"name": t.Name, "input": input, "callId": callID, "remote": t.remote}}
	var item Item
	if in := agent.input0(); len(in) > 0 {
		item = cloneItem(in[0])
	} else {
		item = Item{JSON: map[string]any{}}
	}
	err := tr.runNode(ctx, t.node, [][]Item{{item}}, 0)
	if errors.Is(err, errSuspended) {
		return toolOutcome{}, err
	}
	if ctx.Err() != nil {
		return toolOutcome{}, ctx.Err()
	}
	rec := r.recAt(path)
	if err != nil || rec == nil {
		msg := "the tool failed"
		if err != nil {
			msg = err.Error()
		}
		return toolOutcome{text: msg, isError: true}, nil
	}
	var out []any
	for _, items := range rec.outputs {
		for _, it := range items {
			out = append(out, it.JSON)
		}
	}
	var v any = out
	if len(out) == 1 {
		v = out[0]
		if m, ok := v.(map[string]any); ok && t.node.Type == agentType {
			// The calling agent reads the reply, not how it came about.
			reply := map[string]any{"output": m["output"]}
			if j, ok := m["json"]; ok {
				reply = map[string]any{"json": j}
			}
			if s, ok := m["sources"]; ok {
				reply["sources"] = s
			}
			v = reply
		}
	}
	b, _ := json.Marshal(v)
	return toolOutcome{text: clipResult(string(b), limit)}, nil
}

// callKey names a tool call within the run: an agent's that is itself a
// tool is below the call that runs it.
func (r *graphRun) callKey(callID string) string {
	if r.toolCall != "" {
		return r.toolCall + "/" + callID
	}
	return callID
}

// defaultTool is what an agent takes as another agent's tool.
func (agentNode) defaultTool(n *Node) ToolSettings {
	return ToolSettings{Description: n.Name + ": an AI agent that works on one task with tools of its own and replies with the result. It sees only the task you write.",
		Inputs: []ToolInput{{Name: "task", Type: "string", Required: true, Description: "What to do, with everything the agent needs to know"}}}
}

// recAt is a copy of the record at a path.
func (r *graphRun) recAt(path string) *nodeRec {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if n := r.store.recs[path]; n != nil {
		c := *n
		return &c
	}
	return nil
}

// clipResult cuts a tool result to limit bytes, saying so.
func clipResult(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n[cut: the tool gave %d bytes; this is the first %d]", len(s), cut)
}

// declined is what the model reads for a call a person declined.
const declined = "The operator declined this call. Do not try it again; carry on without it or explain what you could not do."

// PermitApproval decides who else may answer a Flow approval, after the
// approvals module's own checks. An AI Agent's tool call runs with the
// run owner's rights, so its approver must hold them too (M-5): run access
// to the Flow (so not a Viewer), the administrator role when the run acts
// as an administrator, and not be who started the run.
func (m *Module) PermitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	if !strings.Contains(a.Key, "#tool:") {
		return true, ""
	}
	if u.ID == a.StarterID() {
		return false, "You started this run; someone else must approve its tool calls"
	}
	if level, _ := workspaces.ItemLevel(ctx, m.DB, u, "flow", a.SourceID); level < 2 {
		return false, "Only people who may run this Flow may approve its tool calls"
	}
	var ownerAdmin bool
	_ = m.DB.QueryRow(ctx, `SELECT role='admin' FROM users WHERE id::text=$1`, a.StarterID()).Scan(&ownerAdmin)
	if ownerAdmin && u.Role != "admin" {
		return false, "This run acts as an administrator, so only an administrator may approve its tool calls"
	}
	return true, ""
}

// approveTool asks a person before a tool call that requires approval:
// approved goes on, declined tells the model, waiting suspends the run.
func (r *graphRun) approveTool(ctx context.Context, agent *NodeCall, t agentTool, callID string, input map[string]any) (bool, error) {
	if r.m.Approvals == nil {
		return false, errors.New("this tool requires approval, and approvals are unavailable")
	}
	args, _ := json.MarshalIndent(input, "", "  ")
	desc := fmt.Sprintf("The AI Agent **%s** of Flow **%s** wants to call the tool **%s** (%s) with:\n\n```json\n%s\n```\n\nRun %s.",
		agent.Node.Name, r.p.Name, t.Name, t.node.Name, clipResult(string(args), 8000), r.id)
	a, err := r.m.Approvals.Open(ctx, approvals.Request{
		WorkspaceID: r.p.WorkspaceID, Kind: "flow", RunID: r.id, Key: agent.Path + "#tool:" + r.callKey(callID), SourceID: r.p.FlowID, SourceName: r.p.Name,
		Title: fmt.Sprintf("Approve %s's call to %s", agent.Node.Name, t.Name), Description: desc, RequireAuth: true,
		// Whoever triggered the run (and so may have written the prompt)
		// cannot approve its tools; PermitApproval says who else can.
		DisallowSelf: true,
		Timeout:      24 * time.Hour, StartedBy: r.actor,
	})
	if err != nil {
		return false, err
	}
	switch a.State {
	case "waiting":
		r.note(agent.Path, "waiting for approval of "+t.Name)
		r.logf("%s: waiting for approval to call %s.", agent.Node.Name, t.Name)
		agent.event(map[string]any{"type": "approval", "tool": t.Name, "approvalId": a.ID})
		return false, errSuspended
	case "approved":
		r.logf("%s: %s approved the call to %s.", agent.Node.Name, a.Responder, t.Name)
		return true, nil
	}
	r.logf("%s: the call to %s was not approved: %s.", agent.Node.Name, t.Name, a.Failure())
	return false, nil
}
