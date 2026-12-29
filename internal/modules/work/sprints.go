package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Sprint is a time box of a scrum board: future, active (at most one per
// board) or closed. A closed sprint keeps its report.
type Sprint struct {
	ID          string        `json:"id"`
	BoardID     string        `json:"boardId"`
	ProjectID   string        `json:"projectId"`
	Name        string        `json:"name"`
	Goal        string        `json:"goal"`
	State       string        `json:"state"`
	StartsOn    *string       `json:"startsOn"`
	EndsOn      *string       `json:"endsOn"`
	Capacity    *float64      `json:"capacity"`
	StartedAt   *time.Time    `json:"startedAt"`
	CompletedAt *time.Time    `json:"completedAt"`
	Report      *SprintReport `json:"report"`
	Retro       Retro         `json:"retro"`
	Version     int           `json:"version"`
	// Issues, Estimate and Done are totals of the issues in it now, in
	// its board's estimation.
	Issues   int     `json:"issues"`
	Estimate float64 `json:"estimate"`
	Done     float64 `json:"done"`
}

// SprintInput creates or changes a sprint.
type SprintInput struct {
	Name     string   `json:"name"`
	Goal     string   `json:"goal"`
	StartsOn *string  `json:"startsOn"`
	EndsOn   *string  `json:"endsOn"`
	Capacity *float64 `json:"capacity"`
	Version  int      `json:"version"`
}

// CompleteInput ends a sprint: carryTo is "backlog" (the default), "new"
// (a new future sprint) or a future sprint's ID, for the issues not done.
type CompleteInput struct {
	CarryTo string `json:"carryTo"`
	Version int    `json:"version"`
}

// SprintIssues puts issues (keys or IDs) into a sprint or takes them out.
type SprintIssues struct {
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

// Retro is a sprint's retrospective.
type Retro struct {
	WentWell  string     `json:"wentWell"`
	ToImprove string     `json:"toImprove"`
	Actions   string     `json:"actions"`
	UpdatedBy string     `json:"updatedBy"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

// RetroInput changes a retrospective from its sprint's version.
type RetroInput struct {
	WentWell  string `json:"wentWell"`
	ToImprove string `json:"toImprove"`
	Actions   string `json:"actions"`
	Version   int    `json:"version"`
}

// SprintReport is what a sprint committed to and did, in its board's
// estimation (Unit).
type SprintReport struct {
	Unit         string        `json:"unit"`
	Committed    float64       `json:"committed"`
	Added        float64       `json:"added"`
	Removed      float64       `json:"removed"`
	Completed    float64       `json:"completed"`
	NotCompleted float64       `json:"notCompleted"`
	Issues       []ReportIssue `json:"issues"`
	CarriedTo    string        `json:"carriedTo,omitempty"`
}

// ReportIssue is one issue of a sprint report: done or not, and whether
// it came in after the start or left before the end.
type ReportIssue struct {
	Key      string  `json:"key"`
	Summary  string  `json:"summary"`
	Estimate float64 `json:"estimate"`
	Done     bool    `json:"done"`
	Added    bool    `json:"added"`
	Removed  bool    `json:"removed"`
}

// Backlog is a scrum board's planning view: the sprints not closed with
// their issues, then the backlog (a page), and the project's epics.
type Backlog struct {
	Sprints []SprintIssueList `json:"sprints"`
	Backlog IssuePage         `json:"backlog"`
	Epics   []Epic            `json:"epics"`
	// Versions are the project's unreleased versions.
	Versions []BacklogVersion `json:"versions"`
	Unit     string           `json:"unit"`
}

// SprintIssueList is a sprint with its issues in rank order (at most 500).
type SprintIssueList struct {
	Sprint
	Items []IssueRow `json:"items"`
}

// Epic is an epic of the project with its progress.
type Epic struct {
	ID       string  `json:"id"`
	Key      string  `json:"key"`
	Summary  string  `json:"summary"`
	Open     int     `json:"open"`
	Done     int     `json:"done"`
	Estimate float64 `json:"estimate"`
}

// sizePoints are what T-shirt sizes count for in totals and charts.
var sizePoints = map[string]float64{"xs": 1, "s": 2, "m": 3, "l": 5, "xl": 8, "xxl": 13}

// estimateSQL is an issue's estimate in a board's unit, as SQL over i.
func estimateSQL(unit string) string {
	switch unit {
	case "time":
		return "COALESCE(i.original_estimate,0)::float8/60"
	case "size":
		return "(CASE i.size WHEN 'xs' THEN 1 WHEN 's' THEN 2 WHEN 'm' THEN 3 WHEN 'l' THEN 5 WHEN 'xl' THEN 8 WHEN 'xxl' THEN 13 ELSE 0 END)::float8"
	case "count":
		return "1::float8"
	}
	return "COALESCE(i.story_points,0)::float8"
}

// measures are an issue's estimates in every unit, as sprint events keep
// them.
type measures struct {
	points  float64
	minutes int
	tshirt  float64
}

func (e measures) in(unit string) float64 {
	switch unit {
	case "time":
		return float64(e.minutes) / 60
	case "size":
		return e.tshirt
	case "count":
		return 1
	}
	return e.points
}

func readMeasures(ctx context.Context, q querier, issueID string) (measures, error) {
	var e measures
	var pts *float64
	var mins *int
	var size string
	err := q.QueryRow(ctx, `SELECT story_points::float8,original_estimate,size FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID).Scan(&pts, &mins, &size)
	if pts != nil {
		e.points = *pts
	}
	if mins != nil {
		e.minutes = *mins
	}
	e.tshirt = sizePoints[size]
	return e, err
}

func sprintEventTx(ctx context.Context, tx pgx.Tx, sprintID, issueID, kind string, e measures) error {
	_, err := tx.Exec(ctx, `INSERT INTO work_sprint_events(tenant_id,sprint_id,issue_id,kind,points,minutes,tshirt) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		tenantOf(ctx), sprintID, issueID, kind, e.points, e.minutes, e.tshirt)
	return err
}

// activeSprintOf is the started sprint an issue is in, or "".
func activeSprintOf(ctx context.Context, q querier, issueID string) string {
	var id string
	_ = q.QueryRow(ctx, `SELECT s.id::text FROM work_issues i JOIN work_sprints s ON s.id=i.sprint_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.id::text=$2 AND s.state='active'`, tenantOf(ctx), issueID).Scan(&id)
	return id
}

// enteredTx records that an issue entered a status (from is "" when it
// was created), for flow reports, and, in a started sprint, that it was
// done or reopened.
func enteredTx(ctx context.Context, tx pgx.Tx, issueID, projectID, from, to string) error {
	t := tenantOf(ctx)
	var fromID any
	if from != "" {
		fromID = from
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_status_log(tenant_id,issue_id,project_id,from_status,to_status) VALUES($1,$2,$3,$4,$5)`, t, issueID, projectID, fromID, to); err != nil {
		return err
	}
	if from == "" {
		return nil
	}
	var wasDone, isDone bool
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT category='done' FROM work_statuses WHERE tenant_id=$1 AND id::text=$2),false),
 COALESCE((SELECT category='done' FROM work_statuses WHERE tenant_id=$1 AND id::text=$3),false)`, t, from, to).Scan(&wasDone, &isDone); err != nil {
		return err
	}
	if wasDone == isDone {
		return nil
	}
	sprint := activeSprintOf(ctx, tx, issueID)
	if sprint == "" {
		return nil
	}
	e, err := readMeasures(ctx, tx, issueID)
	if err != nil {
		return err
	}
	kind := "done"
	if wasDone {
		kind = "reopened"
	}
	return sprintEventTx(ctx, tx, sprint, issueID, kind, e)
}

// estimateChangedTx records, for an issue in a started sprint, how much
// its estimates changed.
func estimateChangedTx(ctx context.Context, tx pgx.Tx, issueID string, before Issue) error {
	sprint := activeSprintOf(ctx, tx, issueID)
	if sprint == "" {
		return nil
	}
	now, err := readMeasures(ctx, tx, issueID)
	if err != nil {
		return err
	}
	var was measures
	if before.StoryPoints != nil {
		was.points = *before.StoryPoints
	}
	if before.OriginalEstimate != nil {
		was.minutes = *before.OriginalEstimate
	}
	was.tshirt = sizePoints[before.Size]
	d := measures{now.points - was.points, now.minutes - was.minutes, now.tshirt - was.tshirt}
	if d == (measures{}) {
		return nil
	}
	return sprintEventTx(ctx, tx, sprint, issueID, "estimate", d)
}

const sprintColumns = `s.id::text,s.board_id::text,s.project_id::text,s.name,s.goal,s.state,to_char(s.starts_on,'YYYY-MM-DD'),to_char(s.ends_on,'YYYY-MM-DD'),
 s.capacity::float8,s.started_at,s.completed_at,s.report,s.retro,s.version`

func scanSprint(row pgx.Row) (Sprint, error) {
	var s Sprint
	var report, retro []byte
	err := row.Scan(&s.ID, &s.BoardID, &s.ProjectID, &s.Name, &s.Goal, &s.State, &s.StartsOn, &s.EndsOn, &s.Capacity, &s.StartedAt, &s.CompletedAt, &report, &retro, &s.Version)
	if err != nil {
		return s, err
	}
	if len(report) > 0 && string(report) != "null" {
		s.Report = &SprintReport{}
		_ = json.Unmarshal(report, s.Report)
	}
	_ = json.Unmarshal(retro, &s.Retro)
	return s, nil
}

// totals fills a sprint's issue count and estimates, of the issues the
// person sees.
func (m *Module) totals(ctx context.Context, v Viewer, s *Sprint, unit string) error {
	return m.DB.QueryRow(ctx, `SELECT count(*),COALESCE(sum(`+estimateSQL(unit)+`),0),COALESCE(sum(`+estimateSQL(unit)+`) FILTER (WHERE st.category='done'),0)
 FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.sprint_id::text=$2 AND i.deleted_at IS NULL AND `+v.sees("i"),
		tenantOf(ctx), s.ID).Scan(&s.Issues, &s.Estimate, &s.Done)
}

// sprint finds a sprint the caller may see, with its board.
func (m *Module) sprint(ctx context.Context, v Viewer, id string) (Sprint, Board, projectRow, Can, error) {
	if !uuidPattern.MatchString(id) {
		return Sprint{}, Board{}, projectRow{}, nil, errNotFound
	}
	s, err := scanSprint(m.DB.QueryRow(ctx, `SELECT `+sprintColumns+` FROM work_sprints s WHERE s.tenant_id=$1 AND s.id::text=$2`, tenantOf(ctx), id))
	if err != nil {
		return s, Board{}, projectRow{}, nil, errNotFound
	}
	b, p, can, err := m.board(ctx, v, s.BoardID)
	return s, b, p, can, err
}

func (m *Module) listSprints(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	b, _, _, err := m.board(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && !slices.Contains([]string{"future", "active", "closed"}, state) {
		platform.Error(w, 400, "state is future, active or closed")
		return
	}
	list, err := m.sprints(ctx, v, b, state)
	if err != nil {
		fail(w, err, "Sprints")
		return
	}
	if err := m.hideReports(ctx, v, list); err != nil {
		fail(w, err, "Sprints")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) sprints(ctx context.Context, v Viewer, b Board, state string) ([]Sprint, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+sprintColumns+` FROM work_sprints s WHERE s.tenant_id=$1 AND s.board_id::text=$2 AND ($3='' OR s.state=$3)
 ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'future' THEN 1 ELSE 2 END,CASE WHEN s.state='closed' THEN s.completed_at END DESC,s.position,s.created_at LIMIT 200`,
		tenantOf(ctx), b.ID, state)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Sprint, error) { return scanSprint(row) })
	if err != nil {
		return nil, err
	}
	// Every sprint's totals come from one query.
	ids := make([]string, len(list))
	at := map[string]int{}
	for i, s := range list {
		ids[i], at[s.ID] = s.ID, i
	}
	if len(ids) > 0 {
		trows, err := m.DB.Query(ctx, `SELECT i.sprint_id::text,count(*),COALESCE(sum(`+estimateSQL(b.Config.Estimation)+`),0),COALESCE(sum(`+estimateSQL(b.Config.Estimation)+`) FILTER (WHERE st.category='done'),0)
 FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.sprint_id::text=ANY($2) AND i.deleted_at IS NULL AND `+v.sees("i")+` GROUP BY i.sprint_id`, tenantOf(ctx), ids)
		if err != nil {
			return nil, err
		}
		for trows.Next() {
			var id string
			var n int
			var est, done float64
			if err := trows.Scan(&id, &n, &est, &done); err != nil {
				trows.Close()
				return nil, err
			}
			if i, ok := at[id]; ok {
				list[i].Issues, list[i].Estimate, list[i].Done = n, est, done
			}
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return nil, err
		}
	}
	if list == nil {
		list = []Sprint{}
	}
	return list, nil
}

func (m *Module) getSprint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	s, b, _, _, err := m.sprint(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	if err := m.totals(ctx, v, &s, b.Config.Estimation); err != nil {
		fail(w, err, "Sprint")
		return
	}
	if s.State == "active" {
		rep, err := m.sprintReport(ctx, v, s, b.Config.Estimation)
		if err != nil {
			fail(w, err, "Sprint")
			return
		}
		s.Report = &rep
	} else if err := m.hideReport(ctx, v, &s); err != nil {
		fail(w, err, "Sprint")
		return
	}
	platform.JSON(w, 200, s)
}

func checkDay(d *string, what string) (*string, error) {
	if d == nil || *d == "" {
		return nil, nil
	}
	if _, ok := parseDay(*d); !ok {
		return nil, refuse(400, what+" is a date such as 2026-01-31, between 1970 and 2200")
	}
	return d, nil
}

func sprintInput(in SprintInput) (SprintInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Goal, err = clean(in.Goal, 1000, "Goal"); err != nil {
		return in, err
	}
	if in.StartsOn, err = checkDay(in.StartsOn, "startsOn"); err != nil {
		return in, err
	}
	if in.EndsOn, err = checkDay(in.EndsOn, "endsOn"); err != nil {
		return in, err
	}
	if in.StartsOn != nil && in.EndsOn != nil && *in.EndsOn < *in.StartsOn {
		return in, refuse(400, "The sprint ends before it starts")
	}
	if in.Capacity != nil && (*in.Capacity < 0 || *in.Capacity > 100000) {
		return in, refuse(400, "capacity is 0 to 100000")
	}
	return in, nil
}

// mayPlan refuses people without Manage Sprints, and boards that are not
// scrum boards or are archived.
func mayPlan(b Board, p projectRow, can Can) error {
	if !can["sprints"] {
		return refuse(403, "You may not manage sprints in this project")
	}
	if b.Kind != "scrum" {
		return refuse(409, "Only scrum boards have sprints")
	}
	if b.Archived || p.ArchivedAt != nil {
		return refuse(409, "The board or its project is archived")
	}
	return nil
}

func (m *Module) createSprint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, p, can, err := m.board(ctx, m.viewer(r), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	if err := mayPlan(b, p, can); err != nil {
		fail(w, err, "Sprint")
		return
	}
	var in SprintInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM work_sprints WHERE tenant_id=$1 AND board_id::text=$2`, tenantOf(ctx), b.ID).Scan(&n); err != nil {
		fail(w, err, "Sprint")
		return
	}
	if n >= 1000 {
		platform.Error(w, 409, "A board holds at most 1000 sprints")
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = Cut(b.Name, 60) + " Sprint " + strconv.Itoa(n+1)
	}
	if in, err = sprintInput(in); err != nil {
		fail(w, err, "Sprint")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_sprints(tenant_id,id,board_id,project_id,name,goal,starts_on,ends_on,capacity,position,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			tenantOf(ctx), id, b.ID, b.ProjectID, in.Name, in.Goal, in.StartsOn, in.EndsOn, in.Capacity, n+1, platform.CurrentUser(r).Username); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.sprint.create", in.Name, "success", nil, map[string]string{"board": b.Name})
	})
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	m.respondSprint(w, r, id, b, 201)
}

