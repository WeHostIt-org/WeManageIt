package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/routes"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A graph run schedules nodes as their inputs arrive: a node runs once
// every node before it has finished or been skipped, if items reached it.
// Data and flow-control nodes run here in Core; Action and Code nodes run
// as child executions. Each node's run is recorded in flow_node_runs with
// its output items, which is also all a resumed run needs: the graph and
// the finished nodes' outputs say what runs next.

// nodeRec is a node's run: its record, and its output for the nodes after
// it.
type nodeRec struct {
	NodeRun
	outputs [][]Item
	// legacy is the raw value the node returned; itemLegacy, per input
	// item, a perItem node's.
	legacy     any
	hasLegacy  bool
	itemLegacy map[int]any
	// loop is a loop node's progress.
	loop  *loopState
	size  int
	dirty bool
}

// done says the node has finished: the nodes after it may run.
func (n *nodeRec) done() bool { return finalNode[n.State] }

// finalNode are the node states a resumed run keeps.
var finalNode = map[string]bool{"succeeded": true, "skipped": true, "pinned": true, "continued": true}

// graphStore is what a run and the sub-Flow graphs inside it share.
type graphStore struct {
	mu      sync.Mutex
	recs    map[string]*nodeRec
	size    int
	stage   int
	resume  any
	secrets []string
	// openflow runs OpenFlow sub-Flows; its step records are the run's
	// steps.
	openflow *run
	// exprTime is the run's expression time; vars its $vars, loaded once.
	exprTime ExprBudget
	varsOnce sync.Once
	vars     map[string]any
	// passes are the next run_index of nodes inside loops, by path.
	passes map[string]int
	// resumeURL resumes the run's webhook waits (waits.go).
	resumeURL string
	// response is a Respond to Webhook node's response, in runs held in
	// memory (triggers.go).
	response *routes.Response
	// mcp are the run's MCP sessions, by MCP Client node path (aimcp.go).
	mcp map[string]*mcpSession
	// binary counts the files the run writes, for its limit.
	binary runBinary
}

// graphRun runs one graph: the Flow's, or a sub-Flow's inside it.
type graphRun struct {
	m      *Module
	p      plan
	g      *Graph
	prefix string // "" for the Flow; "node>" inside sub-Flow node node
	dest   string // the node a test run stops at; "" runs everything
	id     string // the run (its first execution)
	parent string // this execution
	actor  platform.User
	out    io.Writer
	input  map[string]any
	store  *graphStore
	links  func(path string) map[string]any
	byID   map[string]*Node
	byName map[string]*Node
	ins    map[string][]Edge
	outs   map[string][]Edge
	logMu  *sync.Mutex
	// tools are each AI Agent's tool nodes, which run only when it calls
	// them (aitools.go).
	tools map[string][]string
	// toolBase, toolCall and extra are set on the copy of the run that
	// runs one tool call: its nodes' records are below the agent's path,
	// and their expressions see $tool.
	toolBase string
	toolCall string
	extra    map[string]any
}

func newGraphRun(m *Module, p plan, g *Graph, prefix string, input map[string]any, store *graphStore) *graphRun {
	r := &graphRun{m: m, p: p, g: g, prefix: prefix, input: input, store: store,
		byID: map[string]*Node{}, byName: map[string]*Node{}, ins: map[string][]Edge{}, outs: map[string][]Edge{}, tools: map[string][]string{}}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		r.byID[n.ID], r.byName[n.Name] = n, n
	}
	for _, e := range g.Edges {
		if isToolEdge(r.byID, e) {
			r.tools[e.Source] = append(r.tools[e.Source], e.Target)
			continue
		}
		r.ins[e.Target] = append(r.ins[e.Target], e)
		r.outs[e.Source] = append(r.outs[e.Source], e)
	}
	return r
}

// pathOf is where a node's record is kept: below the agent whose tool
// call runs it, if one does.
func (r *graphRun) pathOf(n *Node) string { return r.prefix + r.toolBase + n.ID }

// child is a run of a sub-Flow graph inside this run.
func (r *graphRun) child(g *Graph, prefix string, input map[string]any) *graphRun {
	c := newGraphRun(r.m, r.p, g, prefix, input, r.store)
	c.id, c.parent, c.actor, c.out, c.links, c.logMu = r.id, r.parent, r.actor, r.out, r.links, r.logMu
	return c
}

func (r *graphRun) logf(format string, args ...any) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	fmt.Fprintf(r.out, format+"\n", args...)
}

// rec is a copy of a node's record, safe to read while nodes run.
func (r *graphRun) rec(id string) *nodeRec {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	n := r.store.recs[r.prefix+id]
	if n == nil {
		return nil
	}
	c := *n
	return &c
}

// change updates a node's record.
func (r *graphRun) change(path string, fn func(n *nodeRec)) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if n := r.store.recs[path]; n != nil {
		fn(n)
		n.dirty = true
	}
}

func (r *graphRun) note(path, note string) { r.change(path, func(n *nodeRec) { n.Note = note }) }

// startTrigger is the trigger a run starts at: the one its payload names,
// or the first Start.
func startTrigger(g *Graph, named string) *Node {
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if named != "" && n.ID == named {
			return n
		}
	}
	for i := range g.Nodes {
		if g.Nodes[i].Type == "trigger.manual" {
			return &g.Nodes[i]
		}
	}
	// A Flow started only by requests is run from its first such trigger,
	// as in test runs with pinned data.
	for i := range g.Nodes {
		if t := g.Nodes[i].Type; t == "trigger.webhook" || t == "trigger.form" || t == chatType || t == scheduleType {
			return &g.Nodes[i]
		}
	}
	return nil
}

