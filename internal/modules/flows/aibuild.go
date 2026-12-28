package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// Build with AI (docs/FLOWS-AI.md) drafts a graph from a description,
// changes one, or fixes one node, with a model the workspace's own
// Credential reaches. The model reads a compact index of node types, asks
// for a type's full parameters with node_type, and answers through
// propose_graph, whose result is the same check Save makes; it gets
// maxBuildChecks tries to fix what the check finds. The proposal is
// streamed back for review: nothing is saved here.

const (
	defaultBuildModel = "claude-opus-5-5"
	maxBuildRounds    = 8
	maxBuildChecks    = 3
	maxBuildPrompt    = 8000
	maxBuildHistory   = 20
	maxFixItems       = 3
	maxFixItemBytes   = 8 << 10
)

func (m *Module) registerBuild(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/flows/ai/build", m.build)
}

// BuildInput asks for a proposal. Mode is create, change or fix; fix
// names the Node, and may give its last Error and up to three input Items.
type BuildInput struct {
	WorkspaceID string           `json:"workspaceId"`
	FlowID      string           `json:"flowId"`
	Name        string           `json:"name"`
	Credential  string           `json:"credential"`
	Model       string           `json:"model"`
	Effort      string           `json:"effort"`
	Mode        string           `json:"mode"`
	Prompt      string           `json:"prompt"`
	Graph       *Graph           `json:"graph"`
	Node        string           `json:"node"`
	Error       string           `json:"error"`
	Items       []map[string]any `json:"items"`
	History     []BuildTurn      `json:"history"`
}

// BuildTurn is an earlier turn of the conversation: what was asked, or
// the summary of what was proposed.
type BuildTurn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// BuildProposal is what the model proposes.
type BuildProposal struct {
	Graph    Graph          `json:"graph"`
	Summary  string         `json:"summary"`
	Changes  []BuildChange  `json:"changes"`
	Problems []string       `json:"problems"`
	Checks   int            `json:"checks"`
	Usage    map[string]any `json:"usage"`
}

// BuildChange is one node the proposal adds, changes or removes.
type BuildChange struct {
	Kind   string   `json:"kind"`
	Node   string   `json:"node"`
	Name   string   `json:"name"`
	Fields []string `json:"fields,omitempty"`
}

// buildRef is a Credential the person may use, as the model sees it.
type buildRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

const buildSystem = `You design automations ("Flows") for WeManageIt, an infrastructure management platform. A Flow is a graph of nodes joined by edges; items (JSON objects) flow along the edges.

Graph format:
- nodes: [{id, name, type, parameters, credentials, settings}]. id is lower snake case and stable; name is short, unique and in Title Case ("Post to Slack"); type is a node type from the index below. parameters follow the type's parameters (call node_type to read them before using a type you have not read yet). credentials map a type's credential slot to a Credential ID from the workspace's list, or are left out when none fits.
- edges: [{source, sourceHandle, target, targetHandle}]. Handles are the type's output and input names; leave them empty for the first one. An AI Agent's tools hang from its "tools" output, each on the tool node's "tool" input.
- settings are optional: {onError: "stop"|"continue"|"errorOutput", retry: {attempts, seconds}, notes, tool: {name, description, requireApproval}}.
- Expressions go in string parameters as {{ ... }}: {{ $json.field }} is the current item's field, {{ $("Node Name").item.json.field }} another node's, {{ $now }} the time.

Rules:
- Every Flow starts with exactly one trigger node (a type marked trigger).
- Keep the person's existing nodes, IDs, names and settings unless the request changes them. When asked to change a Flow, return the whole graph.
- Use WeManageIt nodes for WeManageIt's own objects (Stacks, Servers, Actions, Procedures, Incidents, Alerts) and turn on Require Approval for agent tools that change infrastructure.
- Never put secrets, keys or passwords in parameters: they belong in Credentials.
- Answer only by calling propose_graph with the whole graph and a one or two sentence summary of what it does or what changed. If its result lists problems, fix them and call it again.`

const fixSystem = `

You are fixing one node. Change only that node's parameters, credentials and settings; return the rest of the graph exactly as it is.`

