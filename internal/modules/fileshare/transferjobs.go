package fileshare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Transfer Jobs (§12.3) are a form over a Flow named "Transfer: <name>"
// with one File Transfer node, a Schedule and an optional alert on
// failure. The Flow is the truth: once it is changed in the Flow Builder
// the form is read-only. The job row keeps the form's values and the last
// runs' counts.

// TransferEndView is an end with its share's or connection's name.
type TransferEndView struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Path string `json:"path"`
	Name string `json:"name"`
}

// TransferOptions are what to transfer and how.
type TransferOptions struct {
	Include         []string `json:"include"`
	Exclude         []string `json:"exclude"`
	NewerThanDays   int      `json:"newerThanDays"`
	LargerThan      int64    `json:"largerThan"`
	Overwrite       string   `json:"overwrite"`
	Verify          string   `json:"verify"`
	MirrorDeletions bool     `json:"mirrorDeletions"`
}

// TransferSchedule is when a job runs: manual (Only When Run), minutes or
// hours (every Every), daily (at Time), weekly (on Weekdays at Time) or
// cron (Expression), in Timezone.
type TransferSchedule struct {
	Kind       string   `json:"kind"`
	Every      int      `json:"every,omitempty"`
	Time       string   `json:"time,omitempty"`
	Weekdays   []string `json:"weekdays,omitempty"`
	Expression string   `json:"expression,omitempty"`
	Timezone   string   `json:"timezone,omitempty"`
}

// TransferRun is one run of a job, from the Flow's runs and the counts
// the File Transfer node kept.
type TransferRun struct {
	RunID        string     `json:"runId"`
	State        string     `json:"state"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	Actor        string     `json:"actor"`
	Copied       int        `json:"copied"`
	Bytes        int64      `json:"bytes"`
	Skipped      int        `json:"skipped"`
	Moved        int        `json:"moved"`
	Trashed      int        `json:"trashed"`
	Failed       int        `json:"failed"`
	FirstFailure string     `json:"firstFailure,omitempty"`
}

// TransferJob is a Transfer Job.
type TransferJob struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	WorkspaceID string `json:"workspaceId"`
	FlowID      string `json:"flowId"`
	// EditedInFlowBuilder says the Flow changed outside this form, which
	// is then read-only; FlowMissing that the Flow was deleted.
	EditedInFlowBuilder bool             `json:"editedInFlowBuilder"`
	FlowMissing         bool             `json:"flowMissing,omitempty"`
	Mode                string           `json:"mode"`
	Source              TransferEndView  `json:"source"`
	Target              TransferEndView  `json:"target"`
	Options             TransferOptions  `json:"options"`
	Schedule            TransferSchedule `json:"schedule"`
	Alerters            []string         `json:"alerters"`
	OwnerID             string           `json:"ownerId"`
	Owner               string           `json:"owner"`
	CreatedAt           time.Time        `json:"createdAt"`
	UpdatedAt           time.Time        `json:"updatedAt"`
	Version             int              `json:"version"`
	NextRun             *time.Time       `json:"nextRun"`
	Runs                []TransferRun    `json:"runs"`
	flowVersion         int
	stored              []map[string]any
}

// TransferJobInput creates or changes a job.
type TransferJobInput struct {
	Name        string            `json:"name"`
	WorkspaceID string            `json:"workspaceId"`
	Mode        string            `json:"mode"`
	Source      flows.TransferEnd `json:"source"`
	Target      flows.TransferEnd `json:"target"`
	Options     TransferOptions   `json:"options"`
	Schedule    TransferSchedule  `json:"schedule"`
	Alerters    []string          `json:"alerters"`
	Version     int               `json:"version"`
}

// TransferJobRun asks for a run: DryRun lists what would happen at once,
// otherwise the Flow is queued.
type TransferJobRun struct {
	DryRun bool `json:"dryRun"`
}

const transferJobColumns = `j.id::text,j.name,j.workspace_id::text,j.flow_id::text,j.flow_version,j.mode,j.source,j.target,j.options,j.schedule,j.alerters,
 coalesce(j.owner_id::text,''),coalesce(u.username,''),j.created_at,j.updated_at,j.version,j.runs FROM file_transfer_jobs j LEFT JOIN users u ON u.id=j.owner_id`

func scanTransferJob(row pgx.Row) (TransferJob, error) {
	var j TransferJob
	var src, dst, opts, sched, runs []byte
	err := row.Scan(&j.ID, &j.Name, &j.WorkspaceID, &j.FlowID, &j.flowVersion, &j.Mode, &src, &dst, &opts, &sched, &j.Alerters,
		&j.OwnerID, &j.Owner, &j.CreatedAt, &j.UpdatedAt, &j.Version, &runs)
	if err != nil {
		return j, err
	}
	_ = json.Unmarshal(src, &j.Source)
	_ = json.Unmarshal(dst, &j.Target)
	_ = json.Unmarshal(opts, &j.Options)
	_ = json.Unmarshal(sched, &j.Schedule)
	_ = json.Unmarshal(runs, &j.stored)
	if j.Alerters == nil {
		j.Alerters = []string{}
	}
	return j, nil
}

func (m *Module) transferJob(ctx context.Context, id string) (TransferJob, error) {
	if !uuidPattern.MatchString(id) {
		return TransferJob{}, &hostinfo.Error{Status: 404, Message: "Transfer Job not found"}
	}
	j, err := scanTransferJob(m.DB.QueryRow(ctx, `SELECT `+transferJobColumns+` WHERE j.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, &hostinfo.Error{Status: 404, Message: "Transfer Job not found"}
	}
	return j, err
}