// execute runs the graph from a trigger with its item, until no node can
// run. A node waiting for an approval leaves errSuspended once the others
// have finished; a failure stops the rest.
func (r *graphRun) execute(ctx context.Context, start *Node, item Item) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type finished struct {
		id  string
		err error
	}
	results := make(chan finished)
	running := map[string]bool{}
	resolved := map[string]bool{}
	var queue []string
	suspended := false
	var failure error
	// Only what the trigger reaches runs: a failure handler's nodes run
	// on their own pass.
	reach := downstream(r.g, start.ID)
	// A test run to a node runs only what that node depends on.
	if r.dest != "" {
		up := upstream(r.g, r.dest)
		for id := range reach {
			if !up[id] {
				delete(reach, id)
			}
		}
	}
	// Finished nodes (a resumed run's, or a restarted run's earlier ones)
	// keep their outputs.
	for _, n := range r.g.Nodes {
		if rec := r.rec(n.ID); rec != nil && rec.done() {
			resolved[n.ID] = true
		}
	}
	// Triggers that did not start the run send nothing.
	for _, n := range r.g.Nodes {
		if typeOf(n.Type) != nil && typeOf(n.Type).Spec().Trigger && n.ID != start.ID {
			resolved[n.ID] = true
		}
	}
	launch := func(n *Node, inputs [][]Item, arrived int) {
		running[n.ID] = true
		go func() {
			err := r.runNode(ctx, n, inputs, arrived)
			results <- finished{n.ID, err}
		}()
	}
	ready := func(id string) bool {
		if !reach[id] || resolved[id] || running[id] || slices.Contains(queue, id) {
			return false
		}
		edges := r.ins[id]
		if len(edges) == 0 {
			return false
		}
		n := r.byID[id]
		if m, ok := typeOf(n.Type).(mergeNode); ok && m.firstArrives(n) {
			for _, e := range edges {
				if resolved[e.Source] && len(r.edgeItems(e)) > 0 {
					return true
				}
			}
		}
		for _, e := range edges {
			// A loop starts without what comes back; its done output
			// waits for the last pass.
			if isBackEdge(r.byID, e) {
				continue
			}
			if !resolved[e.Source] || (e.SourceHandle == "done" && r.byID[e.Source].Type == loopType && r.loopOpen(e.Source)) {
				return false
			}
		}
		return true
	}
	// passOver runs a loop node again once its body has finished a pass:
	// the next batch, or everything that came back on done.
	bodies := loopBodies(r.g, r.byID)
	passOver := func() {
		for id, body := range bodies {
			if !resolved[id] || running[id] || !r.loopOpen(id) {
				continue
			}
			idle := true
			for b := range body {
				if !resolved[b] || running[b] || slices.Contains(queue, b) || (r.byID[b].Type == loopType && r.loopOpen(b)) {
					idle = false
					break
				}
			}
			if !idle {
				continue
			}
			loop := r.byID[id]
			inputs, arrived := r.inputsOf(loop, resolved)
			if st := r.loopOf(r.prefix + id); st != nil && st.Pos < len(st.Items) {
				for b := range body {
					r.archive(r.prefix + b)
					delete(resolved, b)
				}
			}
			// The loop node keeps one record; its note says the pass.
			delete(resolved, id)
			launch(loop, inputs, arrived)
		}
	}
	parallelism := r.g.Settings.parallelism()
	pump := func() {
		for len(queue) > 0 && len(running) < parallelism && failure == nil && ctx.Err() == nil {
			id := queue[0]
			queue = queue[1:]
			n := r.byID[id]
			inputs, arrived := r.inputsOf(n, resolved)
			launch(n, inputs, arrived)
		}
	}
	if !resolved[start.ID] {
		launch(start, [][]Item{{item}}, 0)
	}
	for _, n := range r.g.Nodes {
		if ready(n.ID) {
			queue = append(queue, n.ID)
		}
	}
	pump()
	for len(running) > 0 {
		f := <-results
		delete(running, f.id)
		switch {
		case errors.Is(f.err, errSuspended):
			suspended = true
		case f.err != nil:
			if failure == nil {
				failure = f.err
				cancel()
			}
		default:
			resolved[f.id] = true
			for _, e := range r.outs[f.id] {
				if ready(e.Target) {
					queue = append(queue, e.Target)
				}
			}
			if failure == nil {
				passOver()
			}
		}
		pump()
	}
	if failure != nil {
		return failure
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if suspended {
		return errSuspended
	}
	return nil
}

// edgeItems are the items an edge carries: its source's output on its
// handle.
func (r *graphRun) edgeItems(e Edge) []Item {
	rec := r.rec(e.Source)
	if rec == nil {
		return nil
	}
	_, outs := ports(r.byID[e.Source])
	h := handleIndex(outs, e.SourceHandle)
	if h < 0 || h >= len(rec.outputs) {
		return nil
	}
	return rec.outputs[h]
}

// inputsOf gathers a node's inputs: on each handle, its edges' items in
// edge order. arrived is the first input with items.
func (r *graphRun) inputsOf(n *Node, resolved map[string]bool) ([][]Item, int) {
	ins, _ := ports(n)
	inputs := make([][]Item, len(ins))
	for h := range inputs {
		inputs[h] = []Item{}
	}
	arrived := -1
	for _, e := range r.ins[n.ID] {
		h := handleIndex(ins, e.TargetHandle)
		if h < 0 || !resolved[e.Source] {
			continue
		}
		items := r.edgeItems(e)
		inputs[h] = append(inputs[h], items...)
		if arrived < 0 && len(items) > 0 {
			arrived = h
		}
	}
	return inputs, arrived
}