var buildTools = []llm.Tool{
	{Name: "node_type", Description: "Reads a node type's full description: its parameters with their types, options and defaults, its credential slots, and its input and output handles.",
		Schema: map[string]any{"type": "object", "required": []string{"type"}, "additionalProperties": false,
			"properties": map[string]any{"type": map[string]any{"type": "string", "description": "A node type from the index, such as core.http"}}}},
	{Name: "propose_graph", Description: "Proposes the whole graph for the person to review. The result is the check Save makes: OK, or the problems to fix.",
		Schema: map[string]any{"type": "object", "required": []string{"summary", "nodes", "edges"}, "additionalProperties": false,
			"properties": map[string]any{
				"summary": map[string]any{"type": "string", "description": "One or two sentences: what the Flow does, or what changed"},
				"nodes": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"id", "name", "type"},
					"properties": map[string]any{"id": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}, "type": map[string]any{"type": "string"},
						"parameters": map[string]any{"type": "object"}, "credentials": map[string]any{"type": "object"}, "settings": map[string]any{"type": "object"}}}},
				"edges": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"source", "target"},
					"properties": map[string]any{"source": map[string]any{"type": "string"}, "sourceHandle": map[string]any{"type": "string"},
						"target": map[string]any{"type": "string"}, "targetHandle": map[string]any{"type": "string"}}}},
			}}},
}

// nodeIndex is one line per node type, in a stable order so it caches.
func nodeIndex() string {
	var b strings.Builder
	for _, s := range NodeTypes() {
		desc := s.Description
		if i := strings.Index(desc, ". "); i > 0 {
			desc = desc[:i+1]
		}
		trigger := ""
		if s.Trigger {
			trigger = ", trigger"
		}
		fmt.Fprintf(&b, "- %s: %s (%s%s). %s\n", s.Type, s.Title, s.Group, trigger, desc)
	}
	return b.String()
}

// nodeTypeText is node_type's answer for a type.
func nodeTypeText(typ string) (string, bool) {
	t := typeOf(typ)
	if t == nil {
		return "There is no node type " + typ + ". Use one from the index.", false
	}
	s := t.Spec()
	in, out := ports(&Node{Type: typ, Parameters: map[string]any{}})
	b, _ := json.Marshal(map[string]any{"type": s.Type, "title": s.Title, "description": s.Description, "trigger": s.Trigger,
		"parameters": s.Parameters, "credentials": s.Credentials, "operations": s.Operations, "inputs": in, "outputs": out})
	return string(b), true
}

var buildEfforts = []string{"", "low", "medium", "high", "xhigh", "max"}

// sse writes server-sent events.
type sse struct {
	w http.ResponseWriter
	f http.Flusher
}

func (s *sse) send(event string, data any) {
	b, _ := json.Marshal(data)
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, b)
	if s.f != nil {
		s.f.Flush()
	}
}

