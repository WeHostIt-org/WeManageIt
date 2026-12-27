package work

// Events for Flows (WK5): issue and sprint changes start Flows with
// WeManageIt Event triggers, after they commit. An event carries what an
// issue is (key, summary, status, priority, assignee, project), never
// comment or description text; the Flow's owner must be able to browse
// the issue for it to start.

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// emitIssue tells Flows and the project's outbound webhooks of an issue
// event.
// changed names the fields an update changed.
func (m *Module) emitIssue(ctx context.Context, issueID, event, actor string, changed ...string) {
	data, projectID, ok := m.issueEvent(ctx, issueID, actor)
	if !ok {
		return
	}
	if len(changed) > 0 {
		data["changed"] = changed
	}
	if m.Event != nil {
		m.Event(ctx, "work.issue."+event, "work_issue", issueID, data)
	}
	// Chat rooms and webhooks have readers of their own, so an issue with a
	// security level stays out of them. Flows check their owner.
	if m.restricted(ctx, issueID) {
		return
	}
	if event != "sla_breached" {
		m.postHooks(ctx, projectID, event, data)
	}
	m.postChat(ctx, projectID, event, data)
}

// emitFlows tells Flows alone of something about an issue, with what more
// there is to say. Never another issue's key or text: its readers differ.
func (m *Module) emitFlows(ctx context.Context, issueID, typ, actor string, more map[string]any) {
	if m.Event == nil {
		return
	}
	data, _, ok := m.issueEvent(ctx, issueID, actor)
	if !ok {
		return
	}
	maps.Copy(data, more)
	m.Event(ctx, typ, "work_issue", issueID, data)
}

// emitVersion tells Flows of a version made or released.
func (m *Module) emitVersion(ctx context.Context, id, event, actor string) {
	if m.Event == nil {
		return
	}
	var name, project, projectID string
	var date *time.Time
	if m.DB.QueryRow(ctx, `SELECT v.name,p.key,p.id::text,v.release_date FROM work_versions v JOIN work_projects p ON p.id=v.project_id AND p.tenant_id=v.tenant_id WHERE v.tenant_id=$1 AND v.id::text=$2`, tenantOf(ctx), id).Scan(&name, &project, &projectID, &date) != nil {
		return
	}
	data := map[string]any{"id": id, "name": name, "project": project, "projectId": projectID, "actor": actor}
	if date != nil {
		data["releaseDate"] = date.Format("2006-01-02")
	}
	m.Event(ctx, "work.version."+event, "work_project", projectID, data)
}

func (m *Module) issueEvent(ctx context.Context, issueID, actor string) (map[string]any, string, bool) {
	var projectID string
	var key, summary, status, category, priority, assignee, assigneeID, reporter, reporterID, parent, project, typ string
	var due *time.Time
	var labels, components []string
	if m.DB.QueryRow(ctx, `SELECT i.project_id::text,i.key,i.summary,s.name,s.category,i.priority,i.assignee_name,i.assignee_id,i.reporter_name,i.reporter_id,COALESCE(i.parent_id::text,''),p.key,t.name,i.due_date,i.labels,
 ARRAY(SELECT c.name FROM work_components c WHERE c.tenant_id=i.tenant_id AND c.id=ANY(i.component_ids) ORDER BY c.name) FROM work_issues i
 JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id
 JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`, tenantOf(ctx), issueID).
		Scan(&projectID, &key, &summary, &status, &category, &priority, &assignee, &assigneeID, &reporter, &reporterID, &parent, &project, &typ, &due, &labels, &components) != nil {
		return nil, "", false
	}
	data := map[string]any{"id": issueID, "key": key, "summary": summary, "status": status, "statusCategory": category, "priority": priority,
		"assignee": assignee, "assigneeId": assigneeID, "reporter": reporter, "reporterId": reporterID, "parentId": parent, "project": project, "type": typ, "actor": actor, "link": "#work/" + key, "labels": labels, "components": components}
	if due != nil {
		data["dueDate"] = due.Format("2006-01-02")
	}
	return data, projectID, true
}

