package runbooks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Run is one run of a Runbook: a record people advance step by step.
type Run struct {
	ID          string `json:"id"`
	Number      int64  `json:"number"`
	RunbookID   string `json:"runbookId"`
	RunbookName string `json:"runbookName"`
	// Version is the version it runs (0 for a test run of a draft);
	// Current is the Runbook's latest published version.
	Version     int         `json:"version"`
	Current     int         `json:"current"`
	Test        bool        `json:"test"`
	WorkspaceID string      `json:"workspaceId"`
	Title       string      `json:"title"`
	Subject     *Subject    `json:"subject,omitempty"`
	Incident    *IncidentID `json:"incident,omitempty"`
	State       string      `json:"state"`
	// Inputs are what Input steps recorded; secrets are shared values'
	// names, never values.
	Inputs     map[string]any `json:"inputs"`
	StartedBy  string         `json:"startedBy"`
	StartedAt  time.Time      `json:"startedAt"`
	FinishedAt *time.Time     `json:"finishedAt"`
	FinishedBy string         `json:"finishedBy,omitempty"`
	FinishNote string         `json:"finishNote,omitempty"`
	// Rev changes with every change, for 409s on stale writes.
	Rev        int         `json:"rev"`
	Definition *Definition `json:"definition,omitempty"`
	Steps      []RunStep   `json:"steps,omitempty"`
	Progress   Progress    `json:"progress"`
	// Participants are everyone who acted on it.
	Participants []string `json:"participants,omitempty"`
	// Can lists what the caller may do: act (manual steps), run (Run and
	// Approval steps, retry, abandon).
	Can []string `json:"can"`

	startedID string
}

// Subject is what a run is for: a Server or a Stack.
type Subject struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	ServerID string `json:"serverId,omitempty"`
}

// IncidentID names the incident a run is attached to.
type IncidentID struct {
	ID     string `json:"id"`
	Number int64  `json:"number"`
}

// RunStep is a step's state in a run.
type RunStep struct {
	StepID     string          `json:"stepId"`
	Position   int             `json:"position"`
	State      string          `json:"state"`
	ClaimedBy  string          `json:"claimedBy,omitempty"`
	Actor      string          `json:"actor,omitempty"`
	Answer     json.RawMessage `json:"answer,omitempty"`
	Note       string          `json:"note,omitempty"`
	JobID      string          `json:"jobId,omitempty"`
	ApprovalID string          `json:"approvalId,omitempty"`
	Attempt    int             `json:"attempt"`
	Output     string          `json:"output,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Message    string          `json:"message,omitempty"`
	StartedAt  *time.Time      `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
	Attempts   []Attempt       `json:"attempts,omitempty"`
	ref        string
}