func (m *Module) build(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BuildInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.mayEdit(w, r, &in.WorkspaceID, in.FlowID) {
		return
	}
	ctx := r.Context()
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.Mode == "" {
		in.Mode = "change"
	}
	if !slices.Contains([]string{"create", "change", "fix"}, in.Mode) {
		platform.Error(w, 400, "mode is create, change or fix")
		return
	}
	if in.Prompt == "" && in.Mode != "fix" || utf8.RuneCountInString(in.Prompt) > maxBuildPrompt {
		platform.Error(w, 400, fmt.Sprintf("Describe what you want, in at most %d characters", maxBuildPrompt))
		return
	}
	if len(in.History) > maxBuildHistory {
		in.History = in.History[len(in.History)-maxBuildHistory:]
	}
	if !slices.Contains(buildEfforts, in.Effort) {
		platform.Error(w, 400, "effort is low, medium, high, xhigh or max")
		return
	}
	if in.Credential == "" {
		platform.Error(w, 400, "Choose a model Credential")
		return
	}
	current := Graph{Nodes: []Node{}, Edges: []Edge{}}
	if in.Graph != nil {
		current = *in.Graph
	}
	if in.Mode == "create" {
		current = Graph{Nodes: []Node{}, Edges: []Edge{}, Settings: current.Settings}
	}
	var fixing *Node
	if in.Mode == "fix" {
		if fixing = current.node(in.Node); fixing == nil {
			platform.Error(w, 400, "Choose the node to fix")
			return
		}
		if len(in.Items) > maxFixItems {
			in.Items = in.Items[:maxFixItems]
		}
		if b, _ := json.Marshal(in.Items); len(b) > maxFixItemBytes {
			platform.Error(w, 400, "Send at most 8 KB of input items")
			return
		}
	}
	name := strings.TrimSpace(in.Name)
	if in.FlowID != "" {
		if f, err := m.load(ctx, "", in.FlowID); err == nil {
			name = f.Name
		}
	}
	if name == "" {
		name = "Unsaved Flow"
	}
	u := platform.CurrentUser(r)
	use := credentials.Use{Workspace: in.WorkspaceID, UserID: u.ID, Flow: name, Node: "Build with AI", Credential: in.Credential}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = defaultBuildModel
	}
	am, err := m.useModel(ctx, use, model)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Effort == "" && am.api == "anthropic" {
		in.Effort = "high"
	}
	refs := m.buildRefs(ctx, u, in.WorkspaceID)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	f, _ := w.(http.Flusher)
	out := &sse{w: w, f: f}
	tally := &aiTally{}
	prop, err := m.buildLoop(ctx, in, current, fixing, refs, am, tally, out)
	if m.Credentials != nil {
		m.Credentials.Done(context.WithoutCancel(ctx), use, err)
	}
	outcome := "success"
	details := map[string]any{"mode": in.Mode, "flow": name, "provider": am.provider, "model": am.name}
	maps.Copy(details, tally.usageJSON())
	if err != nil {
		outcome = "failure"
		details["error"] = err.Error()
		out.send("error", map[string]any{"error": err.Error()})
	} else {
		details["checks"], details["problems"] = prop.Checks, len(prop.Problems)
		prop.Usage = tally.usageJSON()
		out.send("proposal", prop)
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "ai.build",
		Resource: orName(in.FlowID, in.WorkspaceID), Outcome: outcome, Details: details})
}

