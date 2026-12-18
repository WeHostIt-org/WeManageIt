package work

// Roadmaps and planning (WK7): the timeline of epics and initiatives,
// teams with capacity and absences, cross-project plans with scenarios and
// risks, goals linked to epics, and the Work calendar with its iCal feed.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV11 adds planning: a start date on issues, teams and their
// members, absences, plans with scenarios and risks, goals, and a team on
// components.
const schemaV11 = `
ALTER TABLE work_issues ADD COLUMN start_date date;
ALTER TABLE work_components ADD COLUMN team_id uuid;
CREATE TABLE work_teams(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_team_members(
 team_id uuid NOT NULL REFERENCES work_teams(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 user_name text NOT NULL DEFAULT '',
 hours_per_week integer NOT NULL DEFAULT 40 CHECK(hours_per_week BETWEEN 0 AND 80),
 PRIMARY KEY(team_id,user_id));
CREATE TABLE work_absences(
 id uuid PRIMARY KEY,
 user_id text NOT NULL,
 user_name text NOT NULL DEFAULT '',
 from_date date NOT NULL,
 to_date date NOT NULL CHECK(to_date>=from_date),
 note text NOT NULL DEFAULT '' CHECK(length(note)<=200),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 removed_at timestamptz);
CREATE TABLE work_plans(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=1000),
 owner_id text NOT NULL,
 owner_name text NOT NULL DEFAULT '',
 project_ids uuid[] NOT NULL DEFAULT '{}' CHECK(cardinality(project_ids)<=20),
 team_ids uuid[] NOT NULL DEFAULT '{}' CHECK(cardinality(team_ids)<=20),
 shared boolean NOT NULL DEFAULT false,
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_plan_scenarios(
 id uuid PRIMARY KEY,
 plan_id uuid NOT NULL REFERENCES work_plans(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_plan_changes(
 scenario_id uuid NOT NULL REFERENCES work_plan_scenarios(id) ON DELETE RESTRICT,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 start_date date,
 due_date date,
 PRIMARY KEY(scenario_id,issue_id));
CREATE TABLE work_plan_risks(
 id uuid PRIMARY KEY,
 plan_id uuid NOT NULL REFERENCES work_plans(id) ON DELETE RESTRICT,
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 120),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=2000),
 likelihood integer NOT NULL DEFAULT 3 CHECK(likelihood BETWEEN 1 AND 5),
 impact integer NOT NULL DEFAULT 3 CHECK(impact BETWEEN 1 AND 5),
 status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','mitigated','closed')),
 issue_id uuid REFERENCES work_issues(id) ON DELETE RESTRICT,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_goals(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=2000),
 owner_id text NOT NULL,
 owner_name text NOT NULL DEFAULT '',
 target_date date,
 status text NOT NULL DEFAULT 'on_track' CHECK(status IN ('on_track','at_risk','off_track','done')),
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_goal_issues(
 goal_id uuid NOT NULL REFERENCES work_goals(id) ON DELETE RESTRICT,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 PRIMARY KEY(goal_id,issue_id));`

const indexesV11 = `
CREATE INDEX work_issues_dates ON work_issues(tenant_id,project_id,due_date) WHERE deleted_at IS NULL;
CREATE INDEX work_team_members_user ON work_team_members(tenant_id,user_id);
CREATE INDEX work_absences_user ON work_absences(tenant_id,user_id,from_date) WHERE removed_at IS NULL;
CREATE INDEX work_plan_scenarios_plan ON work_plan_scenarios(tenant_id,plan_id);
CREATE INDEX work_plan_risks_plan ON work_plan_risks(tenant_id,plan_id);
CREATE INDEX work_goal_issues_issue ON work_goal_issues(tenant_id,issue_id);
INSERT INTO module_migrations VALUES('work',11);`

// Planning limits.
const (
	maxTimeline       = 500
	timelinesPerMin   = 60
	maxPlanChanges    = 500
	maxCalendarDays   = 186
	maxCalendarItems  = 2000
	maxTeamMembers    = 100
	maxGoalIssues     = 200
	maxAbsenceDays    = 366
	feedBackDays      = 60
	feedAheadDays     = 365
	planWritesPerMin  = 60
	absencesPerPerson = 200
)

const dateLayout = "2006-01-02"

// TimelineItem is an issue on the timeline, with its children rolled up.
type TimelineItem struct {
	ID             string  `json:"id"`
	Key            string  `json:"key"`
	ProjectID      string  `json:"projectId"`
	ProjectKey     string  `json:"projectKey"`
	Summary        string  `json:"summary"`
	TypeName       string  `json:"typeName"`
	TypeIcon       string  `json:"typeIcon"`
	Level          int     `json:"level"`
	StatusName     string  `json:"statusName"`
	StatusCategory string  `json:"statusCategory"`
	ParentID       string  `json:"parentId"`
	AssigneeName   string  `json:"assigneeName"`
	StartDate      string  `json:"startDate"`
	DueDate        string  `json:"dueDate"`
	Children       int     `json:"children"`
	ChildrenDone   int     `json:"childrenDone"`
	Points         float64 `json:"points"`
	// EstimateMinutes is the remaining estimate of the issue and its
	// children.
	EstimateMinutes int `json:"estimateMinutes"`
	// Progress is the percentage of children done, or 0 or 100 by the
	// issue's own status when it has none.
	Progress int `json:"progress"`
	// BlockedBy lists the timeline's issues that block this one; Late
	// says one of them ends after this one starts.
	BlockedBy []string `json:"blockedBy"`
	Late      bool     `json:"late"`
	CanEdit   bool     `json:"canEdit"`
	// Changed marks a date a plan's scenario moved.
	Changed bool `json:"changed,omitempty"`
}

// TimelineRelease is a version with a release date, for the overlay.
type TimelineRelease struct {
	ID         string `json:"id"`
	ProjectKey string `json:"projectKey"`
	Name       string `json:"name"`
	Date       string `json:"date"`
	Released   bool   `json:"released"`
}

// Timeline is the roadmap of the issues asked for.
type Timeline struct {
	Items    []TimelineItem    `json:"items"`
	Releases []TimelineRelease `json:"releases"`
	Note     string            `json:"note"`
}

// ScheduleInput moves an issue on the timeline; an empty date clears it.
type ScheduleInput struct {
	StartDate *string `json:"startDate"`
	DueDate   *string `json:"dueDate"`
}

// workUser refuses people outside Work (customers, Share Users, guests).
func workUser(v Viewer) error {
	if v.UserID == "" || v.Limited {
		return errNotFound
	}
	return nil
}

