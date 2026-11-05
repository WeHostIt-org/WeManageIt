package flows

import (
	"slices"
	"strconv"
)

// Loops are the one way a graph may connect back on itself: an edge into a
// Loop Over Items node's back input. The loop's body is every node its
// loop output reaches before coming back to it. When a pass ends (every
// body node has finished, and no loop inside is still going), the engine
// runs the loop node again with what came back; it either sends the next
// batch, and the body runs again, or sends everything on done. Each pass
// of a body node is its own record, run_index 0, 1, 2…

// maxLoopPasses caps the passes of one loop node in a run.
const maxLoopPasses = maxNodeItems

// loopState is a loop node's progress, kept with its record (in the
// legacy column) so that a resumed run carries on where it stopped.
type loopState struct {
	Items   []Item `json:"items"`
	Pos     int    `json:"pos"`
	Last    int    `json:"last"`
	Pass    int    `json:"pass"`
	Results []Item `json:"results,omitempty"`
	Done    bool   `json:"done,omitempty"`
}

// isBackEdge says an edge goes into a loop node's back input.
func isBackEdge(byID map[string]*Node, e Edge) bool {
	n := byID[e.Target]
	return n != nil && n.Type == loopType && e.TargetHandle == "back"
}

// loopBodies are each loop node's body: what its loop output reaches,
// without going through a back edge.
func loopBodies(g *Graph, byID map[string]*Node) map[string]map[string]bool {
	next := map[string][]string{}
	for _, e := range g.flowEdges() {
		if !isBackEdge(byID, e) {
			next[e.Source] = append(next[e.Source], e.Target)
		}
	}
	out := map[string]map[string]bool{}
	for _, n := range g.Nodes {
		if n.Type != loopType {
			continue
		}
		body := map[string]bool{}
		var visit func(string)
		visit = func(id string) {
			if body[id] || id == n.ID {
				return
			}
			body[id] = true
			for _, to := range next[id] {
				visit(to)
			}
		}
		for _, e := range g.flowEdges() {
			if e.Source == n.ID && (e.SourceHandle == "" || e.SourceHandle == "loop") {
				visit(e.Target)
			}
		}
		out[n.ID] = body
	}
	return out
}

// checkLoops reports loops that cannot work: a back input fed from
// outside the loop, or a node both inside a loop and after it.
func checkLoops(g *Graph, byID map[string]*Node, problem func(string, ...any)) {
	bodies := loopBodies(g, byID)
	for id, body := range bodies {
		name := byID[id].Name
		after := map[string]bool{}
		next := map[string][]string{}
		for _, e := range g.flowEdges() {
			if !isBackEdge(byID, e) {
				next[e.Source] = append(next[e.Source], e.Target)
			}
		}
		var visit func(string)
		visit = func(n string) {
			if after[n] {
				return
			}
			after[n] = true
			for _, to := range next[n] {
				visit(to)
			}
		}
		for _, e := range g.flowEdges() {
			if e.Source == id && e.SourceHandle == "done" {
				visit(e.Target)
			}
			if e.Target == id && e.TargetHandle == "back" && !body[e.Source] {
				problem("%s: connect its Back input from a node inside the loop (after its Loop output)", name)
			}
		}
		for n := range body {
			if after[n] {
				problem("%s: %s is both inside the loop and after it", name, byID[n].Name)
			}
		}
	}
}

// loopOf is a loop node's state in this run.
func (r *graphRun) loopOf(path string) *loopState {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if rec := r.store.recs[path]; rec != nil && rec.loop != nil {
		c := *rec.loop
		return &c
	}
	return nil
}

func (r *graphRun) setLoop(path string, st *loopState) {
	r.change(path, func(n *nodeRec) { c := *st; n.loop = &c })
}

// loopOpen says a loop node has batches or a pass still to go.
func (r *graphRun) loopOpen(id string) bool {
	st := r.loopOf(r.prefix + id)
	return st != nil && !st.Done
}

// archive keeps a node's record as a finished pass, so the next pass
// gets a record of its own.
func (r *graphRun) archive(path string) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	rec := r.store.recs[path]
	if rec == nil {
		return
	}
	rec.dirty = true
	r.store.recs[archiveKey(path, rec.RunIndex)] = rec
	delete(r.store.recs, path)
	if r.store.passes == nil {
		r.store.passes = map[string]int{}
	}
	r.store.passes[path] = rec.RunIndex + 1
}

// archiveKey is where an earlier pass's record is kept in the store.
func archiveKey(path string, index int) string { return path + "\x00" + strconv.Itoa(index) }

// archived says a store key is an earlier pass's record.
func archived(key string) bool { return slices.Contains([]byte(key), 0) }