// sourceOf finds where a node's input item came from: the node, its
// output handle and the item's index there.
func (r *graphRun) sourceOf(id string, port, index int) (string, int, int) {
	n := r.byID[id]
	if n == nil {
		return "", 0, 0
	}
	ins, _ := ports(n)
	for _, e := range r.ins[id] {
		if handleIndex(ins, e.TargetHandle) != port {
			continue
		}
		items := r.edgeItems(e)
		if index < len(items) {
			_, outs := ports(r.byID[e.Source])
			return e.Source, handleIndex(outs, e.SourceHandle), index
		}
		index -= len(items)
	}
	return "", 0, 0
}

// hop is a node an item descends from: the item's index on that node's
// output, and on its first input.
type hop struct {
	node    string
	handle  int
	out, in int
	hasIn   bool
}

// lineage follows an input item back through the nodes it came from, by
// the first item each was paired with.
func (r *graphRun) lineage(id string, index int) []hop {
	var out []hop
	cur, port := id, 0
	for range 1000 {
		src, h, j := r.sourceOf(cur, port, index)
		if src == "" {
			return out
		}
		rec := r.rec(src)
		if rec == nil || h < 0 || h >= len(rec.outputs) || j >= len(rec.outputs[h]) {
			return out
		}
		hp := hop{node: src, handle: h, out: j}
		it := rec.outputs[h][j]
		if len(it.PairedItem) > 0 {
			hp.in, hp.hasIn = it.PairedItem[0].Item, true
		}
		out = append(out, hp)
		if !hp.hasIn {
			return out
		}
		cur, port, index = src, it.PairedItem[0].Input, hp.in
	}
	return out
}

// itemLegacy is what an item of a node reads as in converted expressions:
// the value the node returned for it, else the node's own value.
func (r *graphRun) itemLegacy(h hop) any {
	rec := r.rec(h.node)
	if rec == nil {
		return nil
	}
	if rec.itemLegacy != nil && h.hasIn {
		if v, ok := rec.itemLegacy[h.in]; ok {
			return v
		}
	}
	// A converted loop's iteration is its value.
	if rec.Type == "core.splitOut" && !rec.hasLegacy {
		return rec.outputs[h.handle][h.out].JSON["value"]
	}
	if rec.hasLegacy {
		return rec.legacy
	}
	return rec.outputs[h.handle][h.out].JSON
}

// inputLegacy is what a node's input reads as: its first source's value.
func (r *graphRun) inputLegacy(n *Node, handle int) any {
	ins, _ := ports(n)
	var first any
	found := false
	for _, e := range r.ins[n.ID] {
		if handleIndex(ins, e.TargetHandle) != handle {
			continue
		}
		rec := r.rec(e.Source)
		if rec == nil {
			continue
		}
		if len(r.edgeItems(e)) > 0 {
			return legacyOf(rec)
		}
		if !found {
			first, found = legacyOf(rec), true
		}
	}
	return first
}

// passLegacy gives a node that passes its items on the value of what it
// passes, as OpenFlow's identity step does.
func (c *NodeCall) passLegacy() { c.legacy(c.r.legacyVar(c.Node, 0, "previous_result")) }

// legacyList is what a node's input items read as, item by item: a
// converted loop's results.
func (r *graphRun) legacyList(n *Node, items []Item) []any {
	out := make([]any, len(items))
	for i, it := range items {
		if l := r.lineage(n.ID, i); len(l) > 0 {
			out[i] = r.itemLegacy(l[0])
		} else {
			out[i] = it.JSON
		}
	}
	return out
}

func (r *graphRun) setLegacy(path string, perItem bool, index int, v any) {
	r.change(path, func(n *nodeRec) {
		if perItem {
			if n.itemLegacy == nil {
				n.itemLegacy = map[int]any{}
			}
			n.itemLegacy[index] = v
		} else {
			n.legacy, n.hasLegacy = v, true
		}
	})
}

// exprScope is what a node's expressions see for one input item.
func (r *graphRun) exprScope(n *Node, item Item, index int, all []Item) *ExprScope {
	names := make([]string, 0, len(r.byName))
	for name := range r.byName {
		names = append(names, name)
	}
	return &ExprScope{
		Item: item, Index: index, Input: all, NodeNames: names,
		Nodes: func(name string) ([]Item, bool) {
			target := r.byName[name]
			if target == nil {
				return nil, false
			}
			rec := r.rec(target.ID)
			if rec == nil || !rec.done() || len(rec.outputs) == 0 {
				return nil, false
			}
			return rec.outputs[0], true
		},
		Paired: func(name string) (Item, bool) {
			target := r.byName[name]
			if target == nil {
				return Item{}, false
			}
			for _, h := range r.lineage(n.ID, index) {
				if h.node != target.ID {
					continue
				}
				if rec := r.rec(h.node); rec != nil && h.handle < len(rec.outputs) && h.out < len(rec.outputs[h.handle]) {
					return rec.outputs[h.handle][h.out], true
				}
				return Item{}, false
			}
			return Item{}, false
		},
		Flow: map[string]any{"id": r.p.FlowID, "name": r.p.Name, "version": r.p.Version, "workspaceId": r.p.WorkspaceID,
			"timezone": r.zone()},
		Execution: map[string]any{"id": r.id, "test": r.p.Test, "mode": map[bool]string{true: "test", false: "production"}[r.p.Test], "resumeUrl": r.resumeURL()},
		Vars: func() map[string]any {
			r.store.varsOnce.Do(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				r.store.vars = r.m.sharedVars(ctx, r.p.WorkspaceID, r.actor.ID)
			})
			return r.store.vars
		},
		Zone:   r.zone(),
		Budget: &r.store.exprTime,
		Legacy: func(name string) any { return r.legacyVar(n, index, name) },
	}
}

// zone is the run's time zone: the Flow's, or UTC.
func (r *graphRun) zone() string {
	if p := r.p.Graph; p != nil && p.Settings.Timezone != "" {
		return p.Settings.Timezone
	}
	return "UTC"
}