// Attempt is an earlier attempt of a retried step.
type Attempt struct {
	Attempt    int             `json:"attempt"`
	State      string          `json:"state"`
	Actor      string          `json:"actor,omitempty"`
	Answer     json.RawMessage `json:"answer,omitempty"`
	Note       string          `json:"note,omitempty"`
	JobID      string          `json:"jobId,omitempty"`
	Message    string          `json:"message,omitempty"`
	StartedAt  *time.Time      `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
}

// StartInput starts a run.
type StartInput struct {
	Title string `json:"title"`
	// SubjectKind is environment (a Server) or stack.
	SubjectKind string `json:"subjectKind"`
	SubjectID   string `json:"subjectId"`
	// Incident is the incident's ID or number (INC-142).
	Incident string `json:"incident"`
	// Draft runs the draft as a test run, for developers.
	Draft bool `json:"draft"`
	// Version is the published version the person was shown and confirmed:
	// when set, a run of any other version is refused (409), so a Runbook
	// published again meanwhile never runs in place of the one they agreed
	// to. 0 runs the current published version.
	Version int `json:"version"`
}

// StepInput acts on a step.
type StepInput struct {
	Rev    int            `json:"rev"`
	Note   string         `json:"note"`
	Answer string         `json:"answer"`
	Values map[string]any `json:"values"`
	// User is who to assign the step to (a username; empty unassigns).
	User string `json:"user"`
}

// FinishInput finishes or abandons a run.
type FinishInput struct {
	Rev    int    `json:"rev"`
	Note   string `json:"note"`
	Failed bool   `json:"failed"`
}

const runColumns = `r.id::text,r.number,r.runbook_id::text,b.name,r.version,b.published_version,r.test,r.workspace_id::text,r.title,r.subject_kind,r.subject_id,r.subject_name,r.subject_server,
 COALESCE(r.incident_id::text,''),COALESCE(r.incident_number,0),r.state,r.inputs,r.started_by::text,r.started_by_name,r.started_at,r.finished_at,r.finished_by,r.finish_note,r.rev,r.definition`

const runFrom = ` FROM runbook_runs r JOIN runbooks b ON b.id=r.runbook_id `

func scanRun(row pgx.Row) (Run, error) {
	var run Run
	var subjectKind, subjectID, subjectName, subjectServer, incident string
	var number int64
	var inputs, def []byte
	err := row.Scan(&run.ID, &run.Number, &run.RunbookID, &run.RunbookName, &run.Version, &run.Current, &run.Test, &run.WorkspaceID, &run.Title, &subjectKind, &subjectID, &subjectName, &subjectServer,
		&incident, &number, &run.State, &inputs, &run.startedID, &run.StartedBy, &run.StartedAt, &run.FinishedAt, &run.FinishedBy, &run.FinishNote, &run.Rev, &def)
	if err != nil {
		return run, err
	}
	if subjectKind != "" {
		run.Subject = &Subject{Kind: subjectKind, ID: subjectID, Name: subjectName, ServerID: subjectServer}
	}
	if incident != "" {
		run.Incident = &IncidentID{ID: incident, Number: number}
	}
	run.Inputs = map[string]any{}
	_ = json.Unmarshal(inputs, &run.Inputs)
	run.Definition = &Definition{}
	_ = json.Unmarshal(def, run.Definition)
	run.Can = []string{}
	return run, nil
}

const stepColumns = `step_id,position,state,claimed_by,actor,answer,note,COALESCE(job_id::text,''),COALESCE(approval_id::text,''),attempt,output,result,message,started_at,finished_at,ref`

func scanStep(row pgx.Row) (RunStep, error) {
	var s RunStep
	err := row.Scan(&s.StepID, &s.Position, &s.State, &s.ClaimedBy, &s.Actor, &s.Answer, &s.Note, &s.JobID, &s.ApprovalID, &s.Attempt, &s.Output, &s.Result, &s.Message, &s.StartedAt, &s.FinishedAt, &s.ref)
	return s, err
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (m *Module) steps(ctx context.Context, q querier, runID string) ([]RunStep, error) {
	rows, err := q.Query(ctx, `SELECT `+stepColumns+` FROM runbook_run_steps WHERE run_id::text=$1 ORDER BY position`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunStep{}
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func progress(def *Definition, steps []RunStep) Progress {
	p := Progress{Total: len(steps)}
	for _, s := range steps {
		if s.State == "done" || s.State == "skipped" {
			p.Done++
		} else if p.Current == "" {
			for _, d := range def.Steps {
				if d.ID == s.StepID {
					p.Current = d.Title
				}
			}
		}
	}
	return p
}

// runInfos reads short views of runs (where is the query's tail).
func (m *Module) runInfos(ctx context.Context, where string, args ...any) ([]RunInfo, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.number,r.state,r.started_at,
 (SELECT count(*) FROM runbook_run_steps s WHERE s.run_id=r.id AND s.state IN ('done','skipped')),(SELECT count(*) FROM runbook_run_steps s WHERE s.run_id=r.id),
 COALESCE((SELECT x.step_id FROM runbook_run_steps x WHERE x.run_id=r.id AND x.state NOT IN ('done','skipped') ORDER BY x.position LIMIT 1),''),r.definition
 FROM runbook_runs r `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunInfo{}
	for rows.Next() {
		var i RunInfo
		var current string
		var def Definition
		if err = rows.Scan(&i.ID, &i.Number, &i.State, &i.Started, &i.Progress.Done, &i.Progress.Total, &current, &def); err != nil {
			return nil, err
		}
		for _, s := range def.Steps {
			if s.ID == current {
				i.Progress.Current = s.Title
			}
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// runAccess is what u may do on a run: read; act on manual steps; run.
// Responders on the run's incident may do its manual steps even as
// viewers.
func (m *Module) runAccess(ctx context.Context, u platform.User, run Run) (read, act, runs bool) {
	level := m.level(ctx, u, run.RunbookID)
	responder := run.Incident != nil && m.Responder != nil && m.Responder(ctx, run.Incident.ID, u.ID)
	return level >= levelRead || responder, level >= levelRun || responder, level >= levelRun
}

func (m *Module) loadRun(w http.ResponseWriter, r *http.Request) (Run, bool) {
	ctx := r.Context()
	ref := strings.TrimPrefix(strings.ToUpper(r.PathValue("id")), "RUN-")
	where := "r.id::text=$1"
	if _, err := strconv.ParseInt(ref, 10, 64); err == nil {
		where = "r.number::text=$1"
	} else {
		ref = r.PathValue("id")
	}
	run, err := scanRun(m.DB.QueryRow(ctx, `SELECT `+runColumns+runFrom+`WHERE `+where, ref))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return run, false
	}
	read, act, runs := m.runAccess(ctx, platform.CurrentUser(r), run)
	if !read {
		platform.Error(w, 404, "Run not found")
		return run, false
	}
	if act && run.State == "running" {
		run.Can = append(run.Can, "act")
	}
	if runs && run.State == "running" {
		run.Can = append(run.Can, "run")
	}
	if run.Steps, err = m.steps(ctx, m.DB, run.ID); err != nil {
		platform.Error(w, 500, "Could not load the run")
		return run, false
	}
	attempts, _ := m.DB.Query(ctx, `SELECT step_id,attempt,state,actor,answer,note,COALESCE(job_id::text,''),message,started_at,finished_at FROM runbook_run_attempts WHERE run_id::text=$1 ORDER BY step_id,attempt`, run.ID)
	if attempts != nil {
		for attempts.Next() {
			var step string
			var a Attempt
			if attempts.Scan(&step, &a.Attempt, &a.State, &a.Actor, &a.Answer, &a.Note, &a.JobID, &a.Message, &a.StartedAt, &a.FinishedAt) == nil {
				for i := range run.Steps {
					if run.Steps[i].StepID == step {
						run.Steps[i].Attempts = append(run.Steps[i].Attempts, a)
					}
				}
			}
		}
		attempts.Close()
	}
	people := map[string]bool{run.StartedBy: true}
	run.Participants = []string{run.StartedBy}
	for _, s := range run.Steps {
		if s.Actor != "" && !people[s.Actor] {
			people[s.Actor] = true
			run.Participants = append(run.Participants, s.Actor)
		}
	}
	run.Progress = progress(run.Definition, run.Steps)
	return run, true
}

func (m *Module) getRun(w http.ResponseWriter, r *http.Request) {
	if run, ok := m.loadRun(w, r); ok {
		platform.JSON(w, 200, run)
	}
}

// RunList is a page of runs.
type RunList struct {
	Runs []Run `json:"runs"`
}

func (m *Module) runs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 200 {
		limit = 50
	}
	incident := ""
	if ref := q.Get("incident"); ref != "" {
		if m.Incident == nil {
			platform.JSON(w, 200, RunList{Runs: []Run{}})
			return
		}
		i, ok := m.Incident(r, ref)
		if !ok {
			platform.Error(w, 404, "Incident not found")
			return
		}
		incident = i.ID
	}
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+runFrom+`WHERE ($1='' OR r.runbook_id::text=$1) AND ($2='' OR r.incident_id::text=$2) AND ($3='' OR r.subject_kind=$3) AND ($4='' OR r.subject_id=$4)
 AND ($5='' OR r.state=$5) AND ($6='' OR r.workspace_id::text=$6) AND ($7 OR NOT r.test) ORDER BY r.started_at DESC LIMIT 500`,
		q.Get("runbook"), incident, q.Get("subjectKind"), q.Get("subjectId"), q.Get("state"), q.Get("workspace"), q.Get("runbook") != "")
	if err != nil {
		platform.Error(w, 500, "Could not list runs")
		return
	}
	all := []Run{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not list runs")
			return
		}
		all = append(all, run)
	}
	rows.Close()
	out := []Run{}
	for _, run := range all {
		if len(out) == limit {
			break
		}
		if read, _, _ := m.runAccess(ctx, u, run); !read {
			continue
		}
		if steps, err := m.steps(ctx, m.DB, run.ID); err == nil {
			run.Progress = progress(run.Definition, steps)
		}
		run.Definition = nil
		out = append(out, run)
	}
	platform.JSON(w, 200, RunList{Runs: out})
}