// buildRefs are the Credentials the person may use in the workspace,
// through Core's own API as them. Without WMI there are none.
func (m *Module) buildRefs(ctx context.Context, u platform.User, workspace string) []buildRef {
	out := []buildRef{}
	if m.WMI == nil || m.WMI.API == nil {
		return out
	}
	req, err := http.NewRequestWithContext(wmiContext(ctx, u), http.MethodGet, "http://core/api/credentials?workspaceId="+url.QueryEscape(workspace), nil)
	if err != nil {
		return out
	}
	rec := httptest.NewRecorder()
	m.WMI.API.ServeHTTP(rec, req)
	if rec.Code != 200 {
		return out
	}
	var list struct {
		Credentials []struct {
			buildRef
			Access string `json:"access"`
		} `json:"credentials"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, c := range list.Credentials {
		if c.Access != "read" {
			out = append(out, c.buildRef)
		}
	}
	return out
}

// buildContext is the first message: the workspace's Credentials, the
// graph as it is, and for a fix the node, its error and items.
func buildContext(in BuildInput, current Graph, fixing *Node, refs []buildRef) string {
	var b strings.Builder
	if refs == nil {
		refs = []buildRef{}
	}
	rb, _ := json.Marshal(refs)
	fmt.Fprintf(&b, "Credentials the person may use (id, name, type):\n%s\n\n", rb)
	if len(current.Nodes) == 0 {
		b.WriteString("The Flow is empty.\n")
	} else {
		g := struct {
			Nodes []Node `json:"nodes"`
			Edges []Edge `json:"edges"`
		}{current.Nodes, current.Edges}
		gb, _ := json.Marshal(g)
		fmt.Fprintf(&b, "The Flow's graph now:\n%s\n", gb)
	}
	if fixing != nil {
		fmt.Fprintf(&b, "\nFix the node %q (id %s).", fixing.Name, fixing.ID)
		if e := strings.TrimSpace(in.Error); e != "" {
			fmt.Fprintf(&b, " Its last run failed with:\n%s\n", clipResult(e, 4000))
		}
		if len(in.Items) > 0 {
			ib, _ := json.Marshal(in.Items)
			fmt.Fprintf(&b, "\nIts input items were:\n%s\n", ib)
		}
	}
	return b.String()
}

// buildLoop asks the model until it proposes a graph that passes the
// check, or runs out of checks (the last proposal is returned with its
// problems) or rounds.
func (m *Module) buildLoop(ctx context.Context, in BuildInput, current Graph, fixing *Node, refs []buildRef, am *aiModel, tally *aiTally, out *sse) (*BuildProposal, error) {
	system := buildSystem
	if fixing != nil {
		system += fixSystem
	}
	system += "\n\nNode types:\n" + nodeIndex()
	msgs := []llm.Message{}
	first := buildContext(in, current, fixing, refs)
	for i, t := range in.History {
		role := "user"
		if t.Role == "assistant" {
			role = "assistant"
		}
		text := strings.TrimSpace(t.Text)
		if text == "" {
			continue
		}
		if i == 0 && role == "user" {
			text = first + "\n" + text
			first = ""
		}
		msgs = append(msgs, llm.Text(role, text))
	}
	ask := in.Prompt
	if ask == "" {
		ask = "Fix this node."
	}
	if first != "" {
		ask = first + "\n" + ask
	}
	msgs = append(msgs, llm.Text("user", ask))
	if msgs[0].Role != "user" {
		msgs = append([]llm.Message{llm.Text("user", first)}, msgs...)
	}
	checks := 0
	var last *BuildProposal
	for round := 0; round < maxBuildRounds; round++ {
		req := llm.Request{Model: am.name, System: system, Messages: msgs, Tools: buildTools, MaxTokens: 32000, Effort: in.Effort,
			Stream: true, OnText: func(s string) { out.send("text", map[string]any{"text": s}) }}
		res, err := m.modelCall(ctx, in.WorkspaceID, in.FlowID, am, req, tally, nil)
		if err != nil {
			return nil, err
		}
		if res.StopReason == llm.StopRefusal {
			return nil, fmt.Errorf("the model declined this request")
		}
		msgs = append(msgs, res.Message)
		calls := res.Message.ToolCalls()
		if len(calls) == 0 {
			if last != nil {
				return last, nil
			}
			if res.StopReason == llm.StopMaxTokens {
				return nil, fmt.Errorf("the model ran out of room before proposing a graph; ask for less at once")
			}
			return nil, fmt.Errorf("the model answered without proposing a graph: %s", clipResult(strings.TrimSpace(res.Message.TextOf()), 400))
		}
		results := llm.Message{Role: "user"}
		for _, call := range calls {
			text, isErr := "", false
			switch call.Name {
			case "node_type":
				var a struct {
					Type string `json:"type"`
				}
				_ = json.Unmarshal(call.Input, &a)
				var ok bool
				text, ok = nodeTypeText(a.Type)
				isErr = !ok
			case "propose_graph":
				checks++
				prop, err := m.proposal(ctx, in, current, fixing, refs, call.Input)
				out.send("check", map[string]any{"check": checks, "problems": len(prop.Problems)})
				if err != nil {
					text, isErr = err.Error(), true
					break
				}
				prop.Checks = checks
				last = prop
				if len(prop.Problems) == 0 || checks >= maxBuildChecks {
					return prop, nil
				}
				text, isErr = "The check found problems; fix them and call propose_graph again:\n- "+strings.Join(prop.Problems, "\n- "), true
			default:
				text, isErr = "There is no tool called "+call.Name+".", true
			}
			results.Content = append(results.Content, llm.Part{Type: llm.PartToolResult, ToolUseID: call.ID, Text: text, IsError: isErr})
		}
		msgs = append(msgs, results)
	}
	if last != nil {
		return last, nil
	}
	return nil, fmt.Errorf("the model did not propose a graph within %d rounds", maxBuildRounds)
}

// proposedGraph is propose_graph's input.
type proposedGraph struct {
	Summary string `json:"summary"`
	Nodes   []Node `json:"nodes"`
	Edges   []Edge `json:"edges"`
}

var idUnsafe = regexp.MustCompile(`[^a-z0-9_]+`)

// cleanID makes a node ID the engine takes: lower snake case, starting
// with a letter, at most 64 characters.
func cleanID(id string) string {
	id = strings.Trim(idUnsafe.ReplaceAllString(strings.ToLower(id), "_"), "_")
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		id = "n_" + id
	}
	if len(id) > 60 {
		id = id[:60]
	}
	return id
}

// proposal turns propose_graph's input into a graph on top of the current
// one, and checks it as Save does.
func (m *Module) proposal(ctx context.Context, in BuildInput, current Graph, fixing *Node, refs []buildRef, raw json.RawMessage) (*BuildProposal, error) {
	var p proposedGraph
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("propose_graph needs {summary, nodes, edges}: %v", err)
	}
	g, err := mergeProposal(current, fixing, p, refs)
	if err != nil {
		return nil, err
	}
	prop := &BuildProposal{Graph: g, Summary: strings.TrimSpace(p.Summary), Changes: graphChanges(current, g), Problems: []string{}}
	if _, err := m.planInput(ctx, in.WorkspaceID, in.FlowID, "check", KindGraph, OpenFlow{}, &g, nil, false); err != nil {
		prop.Problems = problems(err)
	}
	return prop, nil
}

// mergeProposal builds the proposed graph: IDs made valid and unique,
// positions kept for existing nodes and placed for new ones, Credentials
// kept only when the person may use them in that slot, and the current
// graph's own settings, notes, groups and pinned data kept. A fix takes
// only the fixed node's parameters, credentials and settings.
func mergeProposal(current Graph, fixing *Node, p proposedGraph, refs []buildRef) (Graph, error) {
	if len(p.Nodes) == 0 {
		return Graph{}, fmt.Errorf("propose at least a trigger node")
	}
	if len(p.Nodes) > 200 {
		return Graph{}, fmt.Errorf("propose at most 200 nodes")
	}
	usable := map[string]string{}
	for _, c := range refs {
		usable[c.ID] = c.Type
	}
	keepCreds := func(n *Node) {
		spec := specOf(n.Type)
		for slot, id := range n.Credentials {
			ok := false
			for _, cs := range spec.Credentials {
				if cs.Name == slot && usable[id] != "" && (len(cs.Types) == 0 || slices.Contains(cs.Types, usable[id])) {
					ok = true
				}
			}
			if !ok {
				delete(n.Credentials, slot)
			}
		}
		if len(n.Credentials) == 0 {
			n.Credentials = nil
		}
	}
	if fixing != nil {
		g := cloneGraph(current)
		for _, n := range p.Nodes {
			if n.ID != fixing.ID {
				continue
			}
			x := g.node(fixing.ID)
			x.Parameters, x.Settings = n.Parameters, n.Settings
			if n.Credentials != nil {
				creds := maps.Clone(n.Credentials)
				x.Credentials = creds
				keepCreds(x)
				for slot, id := range fixing.Credentials {
					if _, ok := x.Credentials[slot]; !ok {
						if x.Credentials == nil {
							x.Credentials = map[string]string{}
						}
						x.Credentials[slot] = id
					}
				}
			}
			return g, nil
		}
		return Graph{}, fmt.Errorf("return the node %s (id %s) in the graph", fixing.Name, fixing.ID)
	}
	g := Graph{Summary: current.Summary, Description: current.Description, Schema: current.Schema, Settings: current.Settings,
		Notes: current.Notes, Nodes: []Node{}, Edges: []Edge{}}
	ids := map[string]string{}
	taken := map[string]bool{}
	names := map[string]bool{}
	for _, n := range p.Nodes {
		id := cleanID(n.ID)
		if current.node(n.ID) != nil {
			id = n.ID
		}
		for base, i := id, 2; taken[id]; i++ {
			id = fmt.Sprintf("%s_%d", base, i)
		}
		taken[id] = true
		ids[n.ID] = id
		n.ID = id
		n.Name = strings.TrimSpace(n.Name)
		if n.Name == "" {
			n.Name = specOf(n.Type).Title
		}
		for base, i := n.Name, 2; names[strings.ToLower(n.Name)]; i++ {
			n.Name = fmt.Sprintf("%s %d", base, i)
		}
		names[strings.ToLower(n.Name)] = true
		if old := current.node(id); old != nil {
			n.Position = old.Position
			if n.TypeVersion == 0 {
				n.TypeVersion = old.TypeVersion
			}
		} else {
			n.Position = [2]float64{}
		}
		if n.TypeVersion == 0 {
			n.TypeVersion = specOf(n.Type).Version
		}
		if n.Parameters == nil {
			n.Parameters = map[string]any{}
		}
		keepCreds(&n)
		g.Nodes = append(g.Nodes, n)
	}
	for i, e := range p.Edges {
		src, ok1 := ids[e.Source]
		tgt, ok2 := ids[e.Target]
		if !ok1 || !ok2 {
			return Graph{}, fmt.Errorf("edge %d joins a node that is not in the graph", i+1)
		}
		e.Source, e.Target = src, tgt
		e.ID = fmt.Sprintf("e_%s_%s_%d", src, tgt, i)
		g.Edges = append(g.Edges, e)
	}
	placeNew(&g, current)
	for _, grp := range current.Groups {
		keep := grp
		keep.Modules = slices.DeleteFunc(slices.Clone(grp.Modules), func(id string) bool { return g.node(id) == nil })
		if len(keep.Modules) > 0 {
			g.Groups = append(g.Groups, keep)
		}
	}
	for id, items := range current.PinData {
		if g.node(id) != nil {
			if g.PinData == nil {
				g.PinData = map[string][]Item{}
			}
			g.PinData[id] = items
		}
	}
	return g, nil
}

// placeNew puts each new node to the right of the node that feeds it, or
// in a column after the existing nodes; the Builder tidies them later.
func placeNew(g *Graph, current Graph) {
	placed := map[string]bool{}
	maxX := 0.0
	for _, n := range g.Nodes {
		if current.node(n.ID) != nil {
			placed[n.ID] = true
			maxX = max(maxX, n.Position[0])
		}
	}
	free := len(current.Nodes) == 0
	row := map[float64]int{}
	for pass := 0; pass < len(g.Nodes); pass++ {
		moved := false
		for i := range g.Nodes {
			n := &g.Nodes[i]
			if placed[n.ID] {
				continue
			}
			var from *Node
			for _, e := range g.Edges {
				if e.Target == n.ID && placed[e.Source] {
					from = g.node(e.Source)
					break
				}
			}
			switch {
			case from != nil:
				x := from.Position[0] + 260
				n.Position = [2]float64{x, from.Position[1] + float64(row[x])*140}
				row[x]++
			case pass == 0 && free && len(placed) == 0:
				n.Position = [2]float64{0, 0}
			default:
				continue
			}
			placed[n.ID], moved = true, true
		}
		if !moved {
			break
		}
	}
	for i := range g.Nodes {
		if n := &g.Nodes[i]; !placed[n.ID] {
			x := maxX + 260
			n.Position = [2]float64{x, float64(row[x]) * 140}
			row[x]++
		}
	}
}

func cloneGraph(g Graph) Graph {
	b, _ := json.Marshal(g)
	var out Graph
	_ = json.NewDecoder(bytes.NewReader(b)).Decode(&out)
	return out
}

// graphChanges lists the nodes a proposal adds, changes or removes.
func graphChanges(before, after Graph) []BuildChange {
	out := []BuildChange{}
	for _, n := range after.Nodes {
		old := before.node(n.ID)
		if old == nil {
			out = append(out, BuildChange{Kind: "added", Node: n.ID, Name: n.Name})
			continue
		}
		var fields []string
		if old.Name != n.Name {
			fields = append(fields, "name")
		}
		if old.Type != n.Type {
			fields = append(fields, "type")
		}
		keys := map[string]bool{}
		for k := range old.Parameters {
			keys[k] = true
		}
		for k := range n.Parameters {
			keys[k] = true
		}
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			if !reflect.DeepEqual(normJSON(old.Parameters[k]), normJSON(n.Parameters[k])) {
				fields = append(fields, k)
			}
		}
		if !reflect.DeepEqual(old.Credentials, n.Credentials) && (len(old.Credentials) > 0 || len(n.Credentials) > 0) {
			fields = append(fields, "credentials")
		}
		if !reflect.DeepEqual(normJSON(old.Settings), normJSON(n.Settings)) {
			fields = append(fields, "settings")
		}
		if len(fields) > 0 {
			out = append(out, BuildChange{Kind: "changed", Node: n.ID, Name: n.Name, Fields: fields})
		}
	}
	for _, n := range before.Nodes {
		if after.node(n.ID) == nil {
			out = append(out, BuildChange{Kind: "removed", Node: n.ID, Name: n.Name})
		}
	}
	return out
}