func (m *Module) respondSprint(w http.ResponseWriter, r *http.Request, id string, b Board, status int) {
	ctx := r.Context()
	s, err := scanSprint(m.DB.QueryRow(ctx, `SELECT `+sprintColumns+` FROM work_sprints s WHERE s.tenant_id=$1 AND s.id::text=$2`, tenantOf(ctx), id))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	v := m.viewer(r)
	if err := m.totals(ctx, v, &s, b.Config.Estimation); err != nil {
		fail(w, err, "Sprint")
		return
	}
	if err := m.hideReport(ctx, v, &s); err != nil {
		fail(w, err, "Sprint")
		return
	}
	platform.JSON(w, status, s)
}

func (m *Module) updateSprint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, b, p, can, err := m.sprint(ctx, m.viewer(r), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	if err := mayPlan(b, p, can); err != nil {
		fail(w, err, "Sprint")
		return
	}
	var in SprintInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = sprintInput(in); err != nil {
		fail(w, err, "Sprint")
		return
	}
	if in.Name == "" {
		platform.Error(w, 400, "Name is required")
		return
	}
	if s.State == "closed" {
		platform.Error(w, 409, "A closed sprint does not change")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_sprints SET name=$4,goal=$5,starts_on=$6,ends_on=$7,capacity=$8,version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$3 AND state<>'closed'`,
			tenantOf(ctx), s.ID, in.Version, in.Name, in.Goal, in.StartsOn, in.EndsOn, in.Capacity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this sprint; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.sprint.update", in.Name, "success", map[string]string{"name": s.Name, "goal": s.Goal}, map[string]string{"name": in.Name, "goal": in.Goal})
	})
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	m.respondSprint(w, r, s.ID, b, 200)
}

// startSprint starts a future sprint: what is in it now is its
// commitment.
func (m *Module) startSprint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, b, p, can, err := m.sprint(ctx, m.viewer(r), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	if err := mayPlan(b, p, can); err != nil {
		fail(w, err, "Sprint")
		return
	}
	var in SprintInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if s.State != "future" {
		platform.Error(w, 409, "Only a sprint that has not started starts")
		return
	}
	starts, ends := s.StartsOn, s.EndsOn
	if in.StartsOn != nil {
		starts = in.StartsOn
	}
	if in.EndsOn != nil {
		ends = in.EndsOn
	}
	if starts == nil || *starts == "" {
		today := m.now().Format("2006-01-02")
		starts = &today
	}
	if ends == nil || *ends == "" {
		end := m.now().AddDate(0, 0, 14).Format("2006-01-02")
		ends = &end
	}
	chk, err := sprintInput(SprintInput{Name: s.Name, StartsOn: starts, EndsOn: ends})
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var active int
		// One start at a time, so the count holds: the next one waits here,
		// and then counts (and reads the board's setting) after this commits.
		var parallel bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE((config->>'parallelSprints')::boolean,false) FROM work_boards WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, b.ID).Scan(&parallel); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_sprints WHERE tenant_id=$1 AND board_id::text=$2 AND state='active'`, t, b.ID).Scan(&active); err != nil {
			return err
		}
		if active > 0 && !parallel {
			return refuse(409, "Complete the board's active sprint first")
		}
		if active >= maxActiveSprints {
			return refuse(409, "A board runs at most 5 sprints at once")
		}
		tag, err := tx.Exec(ctx, `UPDATE work_sprints SET state='active',starts_on=$4,ends_on=$5,started_at=now(),version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$3 AND state='future'`,
			t, s.ID, in.Version, chk.StartsOn, chk.EndsOn)
		if err != nil {
			if isUnique(err) {
				return refuse(409, "Complete the board's active sprint first")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this sprint; reload it and try again")
		}
		rows, err := tx.Query(ctx, `SELECT i.id::text,COALESCE(i.story_points,0)::float8,COALESCE(i.original_estimate,0),i.size,st.category='done'
 FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.sprint_id::text=$2 AND i.deleted_at IS NULL`, t, s.ID)
		if err != nil {
			return err
		}
		type item struct {
			id   string
			e    measures
			done bool
		}
		var items []item
		for rows.Next() {
			var it item
			var size string
			if err := rows.Scan(&it.id, &it.e.points, &it.e.minutes, &size, &it.done); err != nil {
				rows.Close()
				return err
			}
			it.e.tshirt = sizePoints[size]
			items = append(items, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, it := range items {
			if err := sprintEventTx(ctx, tx, s.ID, it.id, "commit", it.e); err != nil {
				return err
			}
			if it.done {
				if err := sprintEventTx(ctx, tx, s.ID, it.id, "done", it.e); err != nil {
					return err
				}
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.sprint.start", s.Name, "success", nil, map[string]any{"issues": len(items), "ends": *chk.EndsOn})
	})
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	m.emitSprint(ctx, s.ID, "started")
	m.respondSprint(w, r, s.ID, b, 200)
}

// completeSprint ends the active sprint: its report is kept, and the
// issues not done move to the backlog or to another sprint.
func (m *Module) completeSprint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	s, b, p, can, err := m.sprint(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	if err := mayPlan(b, p, can); err != nil {
		fail(w, err, "Sprint")
		return
	}
	var in CompleteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if s.State != "active" {
		platform.Error(w, 409, "Only the active sprint completes")
		return
	}
	t := tenantOf(ctx)
	target := ""
	switch in.CarryTo {
	case "", "backlog", "new":
	default:
		var state string
		if err := m.DB.QueryRow(ctx, `SELECT state FROM work_sprints WHERE tenant_id=$1 AND board_id::text=$2 AND id::text=$3`, t, b.ID, in.CarryTo).Scan(&state); err != nil || state != "future" {
			platform.Error(w, 400, "carryTo is backlog, new or a future sprint of this board")
			return
		}
		target = in.CarryTo
	}
	// What is kept is the whole sprint; each reader gets their part of it.
	rep, err := m.sprintReport(ctx, Viewer{Admin: true}, s, b.Config.Estimation)
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if in.CarryTo == "new" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_sprints WHERE tenant_id=$1 AND board_id::text=$2`, t, b.ID).Scan(&n); err != nil {
				return err
			}
			target = platform.ID()
			if _, err := tx.Exec(ctx, `INSERT INTO work_sprints(tenant_id,id,board_id,project_id,name,position,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
				t, target, b.ID, b.ProjectID, Cut(b.Name, 60)+" Sprint "+strconv.Itoa(n+1), n+1, v.Name); err != nil {
				return err
			}
		}
		rep.CarriedTo = target
		raw, _ := json.Marshal(rep)
		tag, err := tx.Exec(ctx, `UPDATE work_sprints SET state='closed',completed_at=now(),report=$4,version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$3 AND state='active'`,
			t, s.ID, in.Version, raw)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this sprint; reload it and try again")
		}
		var to any
		if target != "" {
			to = target
		}
		// Done issues stay in the sprint they were done in.
		moved, err := tx.Exec(ctx, `UPDATE work_issues i SET sprint_id=$3,revision=revision+1,updated_at=now() FROM work_statuses st
 WHERE i.tenant_id=$1 AND i.sprint_id::text=$2 AND st.id=i.status_id AND st.tenant_id=i.tenant_id AND st.category<>'done'`, t, s.ID, to)
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.sprint.complete", s.Name, "success", nil, map[string]any{"completed": rep.Completed, "carried": moved.RowsAffected(), "carryTo": in.CarryTo})
	})
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	m.emitSprint(ctx, s.ID, "ended")
	m.respondSprint(w, r, s.ID, b, 200)
}

