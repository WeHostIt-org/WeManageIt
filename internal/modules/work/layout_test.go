package work

import (
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

func TestProjectLayout(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	viewer := h.person("vera", "viewer", "")
	outsider := h.person("oscar", "operator", "")
	other := h.person("tina", "admin", "2")

	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	task := ""
	for _, ty := range types {
		if ty.Name == "Task" {
			task = ty.ID
		}
	}
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", map[string]any{"key": "OPS", "name": "Operations", "template": "software"}, 201))
	desk := decode[Project](t, h.call(admin, "POST", "/api/work/projects", map[string]any{"key": "HELP", "name": "Service Desk", "template": "servicedesk"}, 201))
	if p.Desk || !desk.Desk {
		t.Fatalf("desk flags: %v %v", p.Desk, desk.Desk)
	}
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "user", PrincipalID: viewer.id, Permissions: []string{"browse"}}}}, 200)

	issue := func(body map[string]any) Issue {
		body["projectId"], body["typeId"] = p.ID, task
		return decode[Issue](t, h.call(admin, "POST", "/api/work/issues", body, 201))
	}
	first := issue(map[string]any{"summary": "Replace the switch", "priority": "high", "dueDate": "2020-01-02", "assigneeId": admin.id})
	second := issue(map[string]any{"summary": "Renew the certificate"})
	third := issue(map[string]any{"summary": "In the trash"})
	h.call(admin, "DELETE", "/api/work/issues/"+third.Key, nil, 200)
	statuses := decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200))
	done := ""
	for _, s := range statuses {
		if s.Name == "Done" {
			done = s.ID
		}
	}
	h.call(admin, "POST", "/api/work/issues/"+second.Key+"/transition", map[string]any{"statusId": done, "resolution": "done"}, 200)

	// The summary counts the project's own issues, without the trash.
	s := decode[ProjectOverview](t, h.call(viewer, "GET", "/api/work/projects/OPS/summary", nil, 200))
	if s.Open != 1 || s.Total != 2 || s.Done != 1 || s.Created != 2 || s.Overdue != 1 || s.Unassigned != 0 || s.Days != summaryPeriod {
		t.Fatalf("summary counts %+v", s)
	}
	if len(s.Priorities) != 1 || s.Priorities[0].ID != "high" || len(s.People) != 1 || s.People[0].Name != "ada" || len(s.Types) != 1 || len(s.Statuses) != 2 {
		t.Fatalf("summary parts %+v", s)
	}
	if len(s.Due) != 1 || s.Due[0].Key != first.Key || len(s.Activity) == 0 {
		t.Fatalf("summary lists %+v", s)
	}
	for _, a := range s.Activity {
		if a.Key == third.Key || a.Field == "link" {
			t.Fatalf("activity shows %+v", a)
		}
	}
	empty := decode[ProjectOverview](t, h.call(admin, "GET", "/api/work/projects/HELP/summary", nil, 200))
	if empty.Statuses == nil || empty.Due == nil || empty.Activity == nil {
		t.Fatal("an empty summary answers lists, not null")
	}

	// A star and a visit are the person's own.
	h.call(viewer, "POST", "/api/work/projects/OPS/star", nil, 204)
	h.call(viewer, "POST", "/api/work/projects/OPS/visit", nil, 204)
	mine := decode[[]Project](t, h.call(viewer, "GET", "/api/work/projects", nil, 200))
	if len(mine) != 1 || !mine[0].Starred || mine[0].ViewedAt == nil {
		t.Fatalf("viewer's projects %+v", mine)
	}
	if got := decode[Project](t, h.call(admin, "GET", "/api/work/projects/OPS", nil, 200)); got.Starred || got.ViewedAt != nil {
		t.Fatal("someone else's star shows")
	}
	h.call(viewer, "DELETE", "/api/work/projects/OPS/star", nil, 204)
	if got := decode[Project](t, h.call(viewer, "GET", "/api/work/projects/OPS", nil, 200)); got.Starred || got.ViewedAt == nil {
		t.Fatalf("after taking the star back %+v", got)
	}

	// An outsider and another tenant's administrator find no project, by
	// key or by ID, and leave no mark.
	for _, who := range []person{outsider, other} {
		for _, ref := range []string{"OPS", p.ID, platform.ID()} {
			h.call(who, "GET", "/api/work/projects/"+ref+"/summary", nil, 404)
			h.call(who, "POST", "/api/work/projects/"+ref+"/star", nil, 404)
			h.call(who, "DELETE", "/api/work/projects/"+ref+"/star", nil, 404)
			h.call(who, "POST", "/api/work/projects/"+ref+"/visit", nil, 404)
		}
	}
	var n int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_project_marks WHERE user_id=ANY($1)`, []string{outsider.id, other.id}).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d marks, %v", n, err)
	}
}

// TestBoardFollowsWorkflow: a card dropped where the workflow has no
// transition stays where it was, and the refusal says why.
func TestBoardFollowsWorkflow(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	viewer := h.person("vera", "viewer", "")
	st := map[string]string{}
	for _, s := range decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200)) {
		st[s.Name] = s.ID
	}
	task := ""
	for _, ty := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if ty.Name == "Task" {
			task = ty.ID
		}
	}
	simple := ""
	for _, w := range decode[[]Workflow](t, h.call(admin, "GET", "/api/work/workflows", nil, 200)) {
		if w.Name == "Simple" {
			simple = w.ID
		}
	}
	gate := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Gate", CopyFrom: simple}, 201))
	draft := *gate.Draft
	draft.Transitions = []Transition{
		{Name: "Start", From: []string{st["To Do"]}, To: st["In Progress"]},
		{Name: "Ship", From: []string{st["In Progress"]}, To: st["Done"]},
	}
	gate = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+gate.ID+"/draft", DraftInput{Definition: draft, Version: gate.Version}, 200))
	h.call(admin, "POST", "/api/work/workflows/"+gate.ID+"/publish", PublishInput{Version: gate.Version}, 200)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "kanban"}, 201)
	h.call(admin, "PUT", "/api/work/projects/OPS/workflows", ProjectWorkflows{Default: gate.ID}, 200)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "user", PrincipalID: viewer.id, Permissions: []string{"browse"}}}}, 200)
	is := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: task, Summary: "Rotate logs"}, 201))
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Flow", Kind: "kanban"}, 201))
	column := func(status string) int {
		for i, c := range board.Config.Columns {
			if slices.Contains(c.StatusIDs, st[status]) {
				return i
			}
		}
		t.Fatalf("no column holds %s: %+v", status, board.Config.Columns)
		return 0
	}
	move := "/api/work/boards/" + board.ID + "/move"
	status := func() string {
		return decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+is.Key, nil, 200)).StatusName
	}
	refused := h.call(admin, "POST", move, MoveInput{Issue: is.Key, Column: column("Done"), Revision: is.Revision}, 409)
	if !strings.Contains(string(refused), "No transition you may use") {
		t.Fatalf("refusal %s", refused)
	}
	if s := status(); s != "To Do" {
		t.Fatalf("a refused card is in %s", s)
	}
	h.call(viewer, "POST", move, MoveInput{Issue: is.Key, Column: column("In Progress"), Revision: is.Revision}, 403)
	h.call(admin, "POST", move, MoveInput{Issue: is.Key, Column: column("In Progress"), Revision: is.Revision}, 204)
	if s := status(); s != "In Progress" {
		t.Fatalf("moved to %s", s)
	}
}