// legacyVar is an OpenFlow variable for a converted node's expressions.
func (r *graphRun) legacyVar(n *Node, index int, name string) any {
	switch name {
	case "flow_input":
		return r.input
	case "resume":
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		return r.store.resume
	case "previous_result":
		if l := r.lineage(n.ID, index); len(l) > 0 {
			return r.itemLegacy(l[0])
		}
		return nil
	case "$iter":
		for _, h := range r.lineage(n.ID, index) {
			if src := r.byID[h.node]; src != nil && src.Type == "core.splitOut" {
				return r.rec(h.node).outputs[h.handle][h.out].JSON
			}
		}
		return nil
	case "error":
		for _, h := range r.lineage(n.ID, index) {
			if src := r.byID[h.node]; src != nil && src.Type == "trigger.error" {
				e, _ := r.rec(h.node).outputs[h.handle][h.out].JSON["error"].(map[string]any)
				return map[string]any{"message": e["message"], "step": e["node"]}
			}
		}
		return nil
	case "results":
		out := map[string]any{}
		for _, other := range r.g.Nodes {
			if rec := r.rec(other.ID); rec != nil && rec.done() {
				out[other.ID] = legacyOf(rec)
			}
		}
		// Within a converted loop, a step's result is this iteration's.
		for _, h := range r.lineage(n.ID, index) {
			if rec := r.rec(h.node); rec != nil && rec.itemLegacy != nil {
				out[h.node] = r.itemLegacy(h)
			}
		}
		return out
	}
	return nil
}