// sprintReport replays a sprint's events: what it committed to, what was
// added and removed, and what was done, in unit, of the issues v sees.
func (m *Module) sprintReport(ctx context.Context, v Viewer, s Sprint, unit string) (SprintReport, error) {
	rep := SprintReport{Unit: unit, Issues: []ReportIssue{}}
	events, err := m.sprintEvents(ctx, v, s.ID)
	if err != nil {
		return rep, err
	}
	type state struct {
		in, done, added, removed bool
		e                        measures
	}
	issues := map[string]*state{}
	order := []string{}
	for _, ev := range events {
		st := issues[ev.issue]
		if st == nil {
			st = &state{}
			issues[ev.issue] = st
			order = append(order, ev.issue)
		}
		switch ev.kind {
		case "commit":
			st.in, st.e = true, ev.e
			rep.Committed += ev.e.in(unit)
		case "added":
			st.in, st.e, st.added, st.removed = true, ev.e, true, false
			rep.Added += ev.e.in(unit)
		case "removed":
			if st.in {
				st.in, st.removed = false, true
				rep.Removed += st.e.in(unit)
			}
		case "done":
			st.done = true
		case "reopened":
			st.done = false
		case "estimate":
			st.e = measures{st.e.points + ev.e.points, st.e.minutes + ev.e.minutes, st.e.tshirt + ev.e.tshirt}
		}
	}
	if len(order) == 0 {
		return rep, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,key,summary FROM work_issues WHERE tenant_id=$1 AND id::text=ANY($2)`, tenantOf(ctx), order)
	if err != nil {
		return rep, err
	}
	names := map[string][2]string{}
	for rows.Next() {
		var id, key, summary string
		if rows.Scan(&id, &key, &summary) == nil {
			names[id] = [2]string{key, summary}
		}
	}
	rows.Close()
	for _, id := range order {
		st := issues[id]
		x := ReportIssue{Key: names[id][0], Summary: names[id][1], Estimate: st.e.in(unit), Done: st.done && st.in, Added: st.added, Removed: st.removed}
		if st.in {
			if st.done {
				rep.Completed += x.Estimate
			} else {
				rep.NotCompleted += x.Estimate
			}
		}
		rep.Issues = append(rep.Issues, x)
	}
	return rep, nil
}

type sprintEvent struct {
	issue, kind string
	e           measures
	at          time.Time
}

func (m *Module) sprintEvents(ctx context.Context, v Viewer, sprintID string) ([]sprintEvent, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.issue_id::text,e.kind,e.points::float8,e.minutes,e.tshirt::float8,e.at FROM work_sprint_events e JOIN work_issues i ON i.id=e.issue_id AND i.tenant_id=e.tenant_id
 WHERE e.tenant_id=$1 AND e.sprint_id::text=$2 AND `+v.sees("i")+` ORDER BY e.at,e.id LIMIT 200000`,
		tenantOf(ctx), sprintID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sprintEvent
	for rows.Next() {
		var ev sprintEvent
		if err := rows.Scan(&ev.issue, &ev.kind, &ev.e.points, &ev.e.minutes, &ev.e.tshirt, &ev.at); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// sprintIssues puts issues into a sprint or takes them out (back to the
// backlog). Schedule Issues is enough. In a started
// sprint each is a scope change.
func (m *Module) sprintIssues(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	s, b, p, can, err := m.sprint(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	if !can["schedule"] {
		platform.Error(w, 403, "You may not schedule issues in this project")
		return
	}
	if b.Archived || p.ArchivedAt != nil {
		platform.Error(w, 409, "The board or its project is archived")
		return
	}
	if s.State == "closed" {
		platform.Error(w, 409, "A closed sprint does not change")
		return
	}
	var in SprintIssues
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Add)+len(in.Remove) == 0 || len(in.Add)+len(in.Remove) > 500 {
		platform.Error(w, 400, "Name 1 to 500 issues to add or remove")
		return
	}
	if err := m.moveSprint(ctx, r, v, p, can, in.Add, s.ID, ""); err != nil {
		fail(w, err, "Sprint")
		return
	}
	if err := m.moveSprint(ctx, r, v, p, can, in.Remove, "", s.ID); err != nil {
		fail(w, err, "Sprint")
		return
	}
	m.respondSprint(w, r, s.ID, b, 200)
}

// moveSprint puts issues of a project into a sprint ("" is the backlog),
// recording scope changes of started sprints and the history of each.
// Edit Issues is enough for future sprints and the backlog; changing an
// active sprint's scope needs Manage Sprints. With from set, only issues
// in that sprint may be named (removing through a sprint's route).
func (m *Module) moveSprint(ctx context.Context, r *http.Request, v Viewer, p projectRow, can Can, refs []string, to, from string) error {
	if len(refs) == 0 {
		return nil
	}
	t := tenantOf(ctx)
	keys := make([]string, 0, len(refs))
	for _, ref := range refs {
		keys = append(keys, strings.ToUpper(strings.TrimSpace(ref)))
	}
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id::text,i.key,COALESCE(i.sprint_id::text,''),COALESCE(s.state,''),COALESCE(s.name,'') FROM work_issues i LEFT JOIN work_sprints s ON s.id=i.sprint_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.deleted_at IS NULL AND (upper(i.key)=ANY($3) OR upper(i.id::text)=ANY($3)) AND `+v.sees("i")+` FOR UPDATE OF i`, t, p.ID, keys)
		if err != nil {
			return err
		}
		type item struct{ id, key, from, state, name string }
		var items []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.id, &it.key, &it.from, &it.state, &it.name); err != nil {
				rows.Close()
				return err
			}
			items = append(items, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(items) != len(unique(keys)) {
			return refuse(409, "Some of those issues are not in this project")
		}
		var toState, toName string
		if to != "" {
			if err := tx.QueryRow(ctx, `SELECT state,name FROM work_sprints WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, to).Scan(&toState, &toName); err != nil {
				return errNotFound
			}
			if toState == "closed" {
				return refuse(409, "A closed sprint does not change")
			}
		}
		for _, it := range items {
			if from != "" && it.from != from {
				return refuse(409, it.key+" is not in this sprint")
			}
			if it.from == to {
				continue
			}
			if (it.state == "active" || toState == "active") && !can["sprints"] {
				return refuse(403, "Changing an active sprint's issues needs Manage Sprints")
			}
			if it.state == "closed" && to == "" {
				// Leaving a closed sprint's history as it is.
				continue
			}
			var dest any
			if to != "" {
				dest = to
			}
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET sprint_id=$3,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, t, it.id, dest); err != nil {
				return err
			}
			e, err := readMeasures(ctx, tx, it.id)
			if err != nil {
				return err
			}
			if it.state == "active" {
				if err := sprintEventTx(ctx, tx, it.from, it.id, "removed", e); err != nil {
					return err
				}
			}
			if toState == "active" {
				if err := sprintEventTx(ctx, tx, to, it.id, "added", e); err != nil {
					return err
				}
				var done bool
				if err := tx.QueryRow(ctx, `SELECT st.category='done' FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`, t, it.id).Scan(&done); err != nil {
					return err
				}
				if done {
					if err := sprintEventTx(ctx, tx, to, it.id, "done", e); err != nil {
						return err
					}
				}
			}
			fromName := it.name
			if it.from == "" {
				fromName = "Backlog"
			}
			toLabel := toName
			if to == "" {
				toLabel = "Backlog"
			}
			if err := historyTx(ctx, tx, it.id, v, "sprint", fromName, toLabel); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.sprint.issues", p.Key, "success", nil, map[string]any{"issues": len(items), "sprint": toLabelOf(toName, to)})
	})
}

