package work

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// This file holds what the Work layout needs about a person and a project:
// the projects they starred and visited, and the project's Summary page.

// schemaV19 adds each person's starred and visited projects.
const schemaV19 = `
CREATE TABLE IF NOT EXISTS work_project_marks(
 user_id text NOT NULL,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 starred boolean NOT NULL DEFAULT false,
 viewed_at timestamptz,
 PRIMARY KEY(user_id,project_id));
INSERT INTO module_migrations VALUES('work',19) ON CONFLICT DO NOTHING;`

// projectMark is one person's own marks on a project.
type projectMark struct {
	Starred  bool
	ViewedAt *time.Time
}

// summaryPeriod is how far back, and ahead, a project's Summary looks.
const summaryPeriod = 7

// ProjectOverview is a project at a glance: only counts and issues of the
// one project, which the caller may browse.
type ProjectOverview struct {
	Open       int `json:"open"`
	Total      int `json:"total"`
	Unassigned int `json:"unassigned"`
	Overdue    int `json:"overdue"`
	// Days is the length of the period Created, Done, Updated and DueSoon
	// count.
	Days     int           `json:"days"`
	Created  int           `json:"created"`
	Done     int           `json:"done"`
	Updated  int           `json:"updated"`
	DueSoon  int           `json:"dueSoon"`
	Statuses []SummaryPart `json:"statuses"`
	// Priorities, Types and People count open issues only.
	Priorities []SummaryPart     `json:"priorities"`
	Types      []SummaryPart     `json:"types"`
	People     []SummaryPart     `json:"people"`
	Due        []IssueRow        `json:"due"`
	Activity   []SummaryActivity `json:"activity"`
}

// SummaryPart is one bar of a breakdown. id is what an issue filter takes
// (a status, a priority, an issue type or a person); empty names nobody.
type SummaryPart struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Icon     string `json:"icon"`
	Count    int    `json:"count"`
}

// SummaryActivity is one recent change in a project. Only plain system
// fields are shown: links and custom fields may name what the reader may
// not see, so they stay on the issue's own history.
type SummaryActivity struct {
	Key       string    `json:"key"`
	Summary   string    `json:"summary"`
	Field     string    `json:"field"`
	To        string    `json:"to"`
	ActorName string    `json:"actorName"`
	At        time.Time `json:"at"`
}