// complete adds the Flow's state, runs and next run.
func (m *Module) complete(ctx context.Context, j *TransferJob, runs int) {
	j.Runs = []TransferRun{}
	j.Source.Name, j.Target.Name = m.endName(ctx, j.Source), m.endName(ctx, j.Target)
	if m.Flows == nil {
		return
	}
	f, err := m.Flows.LoadFlow(ctx, j.FlowID)
	if err != nil {
		j.FlowMissing, j.EditedInFlowBuilder = true, true
		return
	}
	j.EditedInFlowBuilder = f.Version != j.flowVersion
	j.NextRun = m.Flows.NextRun(ctx, j.FlowID)
	list, err := m.Flows.RecentRuns(ctx, j.FlowID, runs)
	if err != nil {
		return
	}
	counts := map[string]map[string]any{}
	for _, s := range j.stored {
		if id, _ := s["run"].(string); id != "" {
			counts[id] = s
		}
	}
	for _, r := range list {
		t := TransferRun{RunID: r.JobID, State: r.State, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Actor: r.Actor}
		if c := counts[r.JobID]; c != nil {
			num := func(k string) int64 { v, _ := c[k].(float64); return int64(v) }
			t.Copied, t.Bytes, t.Skipped, t.Moved, t.Trashed, t.Failed = int(num("copied")), num("bytes"), int(num("skipped")), int(num("moved")), int(num("trashed")), int(num("failed"))
			t.FirstFailure, _ = c["firstFailure"].(string)
		}
		j.Runs = append(j.Runs, t)
	}
}

func (m *Module) endName(ctx context.Context, e TransferEndView) string {
	switch e.Kind {
	case "share":
		if s, err := m.Get(ctx, e.ID); err == nil {
			return s.Name
		}
	case "connection":
		if c, err := m.connection(ctx, e.ID); err == nil {
			return c.Name
		}
	}
	return ""
}