// subject reads a run's subject, which the person must be able to read.
func (m *Module) subject(ctx context.Context, u platform.User, kind, id string) (*Subject, error) {
	if kind == "" && id == "" {
		return nil, nil
	}
	if inTenant(ctx) {
		return nil, httpError{400, "Runs in a tenant have no subject"}
	}
	s := &Subject{Kind: kind, ID: id}
	var err error
	switch kind {
	case "environment":
		s.ServerID = id
		err = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, id).Scan(&s.Name)
	case "stack":
		err = m.DB.QueryRow(ctx, `SELECT s.name,s.environment_id::text FROM stacks s WHERE s.id::text=$1`, id).Scan(&s.Name, &s.ServerID)
	default:
		return nil, httpError{400, "A run's subject is a Server (environment) or a Stack"}
	}
	perm := map[string]string{"environment": "server", "stack": "stack"}[kind]
	if err != nil || (m.CanRead != nil && u.Role != "admin" && !m.CanRead(ctx, u.ID, perm, id)) {
		return nil, httpError{400, "Choose a Server or Stack you can read"}
	}
	return s, nil
}

func (m *Module) gate(ctx context.Context, c ChangeRequest) error {
	// The change calendar is the platform's.
	if m.Changes == nil || inTenant(ctx) {
		return nil
	}
	d, err := m.Changes(ctx, c)
	if err != nil {
		return httpError{503, "Could not check the change calendar"}
	}
	if !d.Allow {
		reason := d.Reason
		if reason == "" {
			reason = "Changes are frozen now"
		}
		return httpError{409, reason}
	}
	return nil
}