func (m *Module) emitSprint(ctx context.Context, sprintID, event string) {
	if m.Event == nil {
		return
	}
	var name, project, projectID string
	if m.DB.QueryRow(ctx, `SELECT s.name,p.key,p.id::text FROM work_sprints s JOIN work_boards b ON b.id=s.board_id AND b.tenant_id=s.tenant_id
 JOIN work_projects p ON p.id=b.project_id AND p.tenant_id=b.tenant_id WHERE s.tenant_id=$1 AND s.id::text=$2`, tenantOf(ctx), sprintID).Scan(&name, &project, &projectID) != nil {
		return
	}
	// The Flow's owner must be able to browse the sprint's project.
	m.Event(ctx, "work.sprint."+event, "work_project", projectID, map[string]any{"id": sprintID, "name": name, "project": project, "projectId": projectID})
}

// SweepDue fires work.issue.sla_breached once for each open issue whose
// due date has passed, in every tenant, at most 200 a pass.
func (m *Module) SweepDue(ctx context.Context) {
	// Signed webhook deliveries are remembered for their window only.
	_, _ = m.DB.Exec(ctx, `DELETE FROM work_hook_seen WHERE seen_at<now()-interval '15 minutes'`)
	rows, err := m.DB.Query(ctx, `UPDATE work_issues i SET due_breached_at=now() WHERE i.id IN (
 SELECT x.id FROM work_issues x JOIN work_statuses s ON s.id=x.status_id AND s.tenant_id=x.tenant_id
 WHERE x.due_breached_at IS NULL AND x.deleted_at IS NULL AND s.category<>'done' AND x.due_date < (now() AT TIME ZONE 'UTC')::date LIMIT 200)
 RETURNING i.tenant_id,i.id::text`)
	if err != nil {
		slog.Warn("work: reading overdue issues failed", "error", err)
		return
	}
	type due struct {
		t  int64
		id string
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.t, &d.id) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		m.emitIssue(tenant.With(ctx, tenant.ID(d.t)), d.id, "sla_breached", "")
	}
}

// CanBrowse says whether a person, as this tenant knows them, may browse
// an issue: the check Flows make before an issue event starts a Flow.
func (m *Module) CanBrowse(ctx context.Context, userID, issueID string) bool {
	u, ok := m.principal(ctx, userID)
	if !ok {
		return false
	}
	_, _, _, err := m.issue(ctx, m.viewerOf(ctx, u), issueID)
	return err == nil
}

// CanBrowseProject says whether a person, as this tenant knows them, may
// browse a project: the check Flows make before a sprint event starts a
// Flow.
func (m *Module) CanBrowseProject(ctx context.Context, userID, projectID string) bool {
	u, ok := m.principal(ctx, userID)
	if !ok {
		return false
	}
	_, _, err := m.project(ctx, m.viewerOf(ctx, u), projectID)
	return err == nil
}

// ButtonEvent starts the rules people run from an issue.
const ButtonEvent = "work.issue.button"

// IssueButton is an automation rule an issue offers as a button.
type IssueButton struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// buttonsOf reads an issue for someone who may edit it, with the rules it
// offers. A rule runs as whoever saved it, so editing is asked for first.
func (m *Module) buttonsOf(r *http.Request) (issueRef, map[string]any, []IssueButton, error) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		return x, nil, nil, err
	}
	if !can["edit"] || writable(x, p) != nil || m.Buttons == nil {
		return x, nil, []IssueButton{}, nil
	}
	data, _, ok := m.issueEvent(ctx, x.id, v.Name)
	if !ok {
		return x, nil, nil, errNotFound
	}
	list, err := m.Buttons(ctx, data)
	return x, data, list, err
}

func (m *Module) issueButtons(w http.ResponseWriter, r *http.Request) {
	_, _, list, err := m.buttonsOf(r)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) pressButton(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, data, list, err := m.buttonsOf(r)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	id := r.PathValue("id")
	i := slices.IndexFunc(list, func(b IssueButton) bool { return b.ID == id })
	if i < 0 {
		platform.Error(w, 404, "This issue has no such button")
		return
	}
	if m.Press == nil || !m.Press(ctx, id, x.id, data) {
		platform.Error(w, 409, "The rule did not start; an administrator sees why under Flows")
		return
	}
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return platform.AuditTx(ctx, tx, r, "work.issue.button", x.key, "success", nil, map[string]string{"rule": list[i].Name, "flow": id})
	})
	platform.JSON(w, 202, list[i])
}