func (m *Module) listTransferJobs(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Transfer Jobs need File sharing management")
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+transferJobColumns+` ORDER BY lower(j.name)`)
	if err != nil {
		fail(w, err)
		return
	}
	list := []TransferJob{}
	for rows.Next() {
		j, err := scanTransferJob(rows)
		if err != nil {
			rows.Close()
			fail(w, err)
			return
		}
		list = append(list, j)
	}
	rows.Close()
	for i := range list {
		m.complete(ctx, &list[i], 1)
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getTransferJob(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Transfer Jobs need File sharing management")
		return
	}
	j, err := m.transferJob(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	m.complete(r.Context(), &j, 10)
	platform.JSON(w, 200, j)
}

var (
	scheduleTime = regexp.MustCompile(`^([01]?[0-9]|2[0-3]):[0-5][0-9]$`)
	weekdayNames = map[string]bool{"sun": true, "mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true}
)

// checkTransferJob checks a job's form and returns the File Transfer
// node's parameters.
func checkTransferJob(in *TransferJobInput) (map[string]any, error) {
	in.Name = strings.TrimSpace(in.Name)
	bad := func(msg string) (map[string]any, error) { return nil, &hostinfo.Error{Status: 400, Message: msg} }
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 70 {
		return bad("Name must contain 1–70 characters")
	}
	o := &in.Options
	if o.Overwrite == "" {
		o.Overwrite = "ifNewer"
	}
	if o.Verify == "" {
		o.Verify = "sha256"
	}
	if o.NewerThanDays < 0 || o.NewerThanDays > 3650 || o.LargerThan < 0 {
		return bad("Only Files Newer Than is 0 to 3650 days")
	}
	spec := flows.TransferSpec{Mode: in.Mode, Overwrite: o.Overwrite, Verify: o.Verify, MirrorDeletions: o.MirrorDeletions,
		Include: cleanPatterns(o.Include), Exclude: cleanPatterns(o.Exclude)}
	o.Include, o.Exclude = spec.Include, spec.Exclude
	if err := checkTransfer(spec); err != nil {
		return bad(err.Error())
	}
	for _, e := range []*flows.TransferEnd{&in.Source, &in.Target} {
		if e.Kind != "share" && e.Kind != "connection" {
			return bad("Source and Target are a share or a File Connection")
		}
		if !uuidPattern.MatchString(e.ID) {
			return bad("Choose the source and the target")
		}
		p, err := CleanPath(e.Path)
		if err != nil {
			return bad("A folder is not a valid path")
		}
		e.Path = p
	}
	s := &in.Schedule
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return bad("The time zone is not a known IANA name")
	}
	switch s.Kind {
	case "manual":
	case "minutes":
		if s.Every < 1 || s.Every > 59 {
			return bad("Every N minutes is 1 to 59")
		}
	case "hours":
		if s.Every < 1 || s.Every > 23 {
			return bad("Every N hours is 1 to 23")
		}
	case "daily", "weekly":
		if !scheduleTime.MatchString(s.Time) {
			return bad("Give the time as HH:MM")
		}
		if s.Kind == "weekly" {
			if len(s.Weekdays) == 0 {
				return bad("Choose the days to run on")
			}
			for _, d := range s.Weekdays {
				if !weekdayNames[d] {
					return bad("Days are sun, mon, tue, wed, thu, fri and sat")
				}
			}
		}
	case "cron":
		if strings.TrimSpace(s.Expression) == "" || len(s.Expression) > 200 {
			return bad("Give a cron expression, such as 0 2 * * *")
		}
	default:
		return bad("The schedule is manual, minutes, hours, daily, weekly or cron")
	}
	if len(in.Alerters) > 20 {
		return bad("Choose at most 20 Alerters")
	}
	return map[string]any{
		"sourceKind": in.Source.Kind, "sourceId": in.Source.ID, "sourcePath": in.Source.Path,
		"targetKind": in.Target.Kind, "targetId": in.Target.ID, "targetPath": in.Target.Path,
		"mode": in.Mode, "include": strings.Join(o.Include, ", "), "exclude": strings.Join(o.Exclude, ", "),
		"newerThanDays": o.NewerThanDays, "largerThan": o.LargerThan, "overwrite": o.Overwrite, "verify": o.Verify,
		"mirrorDeletions": o.MirrorDeletions, "dryRun": false,
	}, nil
}

func cleanPatterns(list []string) []string {
	out := []string{}
	for _, p := range list {
		out = append(out, flows.SplitPatterns(p)...)
	}
	return out
}

// transferGraph is a job's Flow: Start and (unless manual) Schedule into
// File Transfer; On Failure into Send Alert when Alerters are chosen.
func transferGraph(name string, in TransferJobInput, params map[string]any) *flows.Graph {
	g := &flows.Graph{Description: "Transfer Job " + name + ", saved from File Sharing → Transfer Jobs."}
	add := func(id, nodeName, typ string, x, y float64, p map[string]any) {
		g.Nodes = append(g.Nodes, flows.Node{ID: id, Name: nodeName, Type: typ, TypeVersion: 1, Position: [2]float64{x, y}, Parameters: p})
	}
	edge := func(from, to string) {
		g.Edges = append(g.Edges, flows.Edge{ID: from + "-" + to, Source: from, SourceHandle: "main", Target: to, TargetHandle: "main"})
	}
	add("start", "Start", "trigger.manual", 0, 0, map[string]any{})
	add("transfer", "File Transfer", flows.FileTransferType, 300, 80, params)
	edge("start", "transfer")
	s := in.Schedule
	sp := map[string]any{"timezone": s.Timezone, "missed": "skip"}
	switch s.Kind {
	case "minutes", "hours":
		sp["repeat"], sp["interval"], sp["every"], sp["minute"] = "interval", s.Kind, s.Every, 0
	case "daily":
		sp["repeat"], sp["interval"], sp["every"], sp["time"] = "interval", "days", 1, s.Time
	case "weekly":
		days := make([]any, len(s.Weekdays))
		for i, d := range s.Weekdays {
			days[i] = d
		}
		sp["repeat"], sp["interval"], sp["every"], sp["time"], sp["weekdays"] = "interval", "weeks", 1, s.Time, days
	case "cron":
		sp["repeat"], sp["expression"] = "cron", strings.Join(strings.Fields(s.Expression), " ")
	}
	if s.Kind != "manual" {
		add("schedule", "Schedule", "trigger.schedule", 0, 160, sp)
		edge("schedule", "transfer")
	}
	if len(in.Alerters) > 0 {
		alerters := make([]any, len(in.Alerters))
		for i, a := range in.Alerters {
			alerters[i] = a
		}
		add("failed", "On Failure", "trigger.error", 0, 320, map[string]any{})
		add("alert", "Send Alert", "wmi.alert", 300, 320, map[string]any{"mode": "notify", "alerters": alerters, "level": "warning",
			"title": "Transfer Job " + name + " failed", "message": "A run of Transfer Job " + name + " failed. Its run in Executions shows which files and why."})
		edge("failed", "alert")
	}
	return g
}

// saveTransferJob is POST /api/transfer-jobs and PUT /api/transfer-jobs/{id}.
func (m *Module) saveTransferJob(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Transfer Jobs need File sharing management")
		return
	}
	if m.Flows == nil {
		platform.Error(w, 503, "Transfer Jobs need Flows, which are unavailable")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var cur *TransferJob
	if id := r.PathValue("id"); id != "" {
		j, err := m.transferJob(ctx, id)
		if err != nil {
			fail(w, err)
			return
		}
		cur = &j
	}
	var in TransferJobInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if cur != nil {
		in.WorkspaceID = cur.WorkspaceID
		if in.Version != cur.Version {
			platform.Error(w, 409, "This Transfer Job changed since you opened it. Reload it before saving.")
			return
		}
	} else if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	params, err := checkTransferJob(&in)
	if err != nil {
		fail(w, err)
		return
	}
	if !workspaces.Exists(ctx, m.DB, in.WorkspaceID) {
		platform.Error(w, 400, "Choose an existing workspace")
		return
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, in.WorkspaceID) {
		return
	}
	// The ends are checked as the saver, who is who the job runs as.
	c := Caller{UserID: u.ID, Username: u.Username, Protocol: "job", Session: "job:check"}
	need := "read"
	if in.Mode == "move" {
		need = "move"
	}
	if _, _, err := m.openEnd(ctx, c, in.Source, need); err != nil {
		fail(w, prefixed("Source: ", err))
		return
	}
	if _, _, err := m.openEnd(ctx, c, in.Target, "write"); err != nil {
		fail(w, prefixed("Target: ", err))
		return
	}
	var taken bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_transfer_jobs WHERE lower(name)=lower($1) AND ($2='' OR id::text<>$2))`, in.Name, r.PathValue("id")).Scan(&taken)
	if taken {
		platform.Error(w, 409, "Another Transfer Job has that name")
		return
	}
	mg := flows.ManagedGraph{WorkspaceID: in.WorkspaceID, Name: "Transfer: " + in.Name, Graph: transferGraph(in.Name, in, params),
		Description: "Saved from File Sharing → Transfer Jobs."}
	if cur != nil {
		f, err := m.Flows.LoadFlow(ctx, cur.FlowID)
		if err != nil {
			platform.Error(w, 409, "The job's Flow was deleted")
			return
		}
		if f.Version != cur.flowVersion {
			platform.Error(w, 409, "The job's Flow was edited in the Flow Builder; change it there")
			return
		}
		mg.ID, mg.Version = cur.FlowID, f.Version
	}
	f, err := m.Flows.SaveGraph(ctx, u, mg)
	if err != nil {
		var se *flows.SaveError
		if errors.As(err, &se) {
			platform.Error(w, se.Status, se.Message)
		} else {
			platform.Error(w, 400, "The job's Flow could not be saved: "+err.Error())
		}
		return
	}
	src, _ := json.Marshal(in.Source)
	dst, _ := json.Marshal(in.Target)
	opts, _ := json.Marshal(in.Options)
	sched, _ := json.Marshal(in.Schedule)
	if in.Alerters == nil {
		in.Alerters = []string{}
	}
	id, action := r.PathValue("id"), "fileshare.transferjob.update"
	var tag pgconn.CommandTag
	if cur == nil {
		id, action = platform.ID(), "fileshare.transferjob.create"
		tag, err = m.DB.Exec(ctx, `INSERT INTO file_transfer_jobs(id,name,workspace_id,flow_id,flow_version,mode,source,target,options,schedule,alerters,owner_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, in.Name, in.WorkspaceID, f.ID, f.Version, in.Mode, src, dst, opts, sched, in.Alerters, u.ID)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE file_transfer_jobs SET name=$2,flow_version=$3,mode=$4,source=$5,target=$6,options=$7,schedule=$8,alerters=$9,owner_id=$10,
 updated_at=now(),version=version+1 WHERE id::text=$1 AND version=$11`, id, in.Name, f.Version, in.Mode, src, dst, opts, sched, in.Alerters, u.ID, in.Version)
	}
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This Transfer Job changed since you opened it. Reload it before saving.")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, id, "success", map[string]any{"name": in.Name, "flow": f.ID, "mode": in.Mode,
		"source": in.Source, "target": in.Target, "schedule": in.Schedule.Kind}))
	j, err := m.transferJob(ctx, id)
	if err != nil {
		fail(w, err)
		return
	}
	m.complete(ctx, &j, 10)
	platform.JSON(w, 200, j)
}

func prefixed(p string, err error) error {
	var h *hostinfo.Error
	if errors.As(err, &h) {
		return &hostinfo.Error{Status: h.Status, Message: p + h.Message}
	}
	return err
}

// runTransferJob is POST /api/transfer-jobs/{id}/run: a dry run answers
// at once with what would happen; a run is queued as the caller.
func (m *Module) runTransferJob(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Transfer Jobs need File sharing management")
		return
	}
	if m.Flows == nil {
		platform.Error(w, 503, "Transfer Jobs need Flows, which are unavailable")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	j, err := m.transferJob(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	var in TransferJobRun
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if in.DryRun {
		spec := flows.TransferSpec{UserID: u.ID, Username: u.Username, RunID: "dry-run", Mode: j.Mode,
			Source:  flows.TransferEnd{Kind: j.Source.Kind, ID: j.Source.ID, Path: j.Source.Path},
			Target:  flows.TransferEnd{Kind: j.Target.Kind, ID: j.Target.ID, Path: j.Target.Path},
			Include: j.Options.Include, Exclude: j.Options.Exclude, NewerThan: time.Duration(j.Options.NewerThanDays) * 24 * time.Hour,
			LargerThan: j.Options.LargerThan, Overwrite: j.Options.Overwrite, Verify: j.Options.Verify, MirrorDeletions: j.Options.MirrorDeletions, DryRun: true}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		res, err := m.Transfer(ctx, spec)
		if err != nil {
			fail(w, &hostinfo.Error{Status: 400, Message: err.Error()})
			return
		}
		platform.JSON(w, 200, res)
		return
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, j.WorkspaceID) {
		return
	}
	run, err := m.Flows.RunFlow(ctx, u, j.FlowID)
	if err != nil {
		var se *flows.SaveError
		if errors.As(err, &se) {
			platform.Error(w, se.Status, se.Message)
		} else {
			fail(w, err)
		}
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "fileshare.transferjob.run", j.ID, "success", map[string]any{"run": run}))
	platform.JSON(w, 202, map[string]string{"runId": run})
}