// plannedTx puts an issue that is being created into a sprint of its
// project, with the scope change of a started one.
func plannedTx(ctx context.Context, tx pgx.Tx, v Viewer, p projectRow, can Can, issueID, sprintID string) error {
	t := tenantOf(ctx)
	var state, name string
	var archived bool
	err := tx.QueryRow(ctx, `SELECT s.state,s.name,b.archived FROM work_sprints s JOIN work_boards b ON b.id=s.board_id AND b.tenant_id=s.tenant_id
 WHERE s.tenant_id=$1 AND s.id::text=$2 AND s.project_id::text=$3 FOR UPDATE OF s`, t, sprintID, p.ID).Scan(&state, &name, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(400, "The sprint is not one of this project")
	}
	if err != nil {
		return err
	}
	if archived || state == "closed" {
		return refuse(409, "A closed sprint does not change")
	}
	if state == "active" && !can["sprints"] {
		return refuse(403, "Changing an active sprint's issues needs Manage Sprints")
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET sprint_id=$3 WHERE tenant_id=$1 AND id::text=$2`, t, issueID, sprintID); err != nil {
		return err
	}
	if state == "active" {
		e, err := readMeasures(ctx, tx, issueID)
		if err != nil {
			return err
		}
		if err := sprintEventTx(ctx, tx, sprintID, issueID, "added", e); err != nil {
			return err
		}
	}
	return historyTx(ctx, tx, issueID, v, "sprint", "Backlog", name)
}

func toLabelOf(name, id string) string {
	if id == "" {
		return "backlog"
	}
	return name
}

func (m *Module) putRetro(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	s, b, p, can, err := m.sprint(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Sprint")
		return
	}
	if !can["add_comments"] && !can["sprints"] {
		platform.Error(w, 403, "You may not write this sprint's retrospective")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived")
		return
	}
	var in RetroInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var rt Retro
	for _, f := range []struct {
		in  string
		out *string
		n   string
	}{{in.WentWell, &rt.WentWell, "What went well"}, {in.ToImprove, &rt.ToImprove, "What to improve"}, {in.Actions, &rt.Actions, "Actions"}} {
		if *f.out, err = clean(f.in, 20000, f.n); err != nil {
			fail(w, err, "Retrospective")
			return
		}
	}
	now := m.now()
	rt.UpdatedBy, rt.UpdatedAt = v.Name, &now
	raw, _ := json.Marshal(rt)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_sprints SET retro=$4,version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$3`, tenantOf(ctx), s.ID, in.Version, raw)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this sprint; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.sprint.retro", s.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Retrospective")
		return
	}
	m.respondSprint(w, r, s.ID, b, 200)
}