// record starts a node's record.
func (r *graphRun) record(n *Node, inputs [][]Item) *nodeRec {
	path := r.pathOf(n)
	counts := make([]int, len(inputs))
	for i, items := range inputs {
		counts[i] = len(items)
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	rec := r.store.recs[path]
	if rec == nil {
		rec = &nodeRec{}
		r.store.recs[path] = rec
	}
	*rec = nodeRec{NodeRun: NodeRun{Path: path, RunIndex: r.store.passes[path], NodeID: n.ID, Name: n.Name, Type: n.Type, State: "running",
		StartedAt: time.Now().UTC(), InputCounts: counts, JobIDs: rec.JobIDs}, loop: rec.loop, dirty: true}
	return rec
}

// finishNode ends a node's record with its outputs.
func (r *graphRun) finishNode(path, state string, outputs [][]Item, size int, err error) {
	now := time.Now().UTC()
	r.change(path, func(n *nodeRec) {
		n.State, n.FinishedAt = state, &now
		ms := now.Sub(n.StartedAt).Milliseconds()
		n.DurationMs = &ms
		n.outputs, n.size = outputs, size
		n.OutputCounts = make([]int, len(outputs))
		for i, items := range outputs {
			n.OutputCounts[i] = len(items)
		}
		if err != nil {
			n.Error = err.Error()
		}
	})
}

// runNode runs one node with its settings: disabled, pinned data, skip
// condition, per-item runs, retries, timeouts and what to do on errors.
func (r *graphRun) runNode(ctx context.Context, n *Node, inputs [][]Item, arrived int) error {
	t := typeOf(n.Type)
	spec := t.Spec()
	path := r.pathOf(n)
	s := n.Settings
	_, outs := ports(n)
	empty := func() [][]Item {
		o := make([][]Item, len(outs))
		for i := range o {
			o[i] = []Item{}
		}
		return o
	}
	// A waiting approval node comes back to its record.
	r.record(n, inputs)
	if s.ExecuteOnce && len(inputs) > 0 && len(inputs[0]) > 1 {
		inputs[0] = inputs[0][:1]
	}
	passThrough := func(state, note string) error {
		o := empty()
		if len(o) > 0 && len(inputs) > 0 {
			o[0] = inputs[0]
		}
		r.finishNode(path, state, o, 0, nil)
		r.note(path, note)
		return nil
	}
	if s.Disabled {
		return passThrough("skipped", "disabled")
	}
	if pins, ok := r.g.PinData[n.ID]; ok && r.p.Test {
		o := empty()
		if len(o) > 0 {
			o[0] = pins
		}
		o, size, err := normalizeItems(o, inputs)
		if err != nil {
			r.finishNode(path, "failed", nil, 0, err)
			return &nodeError{n.Name, err}
		}
		r.finishNode(path, "pinned", o, size, nil)
		r.logf("%s: pinned data.", n.Name)
		return nil
	}
	if why := r.p.Evaluation.skip(n); why != "" && r.p.Test {
		r.logf("%s: %s.", n.Name, why)
		return passThrough("skipped", why)
	}
	hasItems := false
	for _, items := range inputs {
		hasItems = hasItems || len(items) > 0
	}
	// A converted loop's Aggregate gives [] for no iterations.
	empty0, _ := n.Parameters["includeEmpty"].(bool)
	if !hasItems && !spec.Trigger && !(n.Type == "core.aggregate" && empty0) {
		r.finishNode(path, "skipped", empty(), 0, nil)
		r.note(path, "no input items")
		return nil
	}
	call := &NodeCall{r: r, Node: n, Path: path, Inputs: inputs, Arrived: arrived, creds: &nodeCreds{}}
	if len(inputs) > 0 {
		call.All = inputs[0]
	}
	if s.SkipIf != "" {
		v, err := call.Eval(s.SkipIf, 0)
		if err != nil {
			r.finishNode(path, "failed", nil, 0, err)
			return &nodeError{n.Name, err}
		}
		if truth(v) {
			r.logf("%s skipped.", n.Name)
			return passThrough("skipped", "skip condition met")
		}
	}
	outputs, err := r.attempts(ctx, n, call)
	if !errors.Is(err, errSuspended) {
		r.credentialsDone(ctx, call.creds, err)
	}
	if errors.Is(err, errSuspended) {
		r.change(path, func(rec *nodeRec) { rec.State = "waiting" })
		return err
	}
	if err == nil {
		outputs, err = r.fit(n, outputs, inputs, outs)
	}
	if err != nil {
		if ctx.Err() != nil {
			r.finishNode(path, "cancelled", nil, 0, err)
			return ctx.Err()
		}
		if s.OnError == "continue" || s.OnError == "errorOutput" {
			failed := make([]Item, 0, len(call.All))
			errJSON := func() map[string]any {
				e := map[string]any{"message": err.Error(), "node": n.Name}
				// Errors with details, such as an agent's token budget
				// with its usage, add them.
				var d interface{ Details() map[string]any }
				if errors.As(err, &d) {
					for k, v := range d.Details() {
						if _, ok := e[k]; !ok {
							e[k] = v
						}
					}
				}
				return e
			}
			for i, it := range call.All {
				c := cloneItem(it)
				c.JSON["error"] = errJSON()
				c.PairedItem = []Pair{{Item: i}}
				failed = append(failed, c)
			}
			if len(failed) == 0 {
				failed = []Item{{JSON: map[string]any{"error": errJSON()}}}
			}
			o := empty()
			if s.OnError == "continue" {
				o[0] = failed
			} else {
				o[len(o)-1] = failed
			}
			r.finishNode(path, "continued", o, 0, err)
			r.note(path, "continued after the failure")
			r.logf("%s failed; continuing: %v", n.Name, err)
			return nil
		}
		r.finishNode(path, "failed", nil, 0, err)
		return &nodeError{n.Name, err}
	}
	size := 0
	outputs, size, err = normalizeItems(outputs, inputs)
	if err == nil {
		r.store.mu.Lock()
		r.store.size += size
		total := r.store.size
		r.store.mu.Unlock()
		if total > maxRunItems {
			err = fmt.Errorf("the run's items passed 64 MiB; keep large data in binary data or a file")
		}
	}
	if err != nil {
		r.finishNode(path, "failed", nil, 0, err)
		return &nodeError{n.Name, err}
	}
	r.finishNode(path, "succeeded", outputs, size, nil)
	return nil
}

// fit checks a node's outputs against its handles, with one empty item
// when the node always outputs data and gave none.
func (r *graphRun) fit(n *Node, outputs [][]Item, inputs [][]Item, outs []string) ([][]Item, error) {
	if len(outputs) > len(outs) {
		return nil, fmt.Errorf("the node gave %d outputs and has %d", len(outputs), len(outs))
	}
	for len(outputs) < len(outs) {
		outputs = append(outputs, []Item{})
	}
	if n.Settings.AlwaysOutputData {
		total := 0
		for _, items := range outputs {
			total += len(items)
		}
		if total == 0 && len(outputs) > 0 {
			outputs[0] = []Item{{JSON: map[string]any{}}}
		}
	}
	return outputs, nil
}

// attempts runs a node, retrying as configured.
func (r *graphRun) attempts(ctx context.Context, n *Node, call *NodeCall) ([][]Item, error) {
	tries, delay, multiplier := 1, 0, 1.0
	if rt := n.Settings.Retry; rt != nil && rt.Attempts > 0 {
		tries, delay = 1+rt.Attempts, rt.Seconds
		if rt.Multiplier >= 1 {
			multiplier = rt.Multiplier
		}
	}
	var last error
	for attempt := 1; attempt <= tries; attempt++ {
		r.change(call.Path, func(rec *nodeRec) { rec.Attempts = attempt })
		out, err := r.once(ctx, n, call)
		if err == nil {
			return out, nil
		}
		last = err
		// A sub-Flow whose node failed is not run again; its nodes retry.
		// Nor is a Stop and Error.
		var se *stepError
		var ne *nodeError
		var stop *stoppedError
		if ctx.Err() != nil || errors.Is(err, errSuspended) || errors.As(err, &se) || errors.As(err, &ne) || errors.As(err, &stop) || attempt == tries {
			break
		}
		wait := time.Duration(float64(delay)*math.Pow(multiplier, float64(attempt-1))) * time.Second
		r.logf("%s failed (attempt %d of %d): %v. Retrying in %s.", n.Name, attempt, tries, err, wait)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, last
}

// once runs a node one time: for all its items, or item by item.
func (r *graphRun) once(ctx context.Context, n *Node, call *NodeCall) ([][]Item, error) {
	t := typeOf(n.Type)
	spec := t.Spec()
	mode := n.Settings.Mode
	if mode == "" {
		mode = spec.Mode
	}
	runCtx := ctx
	// Child executions get the timeout themselves.
	if n.Settings.Timeout > 0 && !spec.ChildJob {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(n.Settings.Timeout)*time.Second)
		defer cancel()
	}
	if mode != "perItem" || !spec.PerItem {
		return t.Run(runCtx, call)
	}
	items := call.All
	results := make([][][]Item, len(items))
	parallel := min(max(n.Settings.ItemParallelism, 1), maxParallelism)
	runCtx, cancel := context.WithCancel(runCtx)
	defer cancel()
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	for i := range items {
		select {
		case sem <- struct{}{}:
		case <-runCtx.Done():
		}
		if runCtx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			ins := append([][]Item{{items[i]}}, call.Inputs[1:]...)
			c := &NodeCall{r: r, Node: n, Path: call.Path, Inputs: ins, Index: i, All: items, perItem: true, creds: call.creds}
			out, err := t.Run(runCtx, c)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if first == nil || (errors.Is(first, errSuspended) && !errors.Is(err, errSuspended)) {
					first = fmt.Errorf("item %d: %w", i, err)
				}
				if !errors.Is(err, errSuspended) {
					cancel()
				}
				return
			}
			for h := range out {
				for k := range out[h] {
					if out[h][k].PairedItem == nil {
						out[h][k].PairedItem = []Pair{{Item: i}}
					} else {
						for p := range out[h][k].PairedItem {
							if out[h][k].PairedItem[p].Input == 0 {
								out[h][k].PairedItem[p].Item = i
							}
						}
					}
				}
			}
			results[i] = out
		}(i)
	}
	wg.Wait()
	if first != nil {
		if errors.Is(first, errSuspended) {
			return nil, errSuspended
		}
		return nil, first
	}
	merged := [][]Item{}
	for _, out := range results {
		for h := range out {
			for len(merged) <= h {
				merged = append(merged, []Item{})
			}
			merged[h] = append(merged[h], out[h]...)
		}
	}
	return merged, nil
}