func (m *Module) start(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var in StartInput
	if !platform.Decode(w, r, &in) {
		return
	}
	need := levelRun
	if in.Draft {
		need = levelWrite
	}
	b, ok := m.load(w, r, r.PathValue("id"), need)
	if !ok {
		return
	}
	if b.DeletedAt != nil {
		platform.Error(w, 409, "This Runbook is deleted; restore it to run it")
		return
	}
	def, version := b.Definition, b.Published
	if in.Draft {
		def, version = b.Draft, 0
		if def == nil {
			platform.Error(w, 409, "There is no draft to test")
			return
		}
	}
	if def == nil {
		platform.Error(w, 409, "Publish this Runbook before running it")
		return
	}
	if in.Version < 0 || (in.Version != 0 && in.Draft) {
		platform.Error(w, 400, "version is a published version; test runs of a draft take none")
		return
	}
	if in.Version != 0 && in.Version != version {
		platform.Error(w, 409, fmt.Sprintf("This Runbook was published again (version %d) since you confirmed version %d; review it and start again", version, in.Version))
		return
	}
	subject, err := m.subject(ctx, u, in.SubjectKind, in.SubjectID)
	if err != nil {
		writeErr(w, err)
		return
	}
	var incident *IncidentRef
	if in.Incident != "" {
		if in.Draft {
			platform.Error(w, 400, "Test runs of a draft are not attached to incidents")
			return
		}
		if m.Incident == nil {
			platform.Error(w, 400, "Incidents are unavailable")
			return
		}
		i, ok := m.Incident(r, in.Incident)
		if !ok {
			platform.Error(w, 400, "Incident not found")
			return
		}
		incident = &i
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		parts := []string{b.Name}
		if subject != nil {
			parts = append(parts, subject.Name)
		}
		if incident != nil {
			parts = append(parts, "INC-"+strconv.FormatInt(incident.Number, 10))
		}
		in.Title = strings.Join(parts, " · ")
	}
	if len(in.Title) > 200 {
		platform.Error(w, 400, "Keep the title under 200 characters")
		return
	}
	changes := slices.ContainsFunc(def.Steps, Step.MakesChange)
	if changes {
		c := ChangeRequest{Kind: "runbook.start", WorkspaceID: b.WorkspaceID, RunbookID: b.ID, Actor: u}
		if subject != nil {
			c.SubjectKind, c.SubjectID = subject.Kind, subject.ID
		}
		if incident != nil {
			c.IncidentID = incident.ID
		}
		if err := m.gate(ctx, c); err != nil {
			writeErr(w, err)
			return
		}
	}
	id := platform.ID()
	err = m.tx(ctx, func(tx pgx.Tx) error {
		var kind, sid, sname, server string
		if subject != nil {
			kind, sid, sname, server = subject.Kind, subject.ID, subject.Name, subject.ServerID
		}
		var incidentID, incidentNumber any
		if incident != nil {
			incidentID, incidentNumber = incident.ID, incident.Number
		}
		var number int64
		if err := tx.QueryRow(ctx, `INSERT INTO runbook_runs(id,runbook_id,version,definition,test,workspace_id,title,subject_kind,subject_id,subject_name,subject_server,incident_id,incident_number,started_by,started_by_name)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING number`,
			id, b.ID, version, def, in.Draft, b.WorkspaceID, in.Title, kind, sid, sname, server, incidentID, incidentNumber, u.ID, u.Username).Scan(&number); err != nil {
			return err
		}
		for i, s := range def.Steps {
			if _, err := tx.Exec(ctx, `INSERT INTO runbook_run_steps(run_id,step_id,position) VALUES($1,$2,$3)`, id, s.ID, i); err != nil {
				return err
			}
		}
		if incident != nil && m.IncidentEvent != nil {
			if err := m.IncidentEvent(ctx, tx, incident.ID, "runbook.start", u, "Started Runbook "+b.Name+" (RUN-"+strconv.FormatInt(number, 10)+")",
				map[string]any{"runId": id, "runNumber": number, "runbookId": b.ID, "link": "#runbook-run/" + strconv.FormatInt(number, 10)}); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "runbook.run.start", id, "success", nil, map[string]any{"runbook": b.Name, "version": version, "test": in.Draft, "subject": subject, "incident": incidentID})
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	r.SetPathValue("id", id)
	run, ok := m.loadRun(w, r)
	if ok {
		platform.JSON(w, 201, run)
	}
}

// vars are a run's placeholder values.
func vars(run Run) map[string]any {
	v := map[string]any{"run.id": run.ID, "run.number": run.Number}
	for k, x := range run.Inputs {
		v["inputs."+k] = x
	}
	if s := run.Subject; s != nil {
		v["subject.id"], v["subject.kind"], v["subject.name"], v["subject.serverId"] = s.ID, s.Kind, s.Name, s.ServerID
	}
	if i := run.Incident; i != nil {
		v["incident.id"], v["incident.number"] = i.ID, i.Number
	}
	return v
}

var sharedName = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,128}$`)

// stepAction carries out done, answer, input, run, retry, cancel, skip,
// assign and approval on a step.
func (m *Module) stepAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	action := r.PathValue("action")
	if !slices.Contains([]string{"done", "answer", "input", "run", "retry", "cancel", "skip", "assign", "approval"}, action) {
		platform.Error(w, 404, "Unknown step action")
		return
	}
	run, ok := m.loadRun(w, r)
	if !ok {
		return
	}
	var in StepInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > maxNote {
		platform.Error(w, 400, "Keep notes under 4000 characters")
		return
	}
	stepID := r.PathValue("step")
	var def Step
	found := false
	for _, s := range run.Definition.Steps {
		if s.ID == stepID {
			def, found = s, true
		}
	}
	if !found {
		platform.Error(w, 404, "Step not found")
		return
	}
	if run.State != "running" {
		platform.Error(w, 409, "This run has finished")
		return
	}
	needsRun := def.Runs() || def.Kind == Approval || action == "cancel" || action == "run" || action == "approval"
	if needsRun && !slices.Contains(run.Can, "run") {
		platform.Error(w, 403, "You need the operator role in this Runbook's workspace for this step")
		return
	}
	if !slices.Contains(run.Can, "act") {
		platform.Error(w, 403, "You may not act on this run")
		return
	}
	var job string
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var rev int
		if err := tx.QueryRow(ctx, `SELECT rev FROM runbook_runs WHERE id::text=$1 AND state='running' FOR UPDATE`, run.ID).Scan(&rev); err != nil {
			return httpError{409, "This run has finished"}
		}
		if in.Rev != 0 && in.Rev != rev {
			return httpError{409, "Someone else updated this run; it has been refreshed"}
		}
		step, err := scanStep(tx.QueryRow(ctx, `SELECT `+stepColumns+` FROM runbook_run_steps WHERE run_id::text=$1 AND step_id=$2 FOR UPDATE`, run.ID, stepID))
		if err != nil {
			return err
		}
		set := map[string]any{}
		event, body := "", ""
		switch action {
		case "done":
			if def.Kind != Instruction || !slices.Contains([]string{"pending", "failed"}, step.State) {
				return httpError{409, "Only a pending instruction can be marked done"}
			}
			if def.MakesChange() {
				c := ChangeRequest{Kind: "runbook.step", WorkspaceID: run.WorkspaceID, RunbookID: run.RunbookID, RunID: run.ID, StepID: def.ID, Actor: u, Manual: true, Title: run.Title + " · " + def.Title}
				if run.Subject != nil {
					c.SubjectKind, c.SubjectID = run.Subject.Kind, run.Subject.ID
				}
				if run.Incident != nil {
					c.IncidentID = run.Incident.ID
				}
				if err := m.gate(ctx, c); err != nil {
					return err
				}
			}
			set["state"], event, body = "done", "runbook.step", "Done: "+def.Title
		case "answer":
			if def.Kind != Check || !slices.Contains([]string{"pending", "failed"}, step.State) {
				return httpError{409, "Only a pending Check can be answered"}
			}
			i := slices.IndexFunc(def.Answers, func(a Answer) bool { return a.Label == in.Answer })
			if i < 0 {
				return httpError{400, "Choose one of the step's answers"}
			}
			if def.NoteRequired && in.Note == "" {
				return httpError{400, "This check needs a note"}
			}
			raw, _ := json.Marshal(map[string]any{"answer": in.Answer, "pass": def.Answers[i].Pass})
			set["answer"] = raw
			if def.Answers[i].Pass {
				set["state"] = "done"
			} else {
				set["state"], set["message"] = "failed", "Answered "+in.Answer
			}
			event, body = "runbook.step", def.Title+": "+in.Answer
		case "input":
			if def.Kind != InputStep || !slices.Contains([]string{"pending", "failed"}, step.State) {
				return httpError{409, "Only a pending Input can be filled in"}
			}
			values, err := inputValues(def, in.Values)
			if err != nil {
				return httpError{400, err.Error()}
			}
			raw, _ := json.Marshal(values)
			if _, err := tx.Exec(ctx, `UPDATE runbook_runs SET inputs=inputs||$2::jsonb WHERE id::text=$1`, run.ID, raw); err != nil {
				return err
			}
			set["answer"], set["state"], event, body = raw, "done", "runbook.step", "Recorded: "+def.Title
		case "run":
			if !def.Runs() || !slices.Contains([]string{"pending", "failed"}, step.State) {
				return httpError{409, "Only a pending Run step can be run"}
			}
			if step.State == "failed" {
				if err := keepAttempt(ctx, tx, run.ID, step); err != nil {
					return err
				}
				set["attempt"] = step.Attempt + 1
			}
			if m.Prepare == nil || (m.CanRun != nil && !m.CanRun(ctx, u, def.Kind, def.Item)) {
				return httpError{403, "You need run access to this " + kindWord(def.Kind) + "; someone who has it can run this step"}
			}
			if def.MakesChange() {
				c := ChangeRequest{Kind: "runbook.step", WorkspaceID: run.WorkspaceID, RunbookID: run.RunbookID, RunID: run.ID, StepID: def.ID, Actor: u, Title: run.Title + " · " + def.Title}
				if run.Subject != nil {
					c.SubjectKind, c.SubjectID = run.Subject.Kind, run.Subject.ID
				}
				if run.Incident != nil {
					c.IncidentID = run.Incident.ID
				}
				if err := m.gate(ctx, c); err != nil {
					return err
				}
			}
			args := map[string]any{}
			if len(def.Arguments) > 0 {
				resolved, err := Resolve(def.Arguments, vars(run))
				if err != nil {
					return httpError{400, err.Error()}
				}
				args = resolved.(map[string]any)
			}
			start, err := m.Prepare(ctx, def.Kind, def.Item, args)
			if err != nil {
				return httpError{400, err.Error()}
			}
			ref := ""
			job, ref, err = start(ctx, tx, u)
			if err != nil {
				return httpError{400, err.Error()}
			}
			if ref == "" {
				ref = "job:" + job
			}
			set["state"], set["job_id"], set["ref"], set["output"], set["result"], set["message"], set["finished_at"] = "running", job, ref, "", nil, "", nil
			set["started_at"], event, body = time.Now(), "runbook.step", "Ran "+kindWord(def.Kind)+" for "+def.Title
		case "approval":
			if def.Kind != Approval || !slices.Contains([]string{"pending", "failed"}, step.State) {
				return httpError{409, "Only a pending Approval can be requested"}
			}
			if m.Approvals == nil {
				return httpError{503, "Approvals are unavailable"}
			}
			if step.State == "failed" {
				if err := keepAttempt(ctx, tx, run.ID, step); err != nil {
					return err
				}
				set["attempt"] = step.Attempt + 1
			}
			attempt := step.Attempt
			if a, ok := set["attempt"].(int); ok {
				attempt = a
			}
			a, err := m.Approvals.Open(ctx, approvalRequest(run, def, attempt, in.Note, u))
			if err != nil {
				return httpError{400, err.Error()}
			}
			set["state"], set["approval_id"], set["started_at"], set["message"] = "waiting", a.ID, time.Now(), ""
			event, body = "runbook.step", "Asked for approval: "+def.Title
		case "retry":
			if step.State != "failed" {
				return httpError{409, "Only a failed step can be retried"}
			}
			if err := keepAttempt(ctx, tx, run.ID, step); err != nil {
				return err
			}
			set["state"], set["attempt"], set["answer"], set["note"], set["job_id"], set["ref"], set["approval_id"] = "pending", step.Attempt+1, nil, "", nil, "", nil
			set["output"], set["result"], set["message"], set["started_at"], set["finished_at"], set["actor"] = "", nil, "", nil, nil, ""
			in.Note = ""
		case "cancel":
			switch step.State {
			case "running":
				if m.Cancel != nil && step.JobID != "" {
					if err := m.Cancel(ctx, step.JobID); err != nil {
						return httpError{409, "The execution could not be cancelled"}
					}
				}
				// The execution's end marks the step failed.
				body = "Cancelled: " + def.Title
				_, err := tx.Exec(ctx, `UPDATE runbook_run_steps SET message='Cancel requested' WHERE run_id::text=$1 AND step_id=$2`, run.ID, stepID)
				if err != nil {
					return err
				}
			case "waiting":
				if m.Approvals != nil {
					m.Approvals.Close(ctx, "runbook", approvalRun(run.ID, stepID))
				}
				set["state"], set["message"] = "failed", "Approval cancelled"
				body = "Cancelled approval: " + def.Title
			default:
				return httpError{409, "Only running steps and waiting approvals can be cancelled"}
			}
			event = "runbook.step"
		case "skip":
			if !slices.Contains([]string{"pending", "failed"}, step.State) {
				return httpError{409, "Only pending and failed steps can be skipped"}
			}
			if !def.Optional && in.Note == "" {
				return httpError{400, "Say why you are skipping this step"}
			}
			set["state"], event, body = "skipped", "runbook.step", "Skipped: "+def.Title
		case "assign":
			name := strings.TrimSpace(in.User)
			if name != "" {
				var exists bool
				if inTenant(ctx) {
					_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN tenant_members x ON x.user_id=u.id AND x.tenant_id=$2 AND x.removed_at IS NULL WHERE u.username=$1 AND u.status='active')`, name, int64(tenant.Of(ctx))).Scan(&exists)
				} else {
					_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username=$1 AND status='active')`, name).Scan(&exists)
				}
				if !exists {
					return httpError{400, "Unknown user"}
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE runbook_run_steps SET claimed_by=$3 WHERE run_id::text=$1 AND step_id=$2`, run.ID, stepID, name); err != nil {
				return err
			}
		}
		if s, ok := set["state"].(string); ok {
			if s == "done" || s == "skipped" || s == "failed" {
				set["finished_at"] = time.Now()
			}
			if action != "retry" {
				set["actor"] = u.Username
				set["note"] = in.Note
			}
		}
		if len(set) > 0 {
			cols, args := []string{}, []any{run.ID, stepID}
			keys := make([]string, 0, len(set))
			for k := range set {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				args = append(args, set[k])
				cols = append(cols, fmt.Sprintf("%s=$%d", k, len(args)))
			}
			if _, err := tx.Exec(ctx, `UPDATE runbook_run_steps SET `+strings.Join(cols, ",")+` WHERE run_id::text=$1 AND step_id=$2`, args...); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE runbook_runs SET rev=rev+1 WHERE id::text=$1`, run.ID); err != nil {
			return err
		}
		if event != "" && run.Incident != nil && m.IncidentEvent != nil && !run.Test {
			if in.Note != "" {
				body += ": " + in.Note
			}
			if err := m.IncidentEvent(ctx, tx, run.Incident.ID, event, u, body, map[string]any{"runId": run.ID, "runNumber": run.Number, "stepId": stepID, "link": "#runbook-run/" + strconv.FormatInt(run.Number, 10)}); err != nil {
				return err
			}
		}
		audit := map[string]any{"step": stepID, "action": action, "answer": in.Answer, "note": in.Note, "job": job}
		if action == "input" {
			// Values are named, not recorded: inputs are kept on the run.
			audit["fields"] = slices.Collect(func(yield func(string) bool) {
				for k := range in.Values {
					if !yield(k) {
						return
					}
				}
			})
		}
		return platform.AuditTx(ctx, tx, r, "runbook.run.step", run.ID, "success", nil, audit)
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	m.getRun(w, r)
}

// inputValues checks an Input step's values against its fields. Secret
// fields take a shared value's name.
func inputValues(def Step, values map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for _, f := range def.Fields {
		v, ok := values[f.Name]
		if s, isString := v.(string); !ok || v == nil || (isString && strings.TrimSpace(s) == "") {
			if f.Required {
				return nil, fmt.Errorf("%s is required", f.Label)
			}
			continue
		}
		switch f.Type {
		case "number":
			switch t := v.(type) {
			case float64:
				out[f.Name] = t
			case string:
				n, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
				if err != nil {
					return nil, fmt.Errorf("%s must be a number", f.Label)
				}
				out[f.Name] = n
			default:
				return nil, fmt.Errorf("%s must be a number", f.Label)
			}
		case "choice":
			s, _ := v.(string)
			if !slices.Contains(f.Choices, s) {
				return nil, fmt.Errorf("%s must be one of its choices", f.Label)
			}
			out[f.Name] = s
		case "secret":
			s, _ := v.(string)
			if !sharedName.MatchString(s) {
				return nil, fmt.Errorf("%s takes the name of a shared value, never the secret itself", f.Label)
			}
			out[f.Name] = s
		default:
			s, ok := v.(string)
			if !ok || len(s) > 2000 {
				return nil, fmt.Errorf("%s must be text of up to 2000 characters", f.Label)
			}
			out[f.Name] = strings.TrimSpace(s)
		}
	}
	for k := range values {
		if !slices.ContainsFunc(def.Fields, func(f Field) bool { return f.Name == k }) {
			return nil, fmt.Errorf("unknown field %s", k)
		}
	}
	return out, nil
}

// keepAttempt copies a step's attempt into its history before a retry.
func keepAttempt(ctx context.Context, tx pgx.Tx, runID string, s RunStep) error {
	var job any
	if s.JobID != "" {
		job = s.JobID
	}
	_, err := tx.Exec(ctx, `INSERT INTO runbook_run_attempts(run_id,step_id,attempt,state,actor,answer,note,job_id,output,result,message,started_at,finished_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT DO NOTHING`, runID, s.StepID, s.Attempt, s.State, s.Actor, s.Answer, s.Note, job, s.Output, s.Result, s.Message, s.StartedAt, s.FinishedAt)
	return err
}

func (m *Module) finish(w http.ResponseWriter, r *http.Request)  { m.end(w, r, false) }
func (m *Module) abandon(w http.ResponseWriter, r *http.Request) { m.end(w, r, true) }

// end finishes a run: completed when every step is done or skipped, or
// failed when the person says so; or abandons it, with a reason.
func (m *Module) end(w http.ResponseWriter, r *http.Request, abandon bool) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	run, ok := m.loadRun(w, r)
	if !ok {
		return
	}
	var in FinishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > maxNote {
		platform.Error(w, 400, "Keep notes under 4000 characters")
		return
	}
	if run.State != "running" {
		platform.Error(w, 409, "This run has finished")
		return
	}
	need := "act"
	if abandon {
		need = "run"
	}
	if !slices.Contains(run.Can, need) {
		platform.Error(w, 403, "You may not finish this run")
		return
	}
	state := "completed"
	switch {
	case abandon:
		if in.Note == "" {
			platform.Error(w, 400, "Say why you are abandoning this run")
			return
		}
		state = "abandoned"
	case in.Failed:
		state = "failed"
	default:
		for _, s := range run.Steps {
			if s.State != "done" && s.State != "skipped" {
				platform.Error(w, 409, "Finish or skip every step first, or finish the run as failed")
				return
			}
		}
	}
	for _, s := range run.Steps {
		if s.State == "running" && !abandon {
			platform.Error(w, 409, "Wait for running steps to end, or cancel them")
			return
		}
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE runbook_runs SET state=$3,finished_at=now(),finished_by=$4,finish_note=$5,rev=rev+1 WHERE id::text=$1 AND state='running' AND ($2=0 OR rev=$2)`, run.ID, in.Rev, state, u.Username, in.Note)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{409, "Someone else updated this run; it has been refreshed"}
		}
		for _, s := range run.Steps {
			if s.State == "running" && m.Cancel != nil && s.JobID != "" {
				_ = m.Cancel(ctx, s.JobID)
			}
			if s.State == "waiting" && m.Approvals != nil {
				m.Approvals.Close(ctx, "runbook", approvalRun(run.ID, s.StepID))
			}
		}
		if run.Incident != nil && m.IncidentEvent != nil && !run.Test {
			body := map[string]string{"completed": "Completed", "failed": "Finished as failed", "abandoned": "Abandoned"}[state] + " Runbook " + run.RunbookName
			if in.Note != "" {
				body += ": " + in.Note
			}
			if err := m.IncidentEvent(ctx, tx, run.Incident.ID, "runbook.finish", u, body, map[string]any{"runId": run.ID, "runNumber": run.Number, "state": state, "link": "#runbook-run/" + strconv.FormatInt(run.Number, 10)}); err != nil {
				return err
			}
		}
		action := "runbook.run.finish"
		if abandon {
			action = "runbook.run.abandon"
		}
		return platform.AuditTx(ctx, tx, r, action, run.ID, "success", nil, map[string]any{"state": state, "note": in.Note})
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	if m.Ended != nil && !run.Test && !inTenant(ctx) {
		run.State = state
		go m.Ended(context.WithoutCancel(ctx), run)
	}
	m.getRun(w, r)
}

