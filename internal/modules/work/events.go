package work

// Events for Flows (WK5): issue and sprint changes start Flows with
// WeManageIt Event triggers, after they commit. An event carries what an
// issue is (key, summary, status, priority, assignee, project), never
// comment or description text; the Flow's owner must be able to browse
// the issue for it to start.

import (
	"context"
	"log/slog"
	"time"

	"wemanageit/internal/platform/tenant"
)

// emitIssue tells Flows and the project's outbound webhooks of an issue
// event.
func (m *Module) emitIssue(ctx context.Context, issueID, event, actor string) {
	data, projectID, ok := m.issueEvent(ctx, issueID, actor)
	if !ok {
		return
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

func (m *Module) issueEvent(ctx context.Context, issueID, actor string) (map[string]any, string, bool) {
	var projectID string
	var key, summary, status, category, priority, assignee, project, typ string
	var due *time.Time
	var labels, components []string
	if m.DB.QueryRow(ctx, `SELECT i.project_id::text,i.key,i.summary,s.name,s.category,i.priority,i.assignee_name,p.key,t.name,i.due_date,i.labels,
 ARRAY(SELECT c.name FROM work_components c WHERE c.tenant_id=i.tenant_id AND c.id=ANY(i.component_ids) ORDER BY c.name) FROM work_issues i
 JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id
 JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`, tenantOf(ctx), issueID).
		Scan(&projectID, &key, &summary, &status, &category, &priority, &assignee, &project, &typ, &due, &labels, &components) != nil {
		return nil, "", false
	}
	data := map[string]any{"id": issueID, "key": key, "summary": summary, "status": status, "statusCategory": category, "priority": priority,
		"assignee": assignee, "project": project, "type": typ, "actor": actor, "link": "#work/" + key, "labels": labels, "components": components}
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