// --- Nodes that need the run --------------------------------------------

// inputsParam is a node's evaluated inputs parameter.
func inputsParam(p map[string]any) map[string]any {
	in, _ := p["inputs"].(map[string]any)
	out := map[string]any{}
	for k, v := range in {
		if v != nil {
			out[k] = v
		}
	}
	return out
}

// childStep runs an Action or Code node as a child execution and waits.
func (r *graphRun) childStep(ctx context.Context, c *NodeCall) ([][]Item, error) {
	n := c.Node
	snap, ok := r.p.Steps[r.prefix+n.ID]
	if !ok {
		return nil, errors.New("the node was not resolved")
	}
	p, err := c.ParamsExcept(0, "code")
	if err != nil {
		return nil, err
	}
	label := fmt.Sprintf("Flow %s: %s", r.p.Name, n.Name)
	if n.Settings.Tag != "" {
		snap.Settings.Tag = n.Settings.Tag
	}
	if n.Settings.Priority != 0 {
		snap.Settings.Priority = n.Settings.Priority
	}
	prepared, err := r.m.Actions.PrepareStep(snap, inputsParam(p), label, n.Settings.Timeout, r.p.Caps...)
	if err != nil {
		return nil, err
	}
	r.store.mu.Lock()
	r.store.stage++
	stage := r.store.stage
	r.store.mu.Unlock()
	child, err := r.m.Jobs.EnqueueChild(ctx, r.parent, stage, prepared)
	if err != nil {
		return nil, err
	}
	r.change(c.Path, func(rec *nodeRec) { rec.JobIDs = append(rec.JobIDs, child.ID) })
	r.logf("%s: queued %s [%s].", n.Name, child.Label, child.ID)
	res, err := r.m.awaitChild(ctx, child.ID, func(state string) { r.logf("%s: %s.", n.Name, state) })
	if err != nil {
		return nil, err
	}
	c.legacy(res)
	return one(itemsOf(res)), nil
}

