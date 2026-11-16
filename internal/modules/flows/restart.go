package flows

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// RestartInput restarts a run from one of its top-level steps, or a graph
// run from one of its nodes.
type RestartInput struct {
	// From is the step or node to run again; the steps before it, or the
	// nodes that do not depend on it, keep their results.
	From string `json:"from"`
	// Latest runs the saved version instead of the run's own.
	Latest bool `json:"latest"`
}

// topLevel is the top-level step a record belongs to: loop[2]/x → loop,
// sub>x → sub.
func topLevel(path string) string {
	if i := strings.IndexAny(path, "/[>"); i >= 0 {
		return path[:i]
	}
	return path
}

// planDigest identifies what a plan runs: its definition, subflows and
// step snapshots.
func planDigest(p plan) string {
	b, _ := json.Marshal([]any{p.Root, p.Subflows, p.Steps, p.Graph, p.SubGraphs})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// approvalSteps are the IDs of a plan's approval steps.
func approvalSteps(p plan) map[string]bool {
	out := map[string]bool{}
	var walk func([]Step)
	walk = func(mods []Step) {
		for i := range mods {
			s := &mods[i]
			if s.Suspend != nil {
				out[s.ID] = true
			}
			walk(s.Value.Modules)
			walk(s.Value.Default)
			for _, b := range s.Value.Branches {
				walk(b.Modules)
			}
		}
	}
	walk(p.Root.Value.Modules)
	for _, sub := range p.Subflows {
		walk(sub.Value.Modules)
	}
	return out
}

// restart runs a finished run again from a step, with the same inputs.
func (m *Module) restart(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestartInput
	if !platform.Decode(w, r, &in) {
		return
	}
	job := r.PathValue("job")
	var sealed, state, actor, flowID string
	var steps []byte
	err := m.DB.QueryRow(r.Context(), `SELECT j.payload,fr.steps,CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END,COALESCE(j.actor_id::text,''),fr.flow_id::text
 FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id LEFT JOIN jobs cj ON cj.id=fr.current_job WHERE fr.job_id::text=$1`, job).Scan(&sealed, &steps, &state, &actor, &flowID)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	// A restart reuses the run's inputs and earlier results, so execute on
	// the Flow restarts only your own runs; other people's need write on
	// it (L-7). Administrators acting as themselves restart any.
	caller := workspaces.Caller(r.Context())
	if caller.Role != "admin" && actor != caller.ID {
		if level, _ := workspaces.CallerItemLevel(r.Context(), m.DB, "flow", flowID); level < 3 {
			platform.Error(w, 403, "You may restart only your own runs of this Flow")
			return
		}
	}
	if state == "pending" || state == "running" || state == "waiting" {
		platform.Error(w, 409, "Restart a run once it ends")
		return
	}
	raw, err := m.Vault.Open(sealed)
	var p plan
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil || p.RunID != "" {
		platform.Error(w, 409, "This run's plan is not available")
		return
	}
	// A test ran the editor's unsaved definition with its mocks, which a
	// restart must not run again as a real run.
	if p.Test {
		platform.Error(w, 409, "Test runs cannot be restarted; test the flow again")
		return
	}
	before := planDigest(p)
	if in.Latest {
		f, err := m.load(r.Context(), "", p.FlowID)
		if err != nil {
			platform.Error(w, 404, "The flow no longer exists")
			return
		}
		if p, err = m.planFlow(r.Context(), f, p.Input, false); err != nil {
			badDefinition(w, err)
			return
		}
	}
	if p.Kind == KindGraph {
		m.restartGraph(w, r, job, p, planDigest(p) != before, in.From)
		return
	}
	// Approvals given for another plan do not approve this one: their
	// steps ask again.
	again := map[string]bool{}
	if planDigest(p) != before {
		again = approvalSteps(p)
	}
	order := []string{}
	for _, s := range p.Root.Value.Modules {
		order = append(order, s.ID)
	}
	at := slices.Index(order, in.From)
	if at < 0 {
		platform.Error(w, 400, "Restart from one of the flow's top-level steps")
		return
	}
	var records []StepRun
	_ = json.Unmarshal(steps, &records)
	p.Prior = nil
	for _, rec := range records {
		if slices.Contains(order[:at], topLevel(rec.Path)) && !again[rec.ID] {
			p.Prior = append(p.Prior, rec)
		}
	}
	p.Test = false
	label := "Flow: " + p.Name + " (restarted from " + in.From + ")"
	j, err := m.enqueue(r, p, "flow:"+p.FlowID, label)
	if err == nil {
		platform.Audit(m.DB, r, "flow.run.restart", job, "queued")
	}
	jobs.Accepted(w, j, err)
}

// restartGraph runs a finished graph run again from a node: the nodes
// that do not depend on it keep their results.
func (m *Module) restartGraph(w http.ResponseWriter, r *http.Request, job string, p plan, changed bool, from string) {
	n := p.Graph.node(from)
	if n == nil {
		platform.Error(w, 400, "Restart from one of the Flow's nodes")
		return
	}
	p.Again = map[string]bool{}
	// Approvals given for another plan do not approve this one.
	if changed {
		for _, node := range p.Graph.Nodes {
			if node.Type == "core.approval" {
				p.Again[node.ID] = true
			}
		}
	}
	p.RestartOf, p.From, p.Test = job, from, false
	label := "Flow: " + p.Name + " (restarted from " + n.Name + ")"
	f, err := m.load(r.Context(), "", p.FlowID)
	if err != nil {
		f = Flow{ID: p.FlowID}
	}
	j, err := m.enqueueRun(r.Context(), nil, platform.CurrentUser(r), f, p, label)
	if err == nil {
		platform.Audit(m.DB, r, "flow.run.restart", job, "queued")
	}
	jobs.Accepted(w, j, err)
}
