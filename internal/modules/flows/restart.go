package flows

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// RestartInput restarts a run from one of its top-level steps.
type RestartInput struct {
	// From is the step to run again; the steps before it keep their
	// results.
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
	var sealed, state string
	var steps []byte
	err := m.DB.QueryRow(r.Context(), `SELECT j.payload,fr.steps,CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END
 FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id LEFT JOIN jobs cj ON cj.id=fr.current_job WHERE fr.job_id::text=$1`, job).Scan(&sealed, &steps, &state)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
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
	if in.Latest {
		f, err := m.load(r.Context(), "", p.FlowID)
		if err != nil {
			platform.Error(w, 404, "The flow no longer exists")
			return
		}
		if p, err = m.plan(r.Context(), f.WorkspaceID, f.ID, f.Name, f.Version, *f.Definition, p.Input, false); err != nil {
			badDefinition(w, err)
			return
		}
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
		if slices.Contains(order[:at], topLevel(rec.Path)) {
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