// pluginStep runs a plugin's Flow step in the coordinator, as whoever
// started the run.
func (r *graphRun) pluginStep(ctx context.Context, c *NodeCall) ([][]Item, error) {
	if r.m.Plugins == nil {
		return nil, errors.New("plugin steps are unavailable")
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	step := str(p["step"])
	r.logf("%s: running %s.", c.Node.Name, step)
	res, err := r.m.Plugins.RunFlowStep(ctx, r.actor, step, str(p["connection"]), inputsParam(p), r.id+"/"+c.Path)
	if err != nil {
		return nil, err
	}
	c.legacy(res)
	return one(itemsOf(res)), nil
}

// subflow runs a sub-Flow node's Flow inside this run: a graph as a graph
// of its own, an OpenFlow Flow on the OpenFlow engine.
func (r *graphRun) subflow(ctx context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	args := inputsParam(p)
	if str(p["source"]) == "items" {
		args["items"] = jsonOf(c.All)
	}
	if wait, ok := p["wait"].(bool); ok && !wait {
		return r.startFlow(ctx, c, str(p["flow"]), args)
	}
	key := c.Path
	if c.perItem {
		key = fmt.Sprintf("%s[%d]", c.Path, c.Index)
	}
	resolved := r.prefix + c.Node.ID
	if g, ok := r.p.SubGraphs[resolved]; ok {
		in, err := g.Schema.Apply(args)
		if err != nil {
			return nil, err
		}
		r.logf("%s: running Flow %s.", c.Node.Name, str(p["flow"]))
		sub := r.child(&g, key+">", in)
		start := startTrigger(&g, "")
		if start == nil {
			return nil, errors.New("the Flow has no Start node")
		}
		if err := sub.execute(ctx, start, Item{JSON: in}); err != nil {
			return nil, err
		}
		res := sub.result()
		c.legacy(res)
		return one(itemsOf(res)), nil
	}
	def, ok := r.p.Subflows[resolved]
	if !ok {
		return nil, errors.New("the sub-Flow was not resolved")
	}
	in, err := def.Schema.Apply(args)
	if err != nil {
		return nil, err
	}
	r.logf("%s: running Flow %s.", c.Node.Name, str(p["flow"]))
	of := r.openflow()
	inner := &scope{prefix: resolved + ">", input: in, results: map[string]any{}, mu: &sync.Mutex{}}
	res, _, err := of.modules(ctx, inner, def.Value.Modules, key+">", true)
	if err != nil {
		return nil, err
	}
	c.legacy(res)
	return one(itemsOf(res)), nil
}

// openflow is the OpenFlow engine run that runs the run's OpenFlow
// sub-Flows; its step records are the run's steps.
func (r *graphRun) openflow() *run {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if r.store.openflow == nil {
		of := &run{m: r.m, p: r.p, id: r.id, parent: r.parent, actor: r.actor, out: r.out, links: r.links}
		of.p.Root = OpenFlow{}
		r.store.openflow = of
	}
	return r.store.openflow
}

// result is what a graph run returns: what its last end node gave (one
// without outgoing connections), as a value.
func (r *graphRun) result() any {
	var last *nodeRec
	for _, n := range r.g.Nodes {
		if len(r.outs[n.ID]) > 0 {
			continue
		}
		rec := r.rec(n.ID)
		if rec == nil || !rec.done() || rec.State == "skipped" && rec.Note == "no input items" || rec.FinishedAt == nil {
			continue
		}
		if spec := typeOf(n.Type); spec != nil && spec.Spec().Trigger {
			continue
		}
		if last == nil || rec.FinishedAt.After(*last.FinishedAt) {
			last = rec
		}
	}
	if last == nil {
		return nil
	}
	return legacyOf(last)
}

// approve waits for an Approval node's approval: it opens it, and once
// given passes the items on with the response as approval.
func (r *graphRun) approve(ctx context.Context, c *NodeCall) ([][]Item, error) {
	if r.m.Approvals == nil {
		return nil, errors.New("approvals are unavailable")
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	groups := []string{}
	switch g := p["groups"].(type) {
	case []any:
		for _, x := range g {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				groups = append(groups, strings.TrimSpace(s))
			}
		}
	case string:
		for _, s := range strings.Split(g, ",") {
			if s = strings.TrimSpace(s); s != "" {
				groups = append(groups, s)
			}
		}
	}
	var form json.RawMessage
	if f, ok := p["form"]; ok && f != nil {
		form, _ = json.Marshal(f)
	}
	title := str(p["title"])
	if title == "" {
		title = "Approve " + c.Node.Name
	}
	timeout, _ := num(p["timeout"])
	requireAuth, _ := p["requireAuth"].(bool)
	disallowSelf, _ := p["disallowSelf"].(bool)
	// A recent sign-in needs a signed-in approver: the resume link never
	// answers such an approval.
	stepUp, _ := p["requireRecentSignIn"].(bool)
	if stepUp {
		requireAuth = true
	}
	a, err := r.m.Approvals.Open(ctx, approvals.Request{
		WorkspaceID: r.p.WorkspaceID, Kind: "flow", RunID: r.id, Key: c.Path, SourceID: r.p.FlowID, SourceName: r.p.Name,
		Title: title, Description: str(p["description"]), Form: form, RequireAuth: requireAuth, DisallowSelf: disallowSelf,
		Groups: groups, Timeout: time.Duration(timeout) * time.Second, StartedBy: r.actor, StepUp: stepUp,
	})
	if err != nil {
		return nil, err
	}
	switch a.State {
	case "waiting":
		r.note(c.Path, "waiting for approval")
		r.logf("%s: waiting for approval.", c.Node.Name)
		return nil, errSuspended
	case "approved":
		res := a.Result()
		r.store.mu.Lock()
		r.store.resume = res["payload"]
		r.store.mu.Unlock()
		r.note(c.Path, "approved by "+a.Responder)
		r.logf("%s: approved by %s.", c.Node.Name, a.Responder)
		// As an OpenFlow approval step's result: the response, with the
		// step's own result.
		legacy := map[string]any{}
		for k, v := range res {
			legacy[k] = v
		}
		if prev := r.legacyVar(c.Node, 0, "previous_result"); prev != nil {
			legacy["result"] = prev
		}
		c.legacy(legacy)
		out := make([]Item, len(c.All))
		for i, it := range c.All {
			out[i] = cloneItem(it)
			out[i].JSON["approval"] = res
		}
		return one(out), nil
	}
	return nil, errors.New(a.Failure())
}

// --- The coordinator ------------------------------------------------------

// executeGraph runs a graph plan: the coordinating execution of a graph
// Flow's run.
func (m *Module) executeGraph(ctx context.Context, p plan, parent string, out io.Writer) (result error) {
	if p.Graph == nil {
		return errors.New("Invalid flow payload")
	}
	store := &graphStore{recs: map[string]*nodeRec{}}
	r := newGraphRun(m, p, p.Graph, "", p.Input, store)
	r.id, r.parent, r.out, r.logMu = parent, parent, out, &sync.Mutex{}
	if p.RunID != "" {
		r.id = p.RunID
	} else {
		m.begin(ctx, parent, p)
		if p.RestartOf != "" {
			n := m.copyNodeRuns(ctx, p, parent)
			if p.Test {
				name := "the Flow"
				if node := p.Graph.node(p.From); node != nil {
					name = node.Name
				}
				fmt.Fprintf(out, "Running %s with %d earlier node results from run %s.\n", name, n, p.RestartOf)
				if len(p.Again) > 0 {
					names := []string{}
					for _, node := range p.Graph.Nodes {
						if p.Again[node.ID] {
							names = append(names, node.Name)
						}
					}
					fmt.Fprintf(out, "Changed since that run, or after a change, so running again: %s.\n", strings.Join(names, ", "))
				}
			} else {
				fmt.Fprintf(out, "Restarted from %s: %d earlier node records keep their results.\n", p.From, n)
			}
		}
	}
	m.loadNodeRuns(ctx, r)
	_ = m.DB.QueryRow(ctx, `SELECT actor_id::text,actor FROM jobs WHERE id::text=$1`, r.id).Scan(&r.actor.ID, &r.actor.Username)
	r.prepareLinks(ctx)
	defer func() {
		if result != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = m.Jobs.CancelChildren(cleanup, parent)
		}
	}()
	saving, stopSaving := context.WithCancel(ctx)
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		ticker := time.NewTicker(m.Jobs.PollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-saving.Done():
				return
			case <-ticker.C:
				m.saveNodeRuns(ctx, r)
			}
		}
	}()
	defer func() {
		stopSaving()
		<-saved
		m.saveNodeRuns(ctx, r)
	}()
	switch {
	case p.RunID != "":
		fmt.Fprintf(out, "Resuming %s after an approval; finished nodes keep their results.\n", p.Name)
	case p.Test:
		fmt.Fprintf(out, "Test run of %s: nodes with pinned data return it.\n", p.Name)
	default:
		fmt.Fprintf(out, "Running %s version %d.\n", p.Name, p.Version)
	}
	start := startTrigger(p.Graph, p.Trigger)
	if start == nil {
		return errors.New("The Flow has no Start node")
	}
	r.dest = p.Destination
	err := r.execute(ctx, start, startItem(p.Input))
	if errors.Is(err, errSuspended) {
		m.saveNodeRuns(ctx, r)
		m.suspendRun(ctx, &run{p: p, id: r.id})
		fmt.Fprintln(out, "Waiting; the run resumes on another execution once what it waits for has happened.")
		return nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("Flow stopped")
		}
		fmt.Fprintln(out, err.Error())
		failed := ""
		var ne *nodeError
		if errors.As(err, &ne) {
			failed = ne.Node
		}
		for i := range p.Graph.Nodes {
			n := &p.Graph.Nodes[i]
			if n.Type != "trigger.error" {
				continue
			}
			fmt.Fprintf(out, "Running the nodes after %s.\n", n.Name)
			handler := newGraphRun(m, p, p.Graph, "", p.Input, store)
			handler.id, handler.parent, handler.out, handler.logMu, handler.actor, handler.links = r.id, parent, out, r.logMu, r.actor, r.links
			if herr := handler.execute(ctx, n, Item{JSON: map[string]any{"error": map[string]any{"message": err.Error(), "node": failed}}}); herr != nil {
				fmt.Fprintf(out, "The failure handling failed too: %v\n", herr)
			}
		}
		if inTenant(ctx) && !p.Test && m.Tenants.Failed != nil {
			m.Tenants.Failed(context.WithoutCancel(ctx), tenant.Of(ctx), r.actor.ID, p.FlowID, p.Name, err.Error())
		}
		m.afterFailure(ctx, p, r.id, failedNode(store), err, out)
		return errors.New("The flow failed")
	}
	run := &run{m: m, id: r.id}
	run.setResult(ctx, r.result(), false)
	fmt.Fprintln(out, "Flow finished.")
	return nil
}