func splitList(s string, max int) []string {
	out := []string{}
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" && len(out) < max && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// pickProjects narrows the browsable projects to the keys or IDs asked
// for; none asked for keeps them all. Projects the caller may not browse
// are left out silently, as missing ones are.
func pickProjects(seen []projectRow, refs []string) []projectRow {
	if len(refs) == 0 {
		return seen
	}
	var out []projectRow
	for _, p := range seen {
		for _, r := range refs {
			if strings.EqualFold(r, p.Key) || r == p.ID {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func parseDay(s string) (time.Time, bool) {
	t, err := time.Parse(dateLayout, strings.TrimSpace(s))
	return t, err == nil
}

// timeline loads the issues of projects at or above minLevel, with
// rollups, dependencies among them and what the caller may change.
func (m *Module) timeline(ctx context.Context, cans map[string]Can, projects []projectRow, minLevel int, q, category string) (Timeline, error) {
	t := tenantOf(ctx)
	out := Timeline{Items: []TimelineItem{}, Releases: []TimelineRelease{}}
	if len(projects) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(projects))
	keys := map[string]string{}
	for _, p := range projects {
		ids = append(ids, p.ID)
		keys[p.ID] = p.Key
	}
	cond := `i.tenant_id=$1 AND i.project_id::text=ANY($2) AND i.deleted_at IS NULL AND t.level>=$3`
	args := []any{t, ids, minLevel}
	if q = strings.TrimSpace(q); q != "" {
		args = append(args, "%"+strings.ReplaceAll(strings.ReplaceAll(Cut(q, 200), `\`, `\\`), "%", `\%`)+"%")
		cond += ` AND (i.summary ILIKE $` + strconv.Itoa(len(args)) + ` OR i.key ILIKE $` + strconv.Itoa(len(args)) + `)`
	}
	if category == "todo" || category == "in_progress" || category == "done" {
		args = append(args, category)
		cond += ` AND s.category=$` + strconv.Itoa(len(args))
	}
	args = append(args, maxTimeline+1)
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.key,i.project_id::text,i.summary,t.name,t.icon,t.level,s.name,s.category,COALESCE(i.parent_id::text,''),i.assignee_name,
 COALESCE(to_char(i.start_date,'YYYY-MM-DD'),''),COALESCE(to_char(i.due_date,'YYYY-MM-DD'),''),COALESCE(i.story_points::float8,0),COALESCE(i.remaining_estimate,i.original_estimate,0)
 FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE `+cond+` ORDER BY t.level DESC,i.start_date NULLS LAST,i.due_date NULLS LAST,i.rank,i.id LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var x TimelineItem
		if err := rows.Scan(&x.ID, &x.Key, &x.ProjectID, &x.Summary, &x.TypeName, &x.TypeIcon, &x.Level, &x.StatusName, &x.StatusCategory, &x.ParentID, &x.AssigneeName,
			&x.StartDate, &x.DueDate, &x.Points, &x.EstimateMinutes); err != nil {
			rows.Close()
			return out, err
		}
		x.ProjectKey = keys[x.ProjectID]
		x.BlockedBy = []string{}
		x.CanEdit = cans[x.ProjectID]["edit"]
		out.Items = append(out.Items, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > maxTimeline {
		out.Items = out.Items[:maxTimeline]
		out.Note = "Showing the first " + strconv.Itoa(maxTimeline) + " issues; filter to see the rest."
	}
	itemIDs := make([]string, len(out.Items))
	index := map[string]int{}
	for i, x := range out.Items {
		itemIDs[i] = x.ID
		index[x.ID] = i
	}
	// Children roll up from the projects the caller may browse only.
	browse := make([]string, 0, len(cans))
	for id := range cans {
		browse = append(browse, id)
	}
	rows, err = m.DB.Query(ctx, `SELECT c.parent_id::text,count(*),count(*) FILTER (WHERE s.category='done'),COALESCE(sum(c.story_points),0)::float8,
 COALESCE(sum(COALESCE(c.remaining_estimate,c.original_estimate,0)) FILTER (WHERE s.category<>'done'),0)
 FROM work_issues c JOIN work_statuses s ON s.id=c.status_id AND s.tenant_id=c.tenant_id
 WHERE c.tenant_id=$1 AND c.parent_id::text=ANY($2) AND c.project_id::text=ANY($3) AND c.deleted_at IS NULL GROUP BY c.parent_id`, t, itemIDs, browse)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var pid string
		var n, done, est int
		var pts float64
		if rows.Scan(&pid, &n, &done, &pts, &est) == nil {
			if i, ok := index[pid]; ok {
				x := &out.Items[i]
				x.Children, x.ChildrenDone = n, done
				x.Points += pts
				x.EstimateMinutes += est
			}
		}
	}
	rows.Close()
	for i := range out.Items {
		x := &out.Items[i]
		switch {
		case x.Children > 0:
			x.Progress = x.ChildrenDone * 100 / x.Children
		case x.StatusCategory == "done":
			x.Progress = 100
		}
	}
	rows, err = m.DB.Query(ctx, `SELECT l.source_id::text,l.target_id::text FROM work_links l JOIN work_link_types lt ON lt.id=l.type_id AND lt.tenant_id=l.tenant_id
 WHERE l.tenant_id=$1 AND lower(lt.outward)='blocks' AND l.source_id::text=ANY($2) AND l.target_id::text=ANY($2)`, t, itemIDs)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var src, dst string
		if rows.Scan(&src, &dst) == nil {
			if i, ok := index[dst]; ok && !slices.Contains(out.Items[i].BlockedBy, src) {
				out.Items[i].BlockedBy = append(out.Items[i].BlockedBy, src)
			}
		}
	}
	rows.Close()
	markLate(out.Items)
	rows, err = m.DB.Query(ctx, `SELECT id::text,project_id::text,name,to_char(release_date,'YYYY-MM-DD'),released FROM work_versions
 WHERE tenant_id=$1 AND project_id::text=ANY($2) AND release_date IS NOT NULL AND NOT archived ORDER BY release_date,lower(name) LIMIT 200`, t, ids)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r TimelineRelease
		var pid string
		if rows.Scan(&r.ID, &pid, &r.Name, &r.Date, &r.Released) == nil {
			r.ProjectKey = keys[pid]
			out.Releases = append(out.Releases, r)
		}
	}
	rows.Close()
	return out, rows.Err()
}

// markLate flags items one of whose blockers ends after the item starts.
func markLate(items []TimelineItem) {
	byID := map[string]*TimelineItem{}
	for i := range items {
		byID[items[i].ID] = &items[i]
	}
	for i := range items {
		x := &items[i]
		x.Late = false
		start := x.StartDate
		if start == "" {
			start = x.DueDate
		}
		if start == "" {
			continue
		}
		for _, b := range x.BlockedBy {
			if y := byID[b]; y != nil && y.DueDate != "" && y.DueDate >= start {
				x.Late = true
			}
		}
	}
}

func (m *Module) getTimeline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Timeline")
		return
	}
	if err := m.allow(ctx, v.UserID, "timeline", timelinesPerMin); err != nil {
		fail(w, err, "Timeline")
		return
	}
	cans, seen, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Timeline")
		return
	}
	q := r.URL.Query()
	level := 1
	if s := q.Get("level"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= -1 && n <= 5 {
			level = n
		}
	}
	out, err := m.timeline(ctx, cans, pickProjects(seen, splitList(q.Get("projects"), 20)), level, q.Get("q"), q.Get("status"))
	if err != nil {
		fail(w, err, "Timeline")
		return
	}
	platform.JSON(w, 200, out)
}

// scheduleIssue sets an issue's start and due dates, as the timeline's
// drag or its Reschedule dialog does.
func (m *Module) scheduleIssue(w http.ResponseWriter, r *http.Request) {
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
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	var in ScheduleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	start, err := checkDate(in.StartDate)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	due, err := checkDate(in.DueDate)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	var curStart, curDue string
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(to_char(start_date,'YYYY-MM-DD'),''),COALESCE(to_char(due_date,'YYYY-MM-DD'),'') FROM work_issues WHERE tenant_id=$1 AND id::text=$2`,
		tenantOf(ctx), x.id).Scan(&curStart, &curDue); err != nil {
		fail(w, err, "Issue")
		return
	}
	newStart, newDue := curStart, curDue
	if in.StartDate != nil {
		newStart = deref(start)
	}
	if in.DueDate != nil {
		newDue = deref(due)
	}
	if newStart != "" && newDue != "" && newStart > newDue {
		platform.Error(w, 400, "The start date is after the due date")
		return
	}
	if newStart == curStart && newDue == curDue {
		platform.JSON(w, 200, map[string]string{"key": x.key, "startDate": newStart, "dueDate": newDue})
		return
	}
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET start_date=$3::date,due_date=$4::date,due_breached_at=CASE WHEN due_date IS DISTINCT FROM $4::date THEN NULL ELSE due_breached_at END,
 revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, nullable(newStart), nullable(newDue)); err != nil {
			return err
		}
		if newStart != curStart {
			if err := historyTx(ctx, tx, x.id, v, "startDate", curStart, newStart); err != nil {
				return err
			}
		}
		if newDue != curDue {
			if err := historyTx(ctx, tx, x.id, v, "dueDate", curDue, newDue); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.schedule", x.key, "success", nil, map[string]string{"startDate": newStart, "dueDate": newDue})
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.activity(ctx, p, x.id, "updated", v.UserID, v.Name)
	platform.JSON(w, 200, map[string]string{"key": x.key, "startDate": newStart, "dueDate": newDue})
}

// Team is a group of people whose capacity plans count.
type Team struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Archived    bool         `json:"archived"`
	Members     []TeamMember `json:"members"`
}

// TeamMember is a person on a team and the hours a week they give it.
type TeamMember struct {
	UserID       string `json:"userId"`
	Name         string `json:"name"`
	HoursPerWeek int    `json:"hoursPerWeek"`
}

// TeamInput creates or changes a team; members replace the team's.
type TeamInput struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Archived    bool         `json:"archived"`
	Members     []TeamMember `json:"members"`
}

func (m *Module) teams(ctx context.Context, archived bool) ([]Team, error) {
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,archived FROM work_teams WHERE tenant_id=$1 AND ($2 OR NOT archived) ORDER BY lower(name)`, t, archived)
	if err != nil {
		return nil, err
	}
	list := []Team{}
	index := map[string]int{}
	for rows.Next() {
		var x Team
		if err := rows.Scan(&x.ID, &x.Name, &x.Description, &x.Archived); err != nil {
			rows.Close()
			return nil, err
		}
		x.Members = []TeamMember{}
		index[x.ID] = len(list)
		list = append(list, x)
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT team_id::text,user_id,user_name,hours_per_week FROM work_team_members WHERE tenant_id=$1 ORDER BY lower(user_name)`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var mb TeamMember
		if rows.Scan(&id, &mb.UserID, &mb.Name, &mb.HoursPerWeek) == nil {
			if i, ok := index[id]; ok {
				list[i].Members = append(list[i].Members, mb)
			}
		}
	}
	return list, rows.Err()
}

func (m *Module) listTeams(w http.ResponseWriter, r *http.Request) {
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Teams")
		return
	}
	list, err := m.teams(r.Context(), r.URL.Query().Get("archived") == "true")
	if err != nil {
		fail(w, err, "Teams")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) teamInput(ctx context.Context, in TeamInput) (TeamInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, err
	}
	if len(in.Members) > maxTeamMembers {
		return in, refuse(400, "A team has at most "+strconv.Itoa(maxTeamMembers)+" members")
	}
	seen := map[string]bool{}
	out := []TeamMember{}
	for _, mb := range in.Members {
		if seen[mb.UserID] {
			continue
		}
		seen[mb.UserID] = true
		name, ok := m.person(ctx, mb.UserID)
		if !ok {
			return in, refuse(400, "A member is not a person here")
		}
		if mb.HoursPerWeek < 0 || mb.HoursPerWeek > 80 {
			return in, refuse(400, "Hours a week are 0 to 80")
		}
		out = append(out, TeamMember{UserID: mb.UserID, Name: name, HoursPerWeek: mb.HoursPerWeek})
	}
	in.Members = out
	return in, nil
}

func (m *Module) saveTeam(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if !v.Admin {
		platform.Error(w, 403, "Only administrators manage teams")
		return
	}
	id := r.PathValue("id")
	if id != "" && !uuidPattern.MatchString(id) {
		fail(w, errNotFound, "Team")
		return
	}
	var in TeamInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.teamInput(ctx, in)
	if err != nil {
		fail(w, err, "Team")
		return
	}
	status, action := 200, "work.team.update"
	if id == "" {
		id, status, action = platform.ID(), 201, "work.team.create"
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if status == 201 {
			if _, err := tx.Exec(ctx, `INSERT INTO work_teams(tenant_id,id,name,description,archived) VALUES($1,$2,$3,$4,$5)`, t, id, in.Name, in.Description, in.Archived); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_teams SET name=$3,description=$4,archived=$5 WHERE tenant_id=$1 AND id::text=$2`, t, id, in.Name, in.Description, in.Archived)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errNotFound
			}
			if _, err := tx.Exec(ctx, `DELETE FROM work_team_members WHERE tenant_id=$1 AND team_id::text=$2`, t, id); err != nil {
				return err
			}
		}
		for _, mb := range in.Members {
			if _, err := tx.Exec(ctx, `INSERT INTO work_team_members(tenant_id,team_id,user_id,user_name,hours_per_week) VALUES($1,$2,$3,$4,$5)`, t, id, mb.UserID, mb.Name, mb.HoursPerWeek); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, map[string]any{"name": in.Name, "members": len(in.Members), "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Team")
		return
	}
	platform.JSON(w, status, Team{ID: id, Name: in.Name, Description: in.Description, Archived: in.Archived, Members: in.Members})
}

// Absence is time a person is away: vacation, leave or a holiday.
type Absence struct {
	ID       string `json:"id"`
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
	From     string `json:"from"`
	To       string `json:"to"`
	// Note is shown to the person and administrators only.
	Note string `json:"note"`
	Mine bool   `json:"mine"`
}

// AbsenceInput records an absence; userId is yourself unless you are an
// administrator.
type AbsenceInput struct {
	UserID string `json:"userId"`
	From   string `json:"from"`
	To     string `json:"to"`
	Note   string `json:"note"`
}

// rangeOf reads from and to (dates), defaulting to the next 90 days and
// bounded to maxDays.
func (m *Module) rangeOf(r *http.Request, maxDays int) (time.Time, time.Time, error) {
	now := m.now()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 90)
	q := r.URL.Query()
	if s := q.Get("from"); s != "" {
		d, ok := parseDay(s)
		if !ok {
			return from, to, refuse(400, "from is a date such as 2026-01-31")
		}
		from = d
		to = d.AddDate(0, 0, 90)
	}
	if s := q.Get("to"); s != "" {
		d, ok := parseDay(s)
		if !ok {
			return from, to, refuse(400, "to is a date such as 2026-01-31")
		}
		to = d
	}
	if to.Before(from) {
		return from, to, refuse(400, "to is before from")
	}
	if to.Sub(from) > time.Duration(maxDays)*24*time.Hour {
		return from, to, refuse(400, "Ask for at most "+strconv.Itoa(maxDays)+" days")
	}
	return from, to, nil
}

func (m *Module) absences(ctx context.Context, v Viewer, from, to time.Time, users []string) ([]Absence, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,user_id,user_name,to_char(from_date,'YYYY-MM-DD'),to_char(to_date,'YYYY-MM-DD'),note FROM work_absences
 WHERE tenant_id=$1 AND removed_at IS NULL AND from_date<=$3 AND to_date>=$2 AND (COALESCE(cardinality($4::text[]),0)=0 OR user_id=ANY($4)) ORDER BY from_date,lower(user_name) LIMIT 2000`,
		tenantOf(ctx), from, to, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Absence{}
	for rows.Next() {
		var a Absence
		if err := rows.Scan(&a.ID, &a.UserID, &a.UserName, &a.From, &a.To, &a.Note); err != nil {
			return nil, err
		}
		a.Mine = a.UserID == v.UserID
		if !a.Mine && !v.Admin {
			a.Note = ""
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) listAbsences(w http.ResponseWriter, r *http.Request) {
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Absences")
		return
	}
	from, to, err := m.rangeOf(r, maxAbsenceDays)
	if err != nil {
		fail(w, err, "Absences")
		return
	}
	var users []string
	if u := r.URL.Query().Get("user"); u != "" {
		users = []string{u}
	}
	out, err := m.absences(r.Context(), v, from, to, users)
	if err != nil {
		fail(w, err, "Absences")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createAbsence(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Absence")
		return
	}
	var in AbsenceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.UserID == "" {
		in.UserID = v.UserID
	}
	if in.UserID != v.UserID && !v.Admin {
		platform.Error(w, 403, "Only administrators record others' absences")
		return
	}
	name, ok := m.person(ctx, in.UserID)
	if !ok {
		platform.Error(w, 400, "That is not a person here")
		return
	}
	from, ok1 := parseDay(in.From)
	to, ok2 := parseDay(in.To)
	if !ok1 || !ok2 || to.Before(from) || to.Sub(from) > maxAbsenceDays*24*time.Hour {
		platform.Error(w, 400, "Give a from and to date, at most a year apart")
		return
	}
	note, err := line(in.Note, 200, "Note")
	if err != nil {
		fail(w, err, "Absence")
		return
	}
	if err := m.allow(ctx, v.UserID, "plan-write", planWritesPerMin); err != nil {
		fail(w, err, "Absence")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_absences WHERE tenant_id=$1 AND user_id=$2 AND removed_at IS NULL`, tenantOf(ctx), in.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= absencesPerPerson {
			return refuse(409, "A person has at most "+strconv.Itoa(absencesPerPerson)+" absences; remove old ones first")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_absences(tenant_id,id,user_id,user_name,from_date,to_date,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			tenantOf(ctx), id, in.UserID, name, from, to, note, v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.absence.create", id, "success", nil, map[string]string{"user": name, "from": in.From, "to": in.To})
	})
	if err != nil {
		fail(w, err, "Absence")
		return
	}
	platform.JSON(w, 201, Absence{ID: id, UserID: in.UserID, UserName: name, From: from.Format(dateLayout), To: to.Format(dateLayout), Note: note, Mine: in.UserID == v.UserID})
}

// removeAbsence marks an absence removed; the row stays for the audit.
func (m *Module) removeAbsence(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	id := r.PathValue("id")
	if workUser(v) != nil || !uuidPattern.MatchString(id) {
		fail(w, errNotFound, "Absence")
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var owner string
		if err := tx.QueryRow(ctx, `SELECT user_id FROM work_absences WHERE tenant_id=$1 AND id::text=$2 AND removed_at IS NULL FOR UPDATE`, tenantOf(ctx), id).Scan(&owner); err != nil {
			return errNotFound
		}
		if owner != v.UserID && !v.Admin {
			return refuse(403, "Only the person or an administrator removes an absence")
		}
		if _, err := tx.Exec(ctx, `UPDATE work_absences SET removed_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.absence.remove", id, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Absence")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// MemberCapacity is a team member's time in a range, and the open work
// assigned to them due in it (from the projects the caller may browse).
type MemberCapacity struct {
	UserID          string  `json:"userId"`
	Name            string  `json:"name"`
	HoursPerWeek    int     `json:"hoursPerWeek"`
	WorkingDays     int     `json:"workingDays"`
	AbsentDays      int     `json:"absentDays"`
	CapacityHours   float64 `json:"capacityHours"`
	AssignedHours   float64 `json:"assignedHours"`
	AssignedPoints  float64 `json:"assignedPoints"`
	AssignedIssues  int     `json:"assignedIssues"`
	OverCapacity    bool    `json:"overCapacity"`
	UnestimatedOpen int     `json:"unestimatedOpen"`
}

// TeamCapacity is a team's capacity in a range.
type TeamCapacity struct {
	TeamID        string           `json:"teamId"`
	Name          string           `json:"name"`
	From          string           `json:"from"`
	To            string           `json:"to"`
	Members       []MemberCapacity `json:"members"`
	CapacityHours float64          `json:"capacityHours"`
	AssignedHours float64          `json:"assignedHours"`
}

// workingDays counts Monday to Friday from from to to, inclusive.
func workingDays(from, to time.Time) []time.Time {
	var out []time.Time
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			out = append(out, d)
		}
	}
	return out
}

func (m *Module) capacity(ctx context.Context, v Viewer, team Team, from, to time.Time, browse []string) (TeamCapacity, error) {
	out := TeamCapacity{TeamID: team.ID, Name: team.Name, From: from.Format(dateLayout), To: to.Format(dateLayout), Members: []MemberCapacity{}}
	users := make([]string, 0, len(team.Members))
	for _, mb := range team.Members {
		users = append(users, mb.UserID)
	}
	absent, err := m.absences(ctx, v, from, to, users)
	if err != nil {
		return out, err
	}
	type load struct {
		minutes, n, unestimated int
		points                  float64
	}
	loads := map[string]load{}
	if len(users) > 0 && len(browse) > 0 {
		rows, err := m.DB.Query(ctx, `SELECT i.assignee_id,count(*),COALESCE(sum(COALESCE(i.remaining_estimate,i.original_estimate,0)),0),COALESCE(sum(i.story_points),0)::float8,
 count(*) FILTER (WHERE i.remaining_estimate IS NULL AND i.original_estimate IS NULL)
 FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.deleted_at IS NULL AND s.category<>'done' AND i.assignee_id=ANY($2) AND i.project_id::text=ANY($3)
 AND COALESCE(i.due_date,i.start_date) BETWEEN $4 AND $5 GROUP BY i.assignee_id`, tenantOf(ctx), users, browse, from, to)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var u string
			var l load
			if rows.Scan(&u, &l.n, &l.minutes, &l.points, &l.unestimated) == nil {
				loads[u] = l
			}
		}
		rows.Close()
	}
	days := workingDays(from, to)
	for _, mb := range team.Members {
		c := MemberCapacity{UserID: mb.UserID, Name: mb.Name, HoursPerWeek: mb.HoursPerWeek, WorkingDays: len(days)}
		for _, d := range days {
			for _, a := range absent {
				if a.UserID == mb.UserID && a.From <= d.Format(dateLayout) && a.To >= d.Format(dateLayout) {
					c.AbsentDays++
					break
				}
			}
		}
		c.CapacityHours = float64(c.WorkingDays-c.AbsentDays) * float64(mb.HoursPerWeek) / 5
		l := loads[mb.UserID]
		c.AssignedHours = float64(l.minutes) / 60
		c.AssignedPoints = l.points
		c.AssignedIssues = l.n
		c.UnestimatedOpen = l.unestimated
		c.OverCapacity = c.AssignedHours > c.CapacityHours
		out.CapacityHours += c.CapacityHours
		out.AssignedHours += c.AssignedHours
		out.Members = append(out.Members, c)
	}
	return out, nil
}

func browseIDs(cans map[string]Can) []string {
	out := make([]string, 0, len(cans))
	for id, c := range cans {
		if c["browse"] {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func (m *Module) teamCapacity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Team")
		return
	}
	from, to, err := m.rangeOf(r, maxCalendarDays)
	if err != nil {
		fail(w, err, "Capacity")
		return
	}
	list, err := m.teams(ctx, true)
	if err != nil {
		fail(w, err, "Team")
		return
	}
	i := slices.IndexFunc(list, func(t Team) bool { return t.ID == r.PathValue("id") })
	if i < 0 {
		fail(w, errNotFound, "Team")
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Capacity")
		return
	}
	out, err := m.capacity(ctx, v, list[i], from, to, browseIDs(cans))
	if err != nil {
		fail(w, err, "Capacity")
		return
	}
	platform.JSON(w, 200, out)
}

// Plan is a cross-project plan: the issues of its projects, the capacity
// of its teams, scenarios and risks.
type Plan struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	OwnerID     string    `json:"ownerId"`
	OwnerName   string    `json:"ownerName"`
	ProjectIDs  []string  `json:"projectIds"`
	TeamIDs     []string  `json:"teamIds"`
	Shared      bool      `json:"shared"`
	Archived    bool      `json:"archived"`
	CanEdit     bool      `json:"canEdit"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// PlanInput creates or changes a plan.
type PlanInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ProjectIDs  []string `json:"projectIds"`
	TeamIDs     []string `json:"teamIds"`
	Shared      bool     `json:"shared"`
	Archived    bool     `json:"archived"`
}

// Scenario is a what-if set of dates in a plan; applying it writes them.
type Scenario struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Changes []ScenarioChange `json:"changes"`
}

// ScenarioChange moves one issue in a scenario.
type ScenarioChange struct {
	IssueID   string `json:"issueId"`
	StartDate string `json:"startDate"`
	DueDate   string `json:"dueDate"`
}

// ScenarioInput names a scenario and replaces its changes.
type ScenarioInput struct {
	Name    string           `json:"name"`
	Changes []ScenarioChange `json:"changes"`
}

// Risk is a risk to a plan, scored by likelihood and impact (1 to 5).
type Risk struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Likelihood  int       `json:"likelihood"`
	Impact      int       `json:"impact"`
	Score       int       `json:"score"`
	Status      string    `json:"status"`
	IssueKey    string    `json:"issueKey"`
	CreatedBy   string    `json:"createdBy"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RiskInput creates or changes a risk; issueKey links an issue you may
// browse.
type RiskInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Likelihood  int    `json:"likelihood"`
	Impact      int    `json:"impact"`
	Status      string `json:"status"`
	IssueKey    string `json:"issueKey"`
}

// PlanRollup sums a plan's issues.
type PlanRollup struct {
	Start           string  `json:"start"`
	End             string  `json:"end"`
	Issues          int     `json:"issues"`
	Done            int     `json:"done"`
	Points          float64 `json:"points"`
	EstimateMinutes int     `json:"estimateMinutes"`
	Unscheduled     int     `json:"unscheduled"`
	Late            int     `json:"late"`
}

// PlanView is a plan as one person sees it, with a scenario applied.
type PlanView struct {
	Plan      Plan             `json:"plan"`
	Scenarios []Scenario       `json:"scenarios"`
	Scenario  string           `json:"scenario"`
	Timeline  Timeline         `json:"timeline"`
	Rollup    PlanRollup       `json:"rollup"`
	Capacity  []TeamCapacity   `json:"capacity"`
	Risks     []Risk           `json:"risks"`
	Projects  []ProjectSummary `json:"projects"`
}

// ProjectSummary names a project of a plan the person may browse.
type ProjectSummary struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

const planColumns = `id::text,name,description,owner_id,owner_name,COALESCE((SELECT array_agg(x::text) FROM unnest(project_ids) x),'{}'),
 COALESCE((SELECT array_agg(x::text) FROM unnest(team_ids) x),'{}'),shared,archived,created_at,updated_at`

func scanPlan(row pgx.Row) (Plan, error) {
	var p Plan
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.OwnerID, &p.OwnerName, &p.ProjectIDs, &p.TeamIDs, &p.Shared, &p.Archived, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// mayRead says whether a person sees a plan: its owner, administrators,
// and, when shared, anyone who may browse one of its projects.
func (p Plan) mayRead(v Viewer, cans map[string]Can) bool {
	if p.OwnerID == v.UserID || v.Admin {
		return true
	}
	if !p.Shared {
		return false
	}
	for _, id := range p.ProjectIDs {
		if cans[id]["browse"] {
			return true
		}
	}
	return false
}

// plan loads a plan the caller may read; others are not found.
func (m *Module) plan(ctx context.Context, v Viewer, id string) (Plan, map[string]Can, []projectRow, error) {
	if workUser(v) != nil || !uuidPattern.MatchString(id) {
		return Plan{}, nil, nil, errNotFound
	}
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM work_plans WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id))
	if err != nil {
		return p, nil, nil, errNotFound
	}
	cans, seen, err := m.browsable(ctx, v)
	if err != nil {
		return p, nil, nil, err
	}
	if !p.mayRead(v, cans) {
		return p, nil, nil, errNotFound
	}
	p.CanEdit = p.OwnerID == v.UserID || v.Admin
	return p, cans, seen, nil
}

func (m *Module) listPlans(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Plans")
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Plans")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+planColumns+` FROM work_plans WHERE tenant_id=$1 AND ($2 OR NOT archived) ORDER BY lower(name) LIMIT 500`, tenantOf(ctx), r.URL.Query().Get("archived") == "true")
	if err != nil {
		fail(w, err, "Plans")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Plan, error) { return scanPlan(row) })
	if err != nil {
		fail(w, err, "Plans")
		return
	}
	out := []Plan{}
	for _, p := range list {
		if p.mayRead(v, cans) {
			p.CanEdit = p.OwnerID == v.UserID || v.Admin
			// Only projects the caller may browse are named.
			p.ProjectIDs = slices.DeleteFunc(p.ProjectIDs, func(id string) bool { return !cans[id]["browse"] })
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) planInput(ctx context.Context, v Viewer, in PlanInput, keep []string) (PlanInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 1000, "Description"); err != nil {
		return in, err
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return in, err
	}
	projects := []string{}
	for _, ref := range unique(in.ProjectIDs) {
		p, _, err := m.project(ctx, v, ref)
		if err != nil {
			return in, refuse(400, "Add projects you may browse")
		}
		if !slices.Contains(projects, p.ID) {
			projects = append(projects, p.ID)
		}
	}
	// Projects already on the plan that the caller cannot see stay on it.
	for _, id := range keep {
		if !cans[id]["browse"] && !slices.Contains(projects, id) {
			projects = append(projects, id)
		}
	}
	if len(projects) > 20 {
		return in, refuse(400, "A plan covers at most 20 projects")
	}
	in.ProjectIDs = projects
	teams := unique(in.TeamIDs)
	if len(teams) > 20 {
		return in, refuse(400, "A plan counts at most 20 teams")
	}
	for _, id := range teams {
		var ok bool
		if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT true FROM work_teams WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&ok) != nil {
			return in, refuse(400, "A team is not known")
		}
	}
	in.TeamIDs = teams
	return in, nil
}

func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Plan")
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.planInput(ctx, v, in, nil)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	if err := m.allow(ctx, v.UserID, "plan-write", planWritesPerMin); err != nil {
		fail(w, err, "Plan")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_plans(tenant_id,id,name,description,owner_id,owner_name,project_ids,team_ids,shared) VALUES($1,$2,$3,$4,$5,$6,$7::uuid[],$8::uuid[],$9)`,
			tenantOf(ctx), id, in.Name, in.Description, v.UserID, v.Name, in.ProjectIDs, in.TeamIDs, in.Shared); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.plan.create", id, "success", nil, map[string]any{"name": in.Name, "projects": len(in.ProjectIDs), "shared": in.Shared})
	})
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	p, _, _, err := m.plan(ctx, v, id)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	platform.JSON(w, 201, p)
}

func (m *Module) updatePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, _, err := m.plan(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	if !p.CanEdit {
		platform.Error(w, 403, "Only the plan's owner or an administrator changes it")
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err = m.planInput(ctx, v, in, p.ProjectIDs)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_plans SET name=$3,description=$4,project_ids=$5::uuid[],team_ids=$6::uuid[],shared=$7,archived=$8,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), p.ID, in.Name, in.Description, in.ProjectIDs, in.TeamIDs, in.Shared, in.Archived); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.plan.update", p.ID, "success", nil, map[string]any{"name": in.Name, "projects": len(in.ProjectIDs), "shared": in.Shared, "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	p, _, _, err = m.plan(ctx, v, p.ID)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) scenarios(ctx context.Context, planID string) ([]Scenario, error) {
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM work_plan_scenarios WHERE tenant_id=$1 AND plan_id::text=$2 AND NOT archived ORDER BY created_at`, t, planID)
	if err != nil {
		return nil, err
	}
	list := []Scenario{}
	index := map[string]int{}
	for rows.Next() {
		var s Scenario
		if rows.Scan(&s.ID, &s.Name) == nil {
			s.Changes = []ScenarioChange{}
			index[s.ID] = len(list)
			list = append(list, s)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT c.scenario_id::text,c.issue_id::text,COALESCE(to_char(c.start_date,'YYYY-MM-DD'),''),COALESCE(to_char(c.due_date,'YYYY-MM-DD'),'')
 FROM work_plan_changes c JOIN work_plan_scenarios s ON s.id=c.scenario_id AND s.tenant_id=c.tenant_id WHERE c.tenant_id=$1 AND s.plan_id::text=$2`, t, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sid string
		var c ScenarioChange
		if rows.Scan(&sid, &c.IssueID, &c.StartDate, &c.DueDate) == nil {
			if i, ok := index[sid]; ok {
				list[i].Changes = append(list[i].Changes, c)
			}
		}
	}
	return list, rows.Err()
}

func (m *Module) risks(ctx context.Context, planID string, cans map[string]Can) ([]Risk, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.title,r.description,r.likelihood,r.impact,r.status,COALESCE(i.key,''),COALESCE(i.project_id::text,''),r.created_by,r.updated_at
 FROM work_plan_risks r LEFT JOIN work_issues i ON i.id=r.issue_id AND i.tenant_id=r.tenant_id AND i.deleted_at IS NULL
 WHERE r.tenant_id=$1 AND r.plan_id::text=$2 ORDER BY r.status='closed',r.likelihood*r.impact DESC,r.created_at`, tenantOf(ctx), planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Risk{}
	for rows.Next() {
		var x Risk
		var pid string
		if err := rows.Scan(&x.ID, &x.Title, &x.Description, &x.Likelihood, &x.Impact, &x.Status, &x.IssueKey, &pid, &x.CreatedBy, &x.UpdatedAt); err != nil {
			return nil, err
		}
		if pid != "" && !cans[pid]["browse"] {
			// A linked issue the caller may not browse is not named.
			x.IssueKey = ""
		}
		x.Score = x.Likelihood * x.Impact
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) getPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, cans, seen, err := m.plan(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	if err := m.allow(ctx, v.UserID, "timeline", timelinesPerMin); err != nil {
		fail(w, err, "Plan")
		return
	}
	var projects []projectRow
	out := PlanView{Plan: p, Projects: []ProjectSummary{}, Capacity: []TeamCapacity{}}
	for _, sp := range seen {
		if slices.Contains(p.ProjectIDs, sp.ID) {
			projects = append(projects, sp)
			out.Projects = append(out.Projects, ProjectSummary{ID: sp.ID, Key: sp.Key, Name: sp.Name})
		}
	}
	out.Plan.ProjectIDs = slices.DeleteFunc(slices.Clone(p.ProjectIDs), func(id string) bool { return !cans[id]["browse"] })
	q := r.URL.Query()
	level := 0
	if s := q.Get("level"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= -1 && n <= 5 {
			level = n
		}
	}
	if out.Timeline, err = m.timeline(ctx, cans, projects, level, q.Get("q"), ""); err != nil {
		fail(w, err, "Plan")
		return
	}
	if out.Scenarios, err = m.scenarios(ctx, p.ID); err != nil {
		fail(w, err, "Plan")
		return
	}
	if sid := q.Get("scenario"); sid != "" {
		if i := slices.IndexFunc(out.Scenarios, func(s Scenario) bool { return s.ID == sid }); i >= 0 {
			out.Scenario = sid
			applyScenario(out.Timeline.Items, out.Scenarios[i])
		}
	}
	// Scenario changes name only issues the caller sees.
	visible := map[string]bool{}
	for _, x := range out.Timeline.Items {
		visible[x.ID] = true
	}
	for i := range out.Scenarios {
		out.Scenarios[i].Changes = slices.DeleteFunc(out.Scenarios[i].Changes, func(c ScenarioChange) bool { return !visible[c.IssueID] })
	}
	out.Rollup = rollup(out.Timeline.Items)
	from, to := planRange(out.Rollup, m.now())
	teams, err := m.teams(ctx, true)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	for _, t := range teams {
		if slices.Contains(p.TeamIDs, t.ID) {
			c, err := m.capacity(ctx, v, t, from, to, browseIDs(cans))
			if err != nil {
				fail(w, err, "Plan")
				return
			}
			out.Capacity = append(out.Capacity, c)
		}
	}
	if out.Risks, err = m.risks(ctx, p.ID, cans); err != nil {
		fail(w, err, "Plan")
		return
	}
	platform.JSON(w, 200, out)
}

// applyScenario moves the items a scenario changes, then marks late ones.
func applyScenario(items []TimelineItem, s Scenario) {
	byID := map[string]ScenarioChange{}
	for _, c := range s.Changes {
		byID[c.IssueID] = c
	}
	for i := range items {
		if c, ok := byID[items[i].ID]; ok {
			items[i].StartDate, items[i].DueDate, items[i].Changed = c.StartDate, c.DueDate, true
		}
	}
	markLate(items)
}

func rollup(items []TimelineItem) PlanRollup {
	var r PlanRollup
	onPlan := map[string]bool{}
	for _, x := range items {
		onPlan[x.ID] = true
	}
	for _, x := range items {
		r.Issues++
		if x.StatusCategory == "done" {
			r.Done++
		}
		// An item's points and estimate include its children's.
		if x.ParentID == "" || !onPlan[x.ParentID] {
			r.Points += x.Points
			r.EstimateMinutes += x.EstimateMinutes
		}
		if x.Late {
			r.Late++
		}
		start, end := x.StartDate, x.DueDate
		if start == "" {
			start = end
		}
		if end == "" {
			end = start
		}
		if start == "" {
			r.Unscheduled++
			continue
		}
		if r.Start == "" || start < r.Start {
			r.Start = start
		}
		if end > r.End {
			r.End = end
		}
	}
	return r
}

// planRange is the range capacity counts over: the plan's dates, or the
// next 90 days, bounded to maxCalendarDays.
func planRange(r PlanRollup, now time.Time) (time.Time, time.Time) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	from, ok1 := parseDay(r.Start)
	to, ok2 := parseDay(r.End)
	if !ok1 || !ok2 || to.Before(today) {
		return today, today.AddDate(0, 0, 90)
	}
	if from.Before(today) {
		from = today
	}
	if to.Sub(from) > maxCalendarDays*24*time.Hour {
		to = from.AddDate(0, 0, maxCalendarDays)
	}
	return from, to
}

// editablePlan loads a plan the caller may change.
func (m *Module) editablePlan(w http.ResponseWriter, r *http.Request) (Plan, map[string]Can, bool) {
	v := m.viewer(r)
	p, cans, _, err := m.plan(r.Context(), v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Plan")
		return p, nil, false
	}
	if !p.CanEdit {
		platform.Error(w, 403, "Only the plan's owner or an administrator changes it")
		return p, nil, false
	}
	if err := m.allow(r.Context(), v.UserID, "plan-write", planWritesPerMin); err != nil {
		fail(w, err, "Plan")
		return p, nil, false
	}
	return p, cans, true
}

func (m *Module) scenarioInput(ctx context.Context, p Plan, cans map[string]Can, in ScenarioInput) (ScenarioInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if len(in.Changes) > maxPlanChanges {
		return in, refuse(400, "A scenario moves at most "+strconv.Itoa(maxPlanChanges)+" issues")
	}
	seen := map[string]bool{}
	out := []ScenarioChange{}
	for _, c := range in.Changes {
		if !uuidPattern.MatchString(c.IssueID) || seen[c.IssueID] {
			continue
		}
		seen[c.IssueID] = true
		for _, d := range []string{c.StartDate, c.DueDate} {
			if d != "" {
				if _, ok := parseDay(d); !ok {
					return in, refuse(400, "Dates are such as 2026-01-31")
				}
			}
		}
		if c.StartDate != "" && c.DueDate != "" && c.StartDate > c.DueDate {
			return in, refuse(400, "A start date is after its due date")
		}
		var pid string
		if m.DB.QueryRow(ctx, `SELECT project_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, tenantOf(ctx), c.IssueID).Scan(&pid) != nil ||
			!slices.Contains(p.ProjectIDs, pid) || !cans[pid]["browse"] {
			return in, refuse(400, "Move issues of the plan's projects you may browse")
		}
		out = append(out, c)
	}
	in.Changes = out
	return in, nil
}

func (m *Module) saveScenario(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, cans, ok := m.editablePlan(w, r)
	if !ok {
		return
	}
	var in ScenarioInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.scenarioInput(ctx, p, cans, in)
	if err != nil {
		fail(w, err, "Scenario")
		return
	}
	sid := r.PathValue("scenario")
	status, action := 200, "work.plan.scenario.update"
	if sid == "" {
		sid, status, action = platform.ID(), 201, "work.plan.scenario.create"
	} else if !uuidPattern.MatchString(sid) {
		fail(w, errNotFound, "Scenario")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if status == 201 {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_plan_scenarios WHERE tenant_id=$1 AND plan_id::text=$2 AND NOT archived`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 20 {
				return refuse(409, "A plan has at most 20 scenarios")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_plan_scenarios(tenant_id,id,plan_id,name) VALUES($1,$2,$3,$4)`, t, sid, p.ID, in.Name); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_plan_scenarios SET name=$4 WHERE tenant_id=$1 AND id::text=$2 AND plan_id::text=$3 AND NOT archived`, t, sid, p.ID, in.Name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errNotFound
			}
			// Changes to issues the caller cannot see are kept.
			if _, err := tx.Exec(ctx, `DELETE FROM work_plan_changes c USING work_issues i WHERE c.tenant_id=$1 AND c.scenario_id::text=$2 AND i.id=c.issue_id AND i.tenant_id=c.tenant_id
 AND i.project_id::text=ANY($3)`, t, sid, browseIDs(cans)); err != nil {
				return err
			}
		}
		for _, c := range in.Changes {
			var start, due any
			if c.StartDate != "" {
				start = c.StartDate
			}
			if c.DueDate != "" {
				due = c.DueDate
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_plan_changes(tenant_id,scenario_id,issue_id,start_date,due_date) VALUES($1,$2,$3,$4::date,$5::date)
 ON CONFLICT(scenario_id,issue_id) DO UPDATE SET start_date=EXCLUDED.start_date,due_date=EXCLUDED.due_date`, t, sid, c.IssueID, start, due); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, action, sid, "success", nil, map[string]any{"plan": p.ID, "name": in.Name, "changes": len(in.Changes)})
	})
	if err != nil {
		fail(w, err, "Scenario")
		return
	}
	platform.JSON(w, status, Scenario{ID: sid, Name: in.Name, Changes: in.Changes})
}

// archiveScenario drops a scenario from the plan; its rows stay.
func (m *Module) archiveScenario(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, ok := m.editablePlan(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("scenario")
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_plan_scenarios SET archived=true WHERE tenant_id=$1 AND id::text=$2 AND plan_id::text=$3 AND NOT archived`, tenantOf(ctx), sid, p.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return platform.AuditTx(ctx, tx, r, "work.plan.scenario.archive", sid, "success", nil, map[string]string{"plan": p.ID})
	})
	if err != nil {
		fail(w, err, "Scenario")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ApplyResult says which of a scenario's moves were written.
type ApplyResult struct {
	Applied []string `json:"applied"`
	Skipped []string `json:"skipped"`
}

// applyScenarioDates writes a scenario's dates to the issues the caller
// may edit; the others are skipped and named.
func (m *Module) applyScenarioDates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, cans, ok := m.editablePlan(w, r)
	if !ok {
		return
	}
	list, err := m.scenarios(ctx, p.ID)
	if err != nil {
		fail(w, err, "Scenario")
		return
	}
	i := slices.IndexFunc(list, func(s Scenario) bool { return s.ID == r.PathValue("scenario") })
	if i < 0 {
		fail(w, errNotFound, "Scenario")
		return
	}
	out := ApplyResult{Applied: []string{}, Skipped: []string{}}
	type moved struct {
		key  string
		proj projectRow
		id   string
	}
	var done []moved
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		for _, c := range list[i].Changes {
			x, pr, can, err := m.issue(ctx, v, c.IssueID)
			if err != nil {
				continue
			}
			if !can["edit"] || writable(x, pr) != nil || !cans[pr.ID]["browse"] {
				out.Skipped = append(out.Skipped, x.key)
				continue
			}
			var curStart, curDue string
			if err := tx.QueryRow(ctx, `SELECT COALESCE(to_char(start_date,'YYYY-MM-DD'),''),COALESCE(to_char(due_date,'YYYY-MM-DD'),'') FROM work_issues WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`,
				tenantOf(ctx), x.id).Scan(&curStart, &curDue); err != nil {
				return err
			}
			if curStart == c.StartDate && curDue == c.DueDate {
				continue
			}
			var start, due any
			if c.StartDate != "" {
				start = c.StartDate
			}
			if c.DueDate != "" {
				due = c.DueDate
			}
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET start_date=$3::date,due_date=$4::date,due_breached_at=CASE WHEN due_date IS DISTINCT FROM $4::date THEN NULL ELSE due_breached_at END,
 revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, start, due); err != nil {
				return err
			}
			if curStart != c.StartDate {
				if err := historyTx(ctx, tx, x.id, v, "startDate", curStart, c.StartDate); err != nil {
					return err
				}
			}
			if curDue != c.DueDate {
				if err := historyTx(ctx, tx, x.id, v, "dueDate", curDue, c.DueDate); err != nil {
					return err
				}
			}
			out.Applied = append(out.Applied, x.key)
			done = append(done, moved{x.key, pr, x.id})
		}
		return platform.AuditTx(ctx, tx, r, "work.plan.scenario.apply", list[i].ID, "success", nil, map[string]any{"plan": p.ID, "applied": out.Applied, "skipped": len(out.Skipped)})
	})
	if err != nil {
		fail(w, err, "Scenario")
		return
	}
	for _, d := range done {
		m.activity(ctx, d.proj, d.id, "updated", v.UserID, v.Name)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) riskInput(ctx context.Context, v Viewer, p Plan, cans map[string]Can, in RiskInput) (RiskInput, *string, error) {
	var err error
	if in.Title, err = line(in.Title, 120, "Title"); err != nil {
		return in, nil, err
	}
	if in.Title == "" {
		return in, nil, refuse(400, "Title is required")
	}
	if in.Description, err = clean(in.Description, 2000, "Description"); err != nil {
		return in, nil, err
	}
	if in.Likelihood < 1 || in.Likelihood > 5 || in.Impact < 1 || in.Impact > 5 {
		return in, nil, refuse(400, "Likelihood and impact are 1 to 5")
	}
	if in.Status == "" {
		in.Status = "open"
	}
	if in.Status != "open" && in.Status != "mitigated" && in.Status != "closed" {
		return in, nil, refuse(400, "Status is open, mitigated or closed")
	}
	if strings.TrimSpace(in.IssueKey) == "" {
		return in, nil, nil
	}
	x, pr, _, err := m.issue(ctx, v, in.IssueKey)
	if err != nil || !slices.Contains(p.ProjectIDs, pr.ID) || !cans[pr.ID]["browse"] {
		return in, nil, refuse(400, "Link an issue of the plan's projects that you may browse")
	}
	return in, &x.id, nil
}

func (m *Module) saveRisk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, cans, ok := m.editablePlan(w, r)
	if !ok {
		return
	}
	var in RiskInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, issueID, err := m.riskInput(ctx, v, p, cans, in)
	if err != nil {
		fail(w, err, "Risk")
		return
	}
	rid := r.PathValue("risk")
	status, action := 200, "work.plan.risk.update"
	if rid == "" {
		rid, status, action = platform.ID(), 201, "work.plan.risk.create"
	} else if !uuidPattern.MatchString(rid) {
		fail(w, errNotFound, "Risk")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if status == 201 {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_plan_risks WHERE tenant_id=$1 AND plan_id::text=$2`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 200 {
				return refuse(409, "A plan has at most 200 risks")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_plan_risks(tenant_id,id,plan_id,title,description,likelihood,impact,status,issue_id,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				t, rid, p.ID, in.Title, in.Description, in.Likelihood, in.Impact, in.Status, issueID, v.Name); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_plan_risks SET title=$4,description=$5,likelihood=$6,impact=$7,status=$8,issue_id=$9,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND plan_id::text=$3`,
				t, rid, p.ID, in.Title, in.Description, in.Likelihood, in.Impact, in.Status, issueID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errNotFound
			}
		}
		return platform.AuditTx(ctx, tx, r, action, rid, "success", nil, map[string]any{"plan": p.ID, "title": in.Title, "status": in.Status})
	})
	if err != nil {
		fail(w, err, "Risk")
		return
	}
	platform.JSON(w, status, Risk{ID: rid, Title: in.Title, Description: in.Description, Likelihood: in.Likelihood, Impact: in.Impact, Score: in.Likelihood * in.Impact,
		Status: in.Status, IssueKey: strings.ToUpper(strings.TrimSpace(in.IssueKey)), CreatedBy: v.Name, UpdatedAt: m.now()})
}

// Goal is an objective that epics and other issues work towards.
type Goal struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	OwnerID     string      `json:"ownerId"`
	OwnerName   string      `json:"ownerName"`
	TargetDate  string      `json:"targetDate"`
	Status      string      `json:"status"`
	Archived    bool        `json:"archived"`
	CanEdit     bool        `json:"canEdit"`
	Issues      []GoalIssue `json:"issues"`
	// Progress is the share of the linked issues you may browse that are
	// done.
	Progress int `json:"progress"`
}

