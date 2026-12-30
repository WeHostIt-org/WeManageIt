package schedules

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Workspace members reach Schedules through the workspace layer, raised
// as administrators (auth's workspaceAccess): Viewers and Operators read
// them, and Developers and workspace admins create and change Schedules of
// what they can edit. The handlers check the caller's own access with
// workspaces.Caller*. A Schedule runs as whoever last saved it (see raise).

// readable reports whether the caller may read a Schedule.
func (m *Module) readable(r *http.Request, id string) bool {
	if !workspaces.Delegated(r.Context()) {
		return true
	}
	level, _ := workspaces.CallerItemLevel(r.Context(), m.DB, "schedule", id)
	return level >= 1
}

// managed refuses changes to a Schedule a Flow's node owns.
func (m *Module) managed(w http.ResponseWriter, r *http.Request, id string) bool {
	var flow, node string
	_ = m.DB.QueryRow(r.Context(), `SELECT COALESCE(f.name,''),s.node_id FROM schedules s LEFT JOIN flows f ON f.id=s.flow_id WHERE s.id::text=$1`, id).Scan(&flow, &node)
	if node == "" {
		return false
	}
	platform.Error(w, 409, "This Schedule belongs to a Schedule node of the Flow "+flow+"; change it in the Flow")
	return true
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/schedules", m.list)
	mux.HandleFunc("POST /api/schedules", m.save)
	mux.HandleFunc("PUT /api/schedules/{id}", m.save)
	mux.HandleFunc("DELETE /api/schedules/{id}", m.remove)
	mux.HandleFunc("POST /api/schedules/preview", m.preview)
	mux.HandleFunc("GET /api/schedules/timeline", m.timeline)
	mux.HandleFunc("GET /api/schedules/{id}/history", m.history)
}