// prepareLinks gives approval nodes their links, when there are any.
func (r *graphRun) prepareLinks(ctx context.Context) {
	if r.m.Approvals == nil {
		return
	}
	secret, err := r.m.Approvals.Secret(ctx, "flow", r.id)
	if err != nil {
		return
	}
	base := ""
	if r.m.Approvals.Base != nil {
		base = strings.TrimRight(r.m.Approvals.Base(ctx), "/")
	}
	r.links = func(key string) map[string]any {
		u := approvals.Links(base, "flow", r.id, key, secret)
		return map[string]any{"page": u.Page, "resume": u.Resume, "cancel": u.Cancel}
	}
	r.prepareResume(ctx, base, secret)
}

// awaitChild waits for a child execution and returns its result.
func (m *Module) awaitChild(ctx context.Context, id string, ended func(state string)) (any, error) {
	ticker := time.NewTicker(m.Jobs.PollInterval)
	defer ticker.Stop()
	for {
		j, err := m.Jobs.Get(ctx, id)
		if err == nil && j.State != "pending" && j.State != "running" {
			ended(j.State)
			if j.State != "succeeded" {
				if reason := failureReason(j.Output); reason != "" {
					return nil, fmt.Errorf("%s (execution %s %s)", reason, id, j.State)
				}
				return nil, fmt.Errorf("execution %s %s", id, j.State)
			}
			raw, err := m.Actions.Result(ctx, id)
			if err != nil || raw == nil {
				return nil, err
			}
			var res any
			err = json.Unmarshal(raw, &res)
			return res, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// startFlow starts a Flow as a run of its own, as whoever started this
// run, for a Run Flow node that does not wait for it.
func (r *graphRun) startFlow(ctx context.Context, c *NodeCall, ref string, args map[string]any) ([][]Item, error) {
	if r.m.DB == nil || r.m.Jobs == nil {
		return nil, errors.New("Flows cannot start other runs here")
	}
	f, err := r.m.load(ctx, r.p.WorkspaceID, ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("no Flow %s in this workspace", ref)
	}
	if err != nil {
		return nil, err
	}
	if f.WorkspaceID != r.p.WorkspaceID {
		return nil, fmt.Errorf("Flow %s is in another workspace", f.Name)
	}
	p, err := r.m.planFlow(ctx, f, args, r.p.Test)
	if err != nil {
		return nil, err
	}
	// The target is loaded now, not when this run was planned, so it is
	// checked as a start of its own: the owner may run it and its sub-Flows,
	// and nobody who is not an administrator changed it since (H-4).
	// r.actor carries no role, so the owner is loaded with their own.
	owner, err := r.runUser(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s can no longer run Flow %s", orName(r.actor.Username, "whoever started the run"), f.Name)
	}
	if !r.m.mayRun(ctx, r.m.DB, owner, f.ID) {
		return nil, fmt.Errorf("you may not run Flow %s", f.Name)
	}
	if err = r.m.reviewedStart(ctx, r.m.DB, owner, f, p, r.id, "Run Flow"); err != nil {
		return nil, err
	}
	actor := r.actor
	if inTenant(ctx) {
		if ctx, actor, err = r.m.ownerContext(ctx, r.m.DB, owner, f.ID); err != nil {
			return nil, err
		}
	}
	j, err := r.m.enqueueRun(ctx, nil, actor, f, p, fmt.Sprintf("Flow: %s (from %s)", f.Name, r.p.Name))
	if err != nil {
		return nil, err
	}
	r.logf("%s: started Flow %s [%s].", c.Node.Name, f.Name, j.ID)
	return one([]Item{{JSON: map[string]any{"flowRunId": j.ID, "flow": f.Name}}}), nil
}