// GoalIssue is an issue linked to a goal.
type GoalIssue struct {
	ID             string `json:"id"`
	Key            string `json:"key"`
	Summary        string `json:"summary"`
	StatusName     string `json:"statusName"`
	StatusCategory string `json:"statusCategory"`
	Progress       int    `json:"progress"`
}

// GoalInput creates or changes a goal.
type GoalInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	TargetDate  string `json:"targetDate"`
	Status      string `json:"status"`
	Archived    bool   `json:"archived"`
	// IssueKeys replaces the linked issues the caller may browse.
	IssueKeys []string `json:"issueKeys"`
}

var goalStatuses = []string{"on_track", "at_risk", "off_track", "done"}

func (m *Module) goals(ctx context.Context, v Viewer, cans map[string]Can, archived bool, id string) ([]Goal, error) {
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,owner_id,owner_name,COALESCE(to_char(target_date,'YYYY-MM-DD'),''),status,archived FROM work_goals
 WHERE tenant_id=$1 AND ($2 OR NOT archived) AND ($3='' OR id::text=$3) ORDER BY archived,target_date NULLS LAST,lower(name) LIMIT 500`, t, archived, id)
	if err != nil {
		return nil, err
	}
	list := []Goal{}
	index := map[string]int{}
	for rows.Next() {
		var g Goal
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.OwnerID, &g.OwnerName, &g.TargetDate, &g.Status, &g.Archived); err != nil {
			rows.Close()
			return nil, err
		}
		g.CanEdit = g.OwnerID == v.UserID || v.Admin
		g.Issues = []GoalIssue{}
		index[g.ID] = len(list)
		list = append(list, g)
	}
	rows.Close()
	ids := make([]string, 0, len(list))
	for _, g := range list {
		ids = append(ids, g.ID)
	}
	rows, err = m.DB.Query(ctx, `SELECT g.goal_id::text,i.id::text,i.key,i.summary,s.name,s.category,
 COALESCE((SELECT (count(*) FILTER (WHERE cs.category='done'))*100/NULLIF(count(*),0) FROM work_issues c JOIN work_statuses cs ON cs.id=c.status_id AND cs.tenant_id=c.tenant_id
  WHERE c.tenant_id=i.tenant_id AND c.parent_id=i.id AND c.deleted_at IS NULL AND c.project_id::text=ANY($3)),CASE WHEN s.category='done' THEN 100 ELSE 0 END)
 FROM work_goal_issues g JOIN work_issues i ON i.id=g.issue_id AND i.tenant_id=g.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE g.tenant_id=$1 AND g.goal_id::text=ANY($2) AND i.deleted_at IS NULL AND i.project_id::text=ANY($3) ORDER BY i.key`, t, ids, browseIDs(cans))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gid string
		var x GoalIssue
		if rows.Scan(&gid, &x.ID, &x.Key, &x.Summary, &x.StatusName, &x.StatusCategory, &x.Progress) == nil {
			if i, ok := index[gid]; ok {
				list[i].Issues = append(list[i].Issues, x)
			}
		}
	}
	for i := range list {
		if n := len(list[i].Issues); n > 0 {
			sum := 0
			for _, x := range list[i].Issues {
				sum += x.Progress
			}
			list[i].Progress = sum / n
		}
	}
	return list, rows.Err()
}

func (m *Module) listGoals(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Goals")
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Goals")
		return
	}
	list, err := m.goals(ctx, v, cans, r.URL.Query().Get("archived") == "true", "")
	if err != nil {
		fail(w, err, "Goals")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveGoal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Goal")
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Goal")
		return
	}
	id := r.PathValue("id")
	status, action := 200, "work.goal.update"
	if id == "" {
		if len(cans) == 0 {
			platform.Error(w, 403, "Goals link issues: you may browse no project")
			return
		}
		id, status, action = platform.ID(), 201, "work.goal.create"
	} else {
		cur, err := m.goals(ctx, v, cans, true, id)
		if err != nil || len(cur) == 0 || !uuidPattern.MatchString(id) {
			fail(w, errNotFound, "Goal")
			return
		}
		if !cur[0].CanEdit {
			platform.Error(w, 403, "Only the goal's owner or an administrator changes it")
			return
		}
	}
	var in GoalInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Name, err = line(in.Name, 120, "Name"); err != nil || in.Name == "" {
		platform.Error(w, 400, "Name is required (at most 120 characters)")
		return
	}
	if in.Description, err = clean(in.Description, 2000, "Description"); err != nil {
		fail(w, err, "Goal")
		return
	}
	if in.Status == "" {
		in.Status = "on_track"
	}
	if !slices.Contains(goalStatuses, in.Status) {
		platform.Error(w, 400, "Status is on_track, at_risk, off_track or done")
		return
	}
	var target any
	if in.TargetDate != "" {
		if _, ok := parseDay(in.TargetDate); !ok {
			platform.Error(w, 400, "The target date is such as 2026-01-31")
			return
		}
		target = in.TargetDate
	}
	keys := unique(in.IssueKeys)
	if len(keys) > maxGoalIssues {
		platform.Error(w, 400, "A goal links at most "+strconv.Itoa(maxGoalIssues)+" issues")
		return
	}
	issueIDs := []string{}
	for _, k := range keys {
		x, _, _, err := m.issue(ctx, v, k)
		if err != nil {
			platform.Error(w, 400, "Link issues you may browse")
			return
		}
		issueIDs = append(issueIDs, x.id)
	}
	if err := m.allow(ctx, v.UserID, "plan-write", planWritesPerMin); err != nil {
		fail(w, err, "Goal")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if status == 201 {
			if _, err := tx.Exec(ctx, `INSERT INTO work_goals(tenant_id,id,name,description,owner_id,owner_name,target_date,status,archived) VALUES($1,$2,$3,$4,$5,$6,$7::date,$8,$9)`,
				t, id, in.Name, in.Description, v.UserID, v.Name, target, in.Status, in.Archived); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE work_goals SET name=$3,description=$4,target_date=$5::date,status=$6,archived=$7,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`,
				t, id, in.Name, in.Description, target, in.Status, in.Archived); err != nil {
				return err
			}
			// Links to issues the caller may not browse are kept.
			if _, err := tx.Exec(ctx, `DELETE FROM work_goal_issues g USING work_issues i WHERE g.tenant_id=$1 AND g.goal_id::text=$2 AND i.id=g.issue_id AND i.tenant_id=g.tenant_id
 AND i.project_id::text=ANY($3)`, t, id, browseIDs(cans)); err != nil {
				return err
			}
		}
		for _, iid := range issueIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO work_goal_issues(tenant_id,goal_id,issue_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, t, id, iid); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, map[string]any{"name": in.Name, "status": in.Status, "issues": len(issueIDs), "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Goal")
		return
	}
	list, err := m.goals(ctx, v, cans, true, id)
	if err != nil || len(list) == 0 {
		fail(w, errNotFound, "Goal")
		return
	}
	platform.JSON(w, status, list[0])
}