// backlog is a scrum board's planning view.
func (m *Module) backlog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	b, p, _, err := m.board(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	t := tenantOf(ctx)
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 || offset > 1000000 {
		offset = 0
	}
	out := Backlog{Sprints: []SprintIssueList{}, Epics: []Epic{}, Unit: b.Config.Estimation}
	args := []any{t, p.ID}
	cond := []string{"i.tenant_id=$1", "i.project_id=$2::uuid", "i.deleted_at IS NULL", "i.archived_at IS NULL", "t.level=0", v.sees("i")}
	if len(b.Config.TypeIDs) > 0 {
		args = append(args, b.Config.TypeIDs)
		cond = append(cond, fmt.Sprintf("i.type_id::text=ANY($%d)", len(args)))
	}
	if epic := q.Get("epic"); epic != "" {
		args = append(args, epic)
		cond = append(cond, fmt.Sprintf("i.parent_id::text=$%d", len(args)))
	}
	if version := q.Get("version"); version != "" {
		args = append(args, version)
		cond = append(cond, fmt.Sprintf("$%d=ANY(i.fix_version_ids::text[])", len(args)))
	}
	if text := strings.TrimSpace(q.Get("q")); text != "" {
		args = append(args, Cut(text, 200))
		cond = append(cond, fmt.Sprintf("(i.search @@ plainto_tsquery('simple',$%d) OR i.key=upper($%d))", len(args), len(args)))
	}
	where := strings.Join(cond, " AND ")
	if b.Kind == "scrum" {
		sprints, err := m.sprints(ctx, v, b, "")
		if err != nil {
			fail(w, err, "Backlog")
			return
		}
		for _, s := range sprints {
			if s.State == "closed" {
				continue
			}
			sa := append(slices.Clone(args), s.ID)
			items, err := collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+rowJoins+` WHERE `+where+fmt.Sprintf(` AND i.sprint_id::text=$%d`, len(sa))+
				` ORDER BY i.rank COLLATE "C",i.number LIMIT 500`, sa...))
			if err != nil {
				fail(w, err, "Backlog")
				return
			}
			out.Sprints = append(out.Sprints, SprintIssueList{Sprint: s, Items: items})
		}
	}
	bw := where + " AND i.sprint_id IS NULL AND s.category<>'done'"
	if b.Kind == "kanban" {
		// A kanban board's backlog is what its columns do not show.
		args = append(args, b.Config.Backlog)
		bw = where + fmt.Sprintf(" AND i.status_id=ANY($%d::uuid[])", len(args))
	}
	if err := m.DB.QueryRow(ctx, `SELECT count(*)`+rowJoins+` WHERE `+bw, args...).Scan(&out.Backlog.Total); err != nil {
		fail(w, err, "Backlog")
		return
	}
	pa := append(slices.Clone(args), limit, offset)
	if out.Backlog.Items, err = collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+rowJoins+` WHERE `+bw+
		fmt.Sprintf(` ORDER BY i.rank COLLATE "C",i.number LIMIT $%d OFFSET $%d`, len(pa)-1, len(pa)), pa...)); err != nil {
		fail(w, err, "Backlog")
		return
	}
	out.Backlog.Offset, out.Backlog.Limit = offset, limit
	if out.Epics, err = m.epics(ctx, v, []string{p.ID}, b.Config.Estimation, nil); err != nil {
		fail(w, err, "Backlog")
		return
	}
	if out.Versions, err = m.backlogVersions(ctx, v, b); err != nil {
		fail(w, err, "Backlog")
		return
	}
	platform.JSON(w, 200, out)
}