// marks reads the caller's own marks, by project.
func (m *Module) marks(ctx context.Context, userID string) (map[string]projectMark, error) {
	out := map[string]projectMark{}
	if userID == "" {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT project_id::text,starred,viewed_at FROM work_project_marks WHERE tenant_id=$1 AND user_id=$2`, tenantOf(ctx), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var k projectMark
		if err := rows.Scan(&id, &k.Starred, &k.ViewedAt); err != nil {
			return nil, err
		}
		out[id] = k
	}
	return out, rows.Err()
}

// marked fills one project with the caller's own marks; without them it
// reads as not starred and not visited.
func (m *Module) marked(ctx context.Context, userID string, p *Project) {
	if all, err := m.marks(ctx, userID); err == nil {
		p.Starred, p.ViewedAt = all[p.ID].Starred, all[p.ID].ViewedAt
	}
}

func (m *Module) starProject(w http.ResponseWriter, r *http.Request)   { m.markProject(w, r, "star") }
func (m *Module) unstarProject(w http.ResponseWriter, r *http.Request) { m.markProject(w, r, "unstar") }

// visitProject records that the caller opened a project, so Work opens on
// it next time.
func (m *Module) visitProject(w http.ResponseWriter, r *http.Request) { m.markProject(w, r, "visit") }

// markProject changes the caller's own mark on a project they may browse.
// It is theirs alone: nobody else sees it and nothing in the project
// changes, so an archived project can be marked too.
func (m *Module) markProject(w http.ResponseWriter, r *http.Request, mark string) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	set := map[string]string{"star": "starred=true", "unstar": "starred=false", "visit": "viewed_at=now()"}[mark]
	if _, err = m.DB.Exec(ctx, `INSERT INTO work_project_marks(tenant_id,user_id,project_id,starred,viewed_at) VALUES($1,$2,$3,$4,CASE WHEN $5 THEN now() END)
 ON CONFLICT(user_id,project_id) DO UPDATE SET `+set, tenantOf(ctx), v.UserID, p.ID, mark == "star", mark == "visit"); err != nil {
		fail(w, err, "Project")
		return
	}
	w.WriteHeader(204)
}

// projectSummary answers a project's Summary page.
func (m *Module) projectSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	s, err := m.summaryOf(ctx, v, p.ID)
	if err != nil {
		fail(w, err, "Summary")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) summaryOf(ctx context.Context, v Viewer, projectID string) (ProjectOverview, error) {
	t := tenantOf(ctx)
	s := ProjectOverview{Days: summaryPeriod}
	from := rowJoins + ` WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.deleted_at IS NULL AND ` + v.sees("i")
	err := m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE s.category<>'done'),count(*),
 count(*) FILTER (WHERE s.category<>'done' AND i.assignee_id=''),
 count(*) FILTER (WHERE s.category<>'done' AND i.due_date<current_date),
 count(*) FILTER (WHERE i.created_at>now()-make_interval(days=>$3::int)),
 count(*) FILTER (WHERE i.resolved_at>now()-make_interval(days=>$3::int)),
 count(*) FILTER (WHERE i.updated_at>now()-make_interval(days=>$3::int)),
 count(*) FILTER (WHERE s.category<>'done' AND i.due_date BETWEEN current_date AND current_date+$3::int)`+from, t, projectID, summaryPeriod).
		Scan(&s.Open, &s.Total, &s.Unassigned, &s.Overdue, &s.Created, &s.Done, &s.Updated, &s.DueSoon)
	if err != nil {
		return s, err
	}
	open := from + ` AND s.category<>'done'`
	for _, part := range []struct {
		into *[]SummaryPart
		sql  string
	}{
		{&s.Statuses, `SELECT s.id::text,s.name,s.category,'',count(*)` + from + ` GROUP BY s.id,s.name,s.category,s.position ORDER BY array_position(ARRAY['todo','in_progress','done'],s.category),s.position,s.name LIMIT 30`},
		{&s.Priorities, `SELECT i.priority,i.priority,'','',count(*)` + open + ` GROUP BY i.priority ORDER BY array_position(ARRAY['highest','high','medium','low','lowest'],i.priority)`},
		{&s.Types, `SELECT t.id::text,t.name,'',t.icon,count(*)` + open + ` GROUP BY t.id,t.name,t.icon ORDER BY count(*) DESC,t.name LIMIT 20`},
		{&s.People, `SELECT i.assignee_id,max(i.assignee_name),'','',count(*)` + open + ` GROUP BY i.assignee_id ORDER BY count(*) DESC,2 LIMIT 10`},
	} {
		rows, err := m.DB.Query(ctx, part.sql, t, projectID)
		if err != nil {
			return s, err
		}
		if *part.into, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SummaryPart]); err != nil {
			return s, err
		}
	}
	if s.Due, err = collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+open+` AND i.due_date<=current_date+$3::int ORDER BY i.due_date,i.key LIMIT 10`, t, projectID, summaryPeriod)); err != nil {
		return s, err
	}
	rows, err := m.DB.Query(ctx, `SELECT i.key,i.summary,h.field,h.to_value,h.actor_name,h.at FROM work_history h JOIN work_issues i ON i.id=h.issue_id AND i.tenant_id=h.tenant_id
 WHERE h.tenant_id=$1 AND i.project_id::text=$2 AND i.deleted_at IS NULL AND `+v.sees("i")+` AND h.field IN ('created','status','priority','assignee','dueDate','resolution') ORDER BY h.at DESC,h.id DESC LIMIT 12`, t, projectID)
	if err != nil {
		return s, err
	}
	s.Activity, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SummaryActivity])
	return s, err
}