// list returns Schedules, of a workspace or of one Procedure, Flow or
// Action (target=action:<id>), primary first.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	kind, id, _ := strings.Cut(r.URL.Query().Get("target"), ":")
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id
 WHERE ($1='' OR s.workspace_id::text=$1) AND ($2='' OR ($2='procedure' AND s.procedure_id::text=$3) OR ($2='flow' AND s.flow_id::text=$3) OR ($2='action' AND s.action_id::text=$3))
 ORDER BY s.is_primary DESC,s.name`, r.URL.Query().Get("workspace"), kind, id)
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
	rows.Close()
	kept := out[:0]
	for _, s := range out {
		if m.readable(r, s.ID) {
			kept = append(kept, s)
		}
	}
	platform.JSON(w, 200, kept)
}

type input struct {
	Name         string         `json:"name"`
	ProcedureID  string         `json:"procedureId"`
	FlowID       string         `json:"flowId"`
	ActionID     string         `json:"actionId"`
	Kind         string         `json:"kind"`
	Expression   string         `json:"expression"`
	Timezone     string         `json:"timezone"`
	RunAt        *time.Time     `json:"runAt"`
	MissedPolicy string         `json:"missedPolicy"`
	Enabled      bool           `json:"enabled"`
	Args         map[string]any `json:"args"`
	Primary      bool           `json:"primary"`
	// CheckActionID, ErrorHandlerID and RecoveryHandlerID are Actions of
	// the same workspace, or empty.
	CheckActionID     string `json:"checkActionId"`
	ErrorHandlerID    string `json:"errorHandlerId"`
	RecoveryHandlerID string `json:"recoveryHandlerId"`
	Version           int    `json:"version"`
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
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
	if in.Kind == "" {
		in.Kind = "cron"
	}
	if in.Name == "" || len(in.Name) > 80 || (in.MissedPolicy != "skip" && in.MissedPolicy != "once") || (in.Kind != "cron" && in.Kind != "once") {
		platform.Error(w, 400, "Use a name up to 80 characters, a missed-run policy of skip or once, and a kind of cron or once")
		return
	}
	targets := 0
	for _, t := range []string{in.ProcedureID, in.FlowID, in.ActionID} {
		if t != "" {
			targets++
		}
	}
	if targets != 1 {
		platform.Error(w, 400, "Choose the Procedure, Flow or Action to run")
		return
	}
	if in.Args == nil {
		in.Args = map[string]any{}
	}
	args, _ := json.Marshal(in.Args)
	if len(args) > 64<<10 {
		platform.Error(w, 400, "Keep a Schedule's arguments under 64 KiB")
		return
	}
	// Procedures run with administrator rights, so only administrators
	// schedule them (before looking the Procedure up).
	if in.ProcedureID != "" && workspaces.Delegated(r.Context()) {
		platform.Error(w, 403, "Only administrators schedule Procedures")
		return
	}
	if in.ProcedureID != "" && (len(in.Args) > 0 || in.CheckActionID != "") {
		platform.Error(w, 400, "Procedures take no arguments or checks; run a Flow or an Action instead")
		return
	}
	var next time.Time
	if in.Kind == "once" {
		if in.RunAt == nil || in.RunAt.Before(time.Now().Add(-time.Minute)) || in.RunAt.After(time.Now().AddDate(5, 0, 0)) {
			platform.Error(w, 400, "Choose a future date and time to run once")
			return
		}
		if in.Timezone == "" {
			in.Timezone = "UTC"
		}
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			platform.Error(w, 400, "Unknown timezone")
			return
		}
		in.Expression, next = "", in.RunAt.UTC()
	} else {
		in.RunAt = nil
		times, err := upcoming(in.Expression, in.Timezone, time.Now())
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		next = times[0]
	}
	// The target is a Procedure, Flow or Action; the Schedule lives in its
	// workspace.
	target, targetID := "procedures", in.ProcedureID
	if in.FlowID != "" {
		target, targetID = "flows", in.FlowID
	} else if in.ActionID != "" {
		target, targetID = "actions", in.ActionID
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Schedule storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var workspace string
	if err = tx.QueryRow(r.Context(), `SELECT workspace_id::text FROM `+target+` WHERE id::text=$1`, targetID).Scan(&workspace); err != nil {
		platform.Error(w, 409, "Could not save schedule. Reload stale edits, choose a unique name and an existing Procedure, Flow or Action.")
		return
	}
	for _, a := range []string{in.CheckActionID, in.ErrorHandlerID, in.RecoveryHandlerID} {
		var ok bool
		if a != "" && (tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM actions WHERE id::text=$1 AND workspace_id::text=$2)`, a, workspace).Scan(&ok) != nil || !ok) {
			platform.Error(w, 400, "Checks and handlers are Actions of the same workspace")
			return
		}
	}
	id := r.PathValue("id")
	if id != "" && m.managed(w, r, id) {
		return
	}
	// A workspace member schedules what they can edit, with checks and
	// handlers they can run; the Schedule then runs as them.
	if workspaces.Delegated(r.Context()) {
		kind := "flow"
		if in.ActionID != "" {
			kind = "action"
		}
		if level, _ := workspaces.CallerItemLevel(r.Context(), tx, kind, targetID); level < 3 {
			platform.Error(w, 403, "You need edit access to the "+title(kind)+" to schedule it")
			return
		}
		for _, a := range []string{in.CheckActionID, in.ErrorHandlerID, in.RecoveryHandlerID} {
			if level, _ := workspaces.CallerItemLevel(r.Context(), tx, "action", a); a != "" && level < 2 {
				platform.Error(w, 403, "You need run access to the Schedule's checks and handlers")
				return
			}
		}
	}
	u := platform.CurrentUser(r)
	// One primary Schedule per Flow or Action.
	if in.Primary {
		if _, err = tx.Exec(r.Context(), `UPDATE schedules SET is_primary=false WHERE is_primary AND COALESCE(action_id,flow_id,procedure_id)::text=$1 AND id::text<>$2`, targetID, id); err != nil {
			platform.Error(w, 500, "Could not save schedule")
			return
		}
	}
	values := []any{in.Name, nullable(in.ProcedureID), nullable(in.FlowID), nullable(in.ActionID), in.Kind, in.Expression, in.Timezone, in.RunAt, in.MissedPolicy,
		in.Enabled, next, u.ID, string(args), in.Primary, nullable(in.CheckActionID), nullable(in.ErrorHandlerID), nullable(in.RecoveryHandlerID), workspace}
	var version int
	if id == "" {
		id = platform.ID()
		err = tx.QueryRow(r.Context(), `INSERT INTO schedules(id,name,procedure_id,flow_id,action_id,kind,expression,timezone,run_at,missed_policy,enabled,next_run,owner_id,args,is_primary,
 check_action_id,error_handler_id,recovery_handler_id,workspace_id) VALUES($19,$1,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14,$15::uuid,$16::uuid,$17::uuid,$18::uuid)
 RETURNING version`, append(values, id)...).Scan(&version)
	} else {
		// A saved edit explicitly resets the cursor, ownership and poll state.
		// Accepted jobs survive edits. A Schedule lives in its target's
		// workspace, keeping its folder there.
		err = tx.QueryRow(r.Context(), `UPDATE schedules s SET name=$1,procedure_id=$2::uuid,flow_id=$3::uuid,action_id=$4::uuid,kind=$5,expression=$6,timezone=$7,run_at=$8,
 missed_policy=$9,enabled=$10,next_run=$11,owner_id=$12,args=$13::jsonb,is_primary=$14,check_action_id=$15::uuid,error_handler_id=$16::uuid,recovery_handler_id=$17::uuid,
 poll_state=CASE WHEN s.check_action_id IS DISTINCT FROM $15::uuid THEN NULL ELSE s.poll_state END,version=s.version+1,updated_at=now(),
 workspace_id=$18::uuid,folder_id=CASE WHEN s.workspace_id=$18::uuid THEN s.folder_id END WHERE s.id::text=$19 AND s.version=$20 RETURNING s.version`,
			append(values, id, in.Version)...).Scan(&version)
	}
	if err != nil {
		platform.Error(w, 409, "Could not save schedule. Reload stale edits, choose a unique name and an existing Procedure, Flow or Action.")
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
	// It reads nothing, so every member of a tenant may use it there.
	if tenant.Of(r.Context()) == tenant.Platform && !platform.RequireRole(w, r, "admin") {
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

// TimelineEntry is one occurrence on the timeline: upcoming ones have no
// outcome yet.
type TimelineEntry struct {
	ScheduleID string    `json:"scheduleId"`
	Name       string    `json:"name"`
	Target     string    `json:"target"`
	At         time.Time `json:"at"`
	Upcoming   bool      `json:"upcoming"`
	Outcome    string    `json:"outcome,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	JobID      string    `json:"jobId,omitempty"`
	JobState   string    `json:"jobState,omitempty"`
	RunState   string    `json:"runState,omitempty"`
}

// timeline lists past occurrences and upcoming ones together, for the
// hours before and after now (24 by default, at most 168).
func (m *Module) timeline(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours <= 0 {
		hours = 24
	}
	if hours > 168 {
		hours = 168
	}
	workspace := r.URL.Query().Get("workspace")
	now := time.Now().UTC()
	from, to := now.Add(-time.Duration(hours)*time.Hour), now.Add(time.Duration(hours)*time.Hour)
	out := []TimelineEntry{}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id WHERE s.enabled AND ($1='' OR s.workspace_id::text=$1)`, workspace)
	if err != nil {
		platform.Error(w, 500, "Could not load schedules")
		return
	}
	var list []Schedule
	for rows.Next() {
		if s, err := scan(rows); err == nil {
			list = append(list, s)
		}
	}
	rows.Close()
	allowed := map[string]bool{}
	for _, s := range list {
		allowed[s.ID] = m.readable(r, s.ID)
	}
	for _, s := range list {
		if !allowed[s.ID] {
			continue
		}
		kind, _, _ := s.target()
		var times []time.Time
		if s.Kind == "once" {
			times = []time.Time{s.NextRun}
		} else {
			times, _ = upcomingN(s.Expression, s.Timezone, now, 50)
			// A due occurrence not yet picked up is upcoming too.
			if s.NextRun.Before(now) {
				times = append([]time.Time{s.NextRun}, times...)
			}
		}
		for _, t := range times {
			if t.After(to) || s.EndsAt != nil && t.After(*s.EndsAt) {
				break
			}
			out = append(out, TimelineEntry{ScheduleID: s.ID, Name: s.Name, Target: kind, At: t, Upcoming: true})
		}
	}
	rows, err = m.DB.Query(r.Context(), `SELECT s.id,s.name,CASE WHEN s.flow_id IS NOT NULL THEN 'flow' WHEN s.action_id IS NOT NULL THEN 'action' ELSE 'procedure' END,
 o.due,o.outcome,o.detail,COALESCE(o.job_id::text,''),COALESCE(j.state,''),o.run_state FROM schedule_occurrences o JOIN schedules s ON s.id=o.schedule_id
 LEFT JOIN jobs j ON j.id=o.job_id WHERE o.due>=$1 AND ($2='' OR s.workspace_id::text=$2) ORDER BY o.due DESC LIMIT 500`, from, workspace)
	if err != nil {
		platform.Error(w, 500, "Could not load history")
		return
	}
	for rows.Next() {
		var e TimelineEntry
		if rows.Scan(&e.ScheduleID, &e.Name, &e.Target, &e.At, &e.Outcome, &e.Detail, &e.JobID, &e.JobState, &e.RunState) == nil {
			if _, known := allowed[e.ScheduleID]; !known {
				allowed[e.ScheduleID] = m.readable(r, e.ScheduleID)
			}
			if allowed[e.ScheduleID] {
				out = append(out, e)
			}
		}
	}
	rows.Close()
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > 1000 {
		out = out[:1000]
	}
	platform.JSON(w, 200, out)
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
	if m.managed(w, r, r.PathValue("id")) {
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
	rows, err := m.DB.Query(r.Context(), `SELECT o.id,o.due,o.recorded_at,o.outcome,o.detail,COALESCE(o.job_id::text,''),COALESCE(j.state,''),o.jobs::text[],o.run_state,
 COALESCE(o.check_job::text,''),COALESCE(o.handler_job::text,'') FROM schedule_occurrences o LEFT JOIN jobs j ON j.id=o.job_id WHERE o.schedule_id=$1 ORDER BY o.id DESC LIMIT 100`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 400, "Could not load schedule history")
		return
	}
	defer rows.Close()
	out := []Occurrence{}
	for rows.Next() {
		var o Occurrence
		if rows.Scan(&o.ID, &o.Due, &o.RecordedAt, &o.Outcome, &o.Detail, &o.JobID, &o.JobState, &o.Jobs, &o.RunState, &o.CheckJobID, &o.HandlerJobID) != nil {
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