// epics are the open epics of the projects with their progress, in rank
// order (at most 500), with the done ones named in with.
func (m *Module) epics(ctx context.Context, v Viewer, projects []string, unit string, with []string) ([]Epic, error) {
	if with == nil {
		with = []string{}
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.key,e.summary,count(c.id) FILTER (WHERE cs.category<>'done'),count(c.id) FILTER (WHERE cs.category='done'),
 COALESCE(sum(`+strings.ReplaceAll(estimateSQL(unit), "i.", "c.")+`) FILTER (WHERE c.id IS NOT NULL),0)
 FROM work_issues e JOIN work_issue_types et ON et.id=e.type_id AND et.tenant_id=e.tenant_id JOIN work_statuses es ON es.id=e.status_id AND es.tenant_id=e.tenant_id
 LEFT JOIN work_issues c ON c.parent_id=e.id AND c.tenant_id=e.tenant_id AND c.deleted_at IS NULL AND `+v.sees("c")+` LEFT JOIN work_statuses cs ON cs.id=c.status_id AND cs.tenant_id=c.tenant_id
 WHERE e.tenant_id=$1 AND e.project_id=ANY($2::uuid[]) AND e.deleted_at IS NULL AND `+v.sees("e")+` AND et.level=1
 AND (e.id=ANY($3::uuid[]) OR es.category<>'done' AND e.archived_at IS NULL)
 GROUP BY e.id,e.key,e.summary,e.rank ORDER BY e.rank COLLATE "C",e.key LIMIT 500`, tenantOf(ctx), projects, with)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Epic])
	if out == nil {
		out = []Epic{}
	}
	return out, err
}

// RankInput moves an issue just before or just after another one of its
// project.
type RankInput struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

func (m *Module) rankIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["schedule"] {
		platform.Error(w, 403, "You may not schedule issues in this project")
		return
	}
	var in RankInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.rank(ctx, r, v, x, p, in); err != nil {
		fail(w, err, "Issue")
		return
	}
	w.WriteHeader(204)
}

// rank resolves the neighbours (keys or IDs of issues of the same project
// the person sees) and moves the issue between them.
func (m *Module) rank(ctx context.Context, r *http.Request, v Viewer, x issueRef, p projectRow, in RankInput) error {
	resolve := func(ref string) (string, error) {
		if ref == "" {
			return "", nil
		}
		var id string
		if err := m.DB.QueryRow(ctx, `SELECT i.id::text FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND (i.key=upper($3) OR i.id::text=$3) AND i.deleted_at IS NULL AND `+v.sees("i"),
			tenantOf(ctx), p.ID, strings.TrimSpace(ref)).Scan(&id); err != nil {
			return "", refuse(409, "The issue to rank next to is not in this project")
		}
		return id, nil
	}
	before, err := resolve(in.Before)
	if err != nil {
		return err
	}
	after, err := resolve(in.After)
	if err != nil {
		return err
	}
	if before == "" && after == "" {
		return refuse(400, "Name the issue to rank before or after")
	}
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := rankTx(ctx, tx, p.ID, x.id, before, after); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.rank", x.key, "success", nil, map[string]string{"before": in.Before, "after": in.After})
	})
}