// output is a running or finished Run step's masked output: the live
// execution's while it runs, the kept excerpt afterwards. People see it
// when they may read the item it ran, or ran it themselves.
func (m *Module) output(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	run, ok := m.loadRun(w, r)
	if !ok {
		return
	}
	idx := slices.IndexFunc(run.Steps, func(s RunStep) bool { return s.StepID == r.PathValue("step") })
	if idx < 0 {
		platform.Error(w, 404, "Step not found")
		return
	}
	s := run.Steps[idx]
	var def Step
	for _, d := range run.Definition.Steps {
		if d.ID == s.StepID {
			def = d
		}
	}
	if def.Runs() && u.Role != "admin" && s.Actor != u.Username {
		level, _ := itemLevel(ctx, m, u, def.Kind, def.Item)
		if level < levelRead {
			platform.Error(w, 403, "You may not read this "+kindWord(def.Kind)+"'s output")
			return
		}
	}
	out := s.Output
	if s.State == "running" && s.JobID != "" && m.Output != nil {
		out = tail(m.Output(ctx, s.JobID))
	}
	platform.JSON(w, 200, map[string]string{"output": out, "state": s.State})
}

func tail(s string) string {
	if len(s) <= maxExcerpt {
		return s
	}
	return "…" + s[len(s)-maxExcerpt:]
}

func itemLevel(ctx context.Context, m *Module, u platform.User, kind, id string) (int, bool) {
	return workspaces.ItemLevel(ctx, m.DB, u, kind, id)
}

// approvalRun is the approval run ID of a run's step.
func approvalRun(runID, stepID string) string { return runID + ":" + stepID }

// publishRun tells open views a run changed, for changes made outside a
// request (requests publish on their own).
func publishRun(ctx context.Context, q execer, runID string, number int64) {
	_ = live.Publish(ctx, q, "/runbook-runs/"+runID)
	_ = live.Publish(ctx, q, "/runbook-runs/"+strconv.FormatInt(number, 10))
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}
