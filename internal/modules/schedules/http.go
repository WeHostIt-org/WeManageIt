package schedules

import (
	"net/http"
	"strings"
	"time"
	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/schedules", m.list)
	mux.HandleFunc("POST /api/schedules", m.save)
	mux.HandleFunc("PUT /api/schedules/{id}", m.save)
	mux.HandleFunc("DELETE /api/schedules/{id}", m.remove)
	mux.HandleFunc("POST /api/schedules/preview", m.preview)
	mux.HandleFunc("GET /api/schedules/{id}/history", m.history)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id WHERE $1='' OR s.workspace_id::text=$1 ORDER BY s.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load schedules")
		return
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read schedules")
			return
		}
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load schedules")
		return
	}
	platform.JSON(w, 200, out)
}

type input struct {
	Name         string `json:"name"`
	ProcedureID  string `json:"procedureId"`
	FlowID       string `json:"flowId"`
	Expression   string `json:"expression"`
	Timezone     string `json:"timezone"`
	MissedPolicy string `json:"missedPolicy"`
	Enabled      bool   `json:"enabled"`
	Version      int    `json:"version"`
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in input
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 || (in.MissedPolicy != "skip" && in.MissedPolicy != "once") {
		platform.Error(w, 400, "Use a name up to 80 characters and a missed-run policy of skip or once")
		return
	}
	if (in.ProcedureID == "") == (in.FlowID == "") {
		platform.Error(w, 400, "Choose the Procedure or the Flow to run")
		return
	}
	times, err := upcoming(in.Expression, in.Timezone, time.Now())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The target is a Procedure or a Flow; the Schedule lives in its workspace.
	target, targetID := "procedures", in.ProcedureID
	if in.FlowID != "" {
		target, targetID = "flows", in.FlowID
	}
	var procedureID, flowID any
	if in.FlowID != "" {
		flowID = in.FlowID
	} else {
		procedureID = in.ProcedureID
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Schedule storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	var version int
	if id == "" {
		id = platform.ID()
		err = tx.QueryRow(r.Context(), `INSERT INTO schedules(id,name,procedure_id,flow_id,expression,timezone,missed_policy,enabled,next_run,owner_id,workspace_id)
 SELECT $1::uuid,$2::text,$3::uuid,$11::uuid,$4::text,$5::text,$6::text,$7::boolean,$8::timestamptz,$9::uuid,t.workspace_id FROM `+target+` t WHERE t.id=$10::uuid RETURNING version`, id, in.Name, procedureID, in.Expression, in.Timezone, in.MissedPolicy, in.Enabled, times[0], u.ID, targetID, flowID).Scan(&version)
	} else {
		// A saved edit explicitly resets the cursor and ownership. Accepted jobs survive edits.
		// A Schedule lives in its Procedure's workspace, keeping its folder there.
		err = tx.QueryRow(r.Context(), `UPDATE schedules s SET name=$2,procedure_id=$3::uuid,flow_id=$12::uuid,expression=$4,timezone=$5,missed_policy=$6,enabled=$7,next_run=$8,owner_id=$9,version=s.version+1,updated_at=now(),
 workspace_id=t.workspace_id,folder_id=CASE WHEN s.workspace_id=t.workspace_id THEN s.folder_id END FROM `+target+` t WHERE t.id=$11::uuid AND s.id=$1 AND s.version=$10 RETURNING s.version`, id, in.Name, procedureID, in.Expression, in.Timezone, in.MissedPolicy, in.Enabled, times[0], u.ID, in.Version, targetID, flowID).Scan(&version)
	}
	if err != nil {
		platform.Error(w, 409, "Could not save schedule. Reload stale edits, choose a unique name and an existing Procedure or Flow.")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'schedule.save',$2,'success')`, u.Username, id); err != nil {
		platform.Error(w, 500, "Could not audit schedule")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save schedule")
		return
	}
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}
func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Expression string `json:"expression"`
		Timezone   string `json:"timezone"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	times, err := upcoming(in.Expression, in.Timezone, time.Now())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, times)
}
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Schedule storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	// Deleted Schedules go to their workspace's trash.
	if m.Trash != nil {
		err = m.Trash(r.Context(), tx, "schedule", r.PathValue("id"), platform.CurrentUser(r).Username)
	}
	if err != nil {
		platform.Error(w, 409, "Schedule changed or was deleted; reload first")
		return
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM schedules WHERE id=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 409, "Schedule changed or was deleted; reload first")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'schedule.delete',$2,'success')`, platform.CurrentUser(r).Username, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not audit deletion")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete schedule")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT o.id,o.due,o.recorded_at,o.outcome,o.detail,COALESCE(o.job_id::text,''),COALESCE(j.state,'') FROM schedule_occurrences o LEFT JOIN jobs j ON j.id=o.job_id WHERE o.schedule_id=$1 ORDER BY o.id DESC LIMIT 100`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 400, "Could not load schedule history")
		return
	}
	defer rows.Close()
	out := []Occurrence{}
	for rows.Next() {
		var o Occurrence
		if rows.Scan(&o.ID, &o.Due, &o.RecordedAt, &o.Outcome, &o.Detail, &o.JobID, &o.JobState) != nil {
			platform.Error(w, 500, "Could not read history")
			return
		}
		out = append(out, o)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load history")
		return
	}
	platform.JSON(w, 200, out)
}