// CalendarEntry is a due date, sprint or release on the Work calendar.
type CalendarEntry struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Title      string `json:"title"`
	Key        string `json:"key"`
	ProjectKey string `json:"projectKey"`
	Start      string `json:"start"`
	End        string `json:"end"`
	Done       bool   `json:"done"`
}

// calendar lists the due dates, sprints and releases of projects the
// person may browse, from from to to.
func (m *Module) calendar(ctx context.Context, cans map[string]Can, seen []projectRow, from, to time.Time, kinds []string) ([]CalendarEntry, bool, error) {
	t := tenantOf(ctx)
	out := []CalendarEntry{}
	ids := []string{}
	keys := map[string]string{}
	for _, p := range seen {
		if cans[p.ID]["browse"] {
			ids = append(ids, p.ID)
			keys[p.ID] = p.Key
		}
	}
	if len(ids) == 0 {
		return out, false, nil
	}
	want := func(k string) bool { return len(kinds) == 0 || slices.Contains(kinds, k) }
	cut := false
	if want("due") {
		rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.key,i.project_id::text,i.summary,to_char(i.due_date,'YYYY-MM-DD'),s.category='done'
 FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=ANY($2) AND i.deleted_at IS NULL AND i.due_date BETWEEN $3 AND $4 ORDER BY i.due_date,i.key LIMIT $5`, t, ids, from, to, maxCalendarItems+1)
		if err != nil {
			return nil, false, err
		}
		for rows.Next() {
			var e CalendarEntry
			var pid string
			if rows.Scan(&e.ID, &e.Key, &pid, &e.Title, &e.Start, &e.Done) == nil {
				e.Kind, e.End, e.ProjectKey = "due", e.Start, keys[pid]
				out = append(out, e)
			}
		}
		rows.Close()
		if len(out) > maxCalendarItems {
			out, cut = out[:maxCalendarItems], true
		}
	}
	if want("sprint") {
		rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,name,to_char(starts_on,'YYYY-MM-DD'),to_char(COALESCE(ends_on,starts_on),'YYYY-MM-DD'),state='closed'
 FROM work_sprints WHERE tenant_id=$1 AND project_id::text=ANY($2) AND starts_on IS NOT NULL AND starts_on<=$4 AND COALESCE(ends_on,starts_on)>=$3 ORDER BY starts_on LIMIT 500`, t, ids, from, to)
		if err != nil {
			return nil, false, err
		}
		for rows.Next() {
			var e CalendarEntry
			var pid string
			if rows.Scan(&e.ID, &pid, &e.Title, &e.Start, &e.End, &e.Done) == nil {
				e.Kind, e.ProjectKey = "sprint", keys[pid]
				out = append(out, e)
			}
		}
		rows.Close()
	}
	if want("release") {
		rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,name,to_char(release_date,'YYYY-MM-DD'),released FROM work_versions
 WHERE tenant_id=$1 AND project_id::text=ANY($2) AND NOT archived AND release_date BETWEEN $3 AND $4 ORDER BY release_date LIMIT 500`, t, ids, from, to)
		if err != nil {
			return nil, false, err
		}
		for rows.Next() {
			var e CalendarEntry
			var pid string
			if rows.Scan(&e.ID, &pid, &e.Title, &e.Start, &e.Done) == nil {
				e.Kind, e.End, e.ProjectKey = "release", e.Start, keys[pid]
				out = append(out, e)
			}
		}
		rows.Close()
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, cut, nil
}

// WorkCalendar is the Work calendar of a range.
type WorkCalendar struct {
	From    string          `json:"from"`
	To      string          `json:"to"`
	Entries []CalendarEntry `json:"entries"`
	Note    string          `json:"note"`
}

func (m *Module) getCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := workUser(v); err != nil {
		fail(w, err, "Calendar")
		return
	}
	if err := m.allow(ctx, v.UserID, "timeline", timelinesPerMin); err != nil {
		fail(w, err, "Calendar")
		return
	}
	from, to, err := m.rangeOf(r, maxCalendarDays)
	if err != nil {
		fail(w, err, "Calendar")
		return
	}
	cans, seen, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Calendar")
		return
	}
	q := r.URL.Query()
	entries, cut, err := m.calendar(ctx, cans, pickProjects(seen, splitList(q.Get("projects"), 20)), from, to, splitList(q.Get("kinds"), 3))
	if err != nil {
		fail(w, err, "Calendar")
		return
	}
	out := WorkCalendar{From: from.Format(dateLayout), To: to.Format(dateLayout), Entries: entries}
	if cut {
		out.Note = "Showing the first " + strconv.Itoa(maxCalendarItems) + " due dates; choose fewer projects or a shorter range."
	}
	platform.JSON(w, 200, out)
}

// FeedOwner names the person a Change Calendar feed token belongs to
// (changes.Module.FeedOwner); the Work calendar feed takes the same
// tokens. Nil serves no Work feed.
type FeedOwner func(ctx context.Context, token string) (string, error)

// ICal writes iCalendar text: Text escapes a value and Line ends and
// folds a content line (changes.ICalText and changes.ICalLine).
type ICal struct {
	Text func(string) string
	Line func(string) string
}

// icsFeed serves the Work calendar as iCalendar to the holder of a
// calendar subscription token, built as its owner with what they may
// browse now.
func (m *Module) icsFeed(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	if m.FeedOwner == nil || m.ICal.Text == nil || m.ICal.Line == nil || m.ActiveUser == nil {
		platform.Error(w, 404, "Not found")
		return
	}
	userID, err := m.FeedOwner(ctx, r.URL.Query().Get("token"))
	if err != nil {
		var lim interface{ RetryAfter() time.Duration }
		if errors.As(err, &lim) {
			h.Set("Retry-After", strconv.Itoa(int(lim.RetryAfter().Seconds())+1))
			platform.Error(w, 429, err.Error())
			return
		}
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	u, ok := m.ActiveUser(ctx, userID)
	if !ok {
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	v := m.viewerOf(ctx, u)
	if workUser(v) != nil {
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	cans, seen, err := m.browsable(ctx, v)
	if err != nil {
		platform.Error(w, 500, "Could not build the calendar")
		return
	}
	now := m.now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	q := r.URL.Query()
	entries, _, err := m.calendar(ctx, cans, pickProjects(seen, splitList(q.Get("projects"), 20)), today.AddDate(0, 0, -feedBackDays), today.AddDate(0, 0, feedAheadDays), splitList(q.Get("kinds"), 3))
	if err != nil {
		platform.Error(w, 500, "Could not build the calendar")
		return
	}
	body := m.renderICS(entries, m.feedBase(r), now)
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `inline; filename="work-calendar.ics"`)
	_, _ = w.Write(body)
}

// feedBase is the address calendar apps link back to.
func (m *Module) feedBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (m *Module) renderICS(entries []CalendarEntry, base string, now time.Time) []byte {
	var b strings.Builder
	line := func(s string) { b.WriteString(m.ICal.Line(s)) }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//WeManageIt//Work//EN")
	line("CALSCALE:GREGORIAN")
	line("X-WR-CALNAME:Work")
	stamp := now.UTC().Format("20060102T150405Z")
	for _, e := range entries {
		start, ok1 := parseDay(e.Start)
		end, ok2 := parseDay(e.End)
		if !ok1 || !ok2 {
			continue
		}
		title := e.Title
		link := base + "/#Work%20calendar"
		switch e.Kind {
		case "due":
			title = e.Key + " due: " + e.Title
			link = base + "/#work/" + e.Key
		case "sprint":
			title = "Sprint: " + e.Title + " (" + e.ProjectKey + ")"
		case "release":
			title = "Release: " + e.ProjectKey + " " + e.Title
		}
		line("BEGIN:VEVENT")
		line("UID:work-" + e.Kind + "-" + e.ID + "@wemanageit")
		line("DTSTAMP:" + stamp)
		line("DTSTART;VALUE=DATE:" + start.Format("20060102"))
		line("DTEND;VALUE=DATE:" + end.AddDate(0, 0, 1).Format("20060102"))
		line("SUMMARY:" + m.ICal.Text(Cut(title, 300)))
		line("URL:" + link)
		if e.Done {
			line("STATUS:CONFIRMED")
		}
		line("TRANSP:TRANSPARENT")
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return []byte(b.String())
}
