package work

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func TestSimulateAndMarkdown(t *testing.T) {
	def := Definition{Initial: "a", Statuses: []string{"a", "b", "c"}, Transitions: []Transition{
		{ID: "go-1", Name: "Go", From: []string{"a"}, To: "b", Validators: []Step{{Type: "required", Fields: []string{"assignee"}}}},
		{ID: "end-2", Name: "End | now", Global: true, To: "c", Approval: &TransitionApproval{Roles: []string{"admin"}},
			Actions: []Step{{Type: "webhook", URL: "https://hooks.example.com/secret-token"}}},
	}}
	steps := Simulate(def, []string{"a", "b", "c", "a"})
	if !steps[0].OK || steps[0].Transition != "Go" || !steps[1].OK || steps[2].OK {
		t.Fatalf("simulate %+v", steps)
	}
	md := Markdown("Release", "", def, []Status{{ID: "a", Name: "Open", Category: "todo"}, {ID: "b", Name: "Doing", Category: "in_progress"}, {ID: "c", Name: "Done", Category: "done"}})
	if strings.Contains(md, "secret-token") || !strings.Contains(md, "hooks.example.com") || !strings.Contains(md, `End \| now`) {
		t.Fatalf("markdown:\n%s", md)
	}
}

func TestWorkflows(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	var opened []approvals.Request
	h.m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		opened = append(opened, q)
		return approvals.Approval{ID: platform.ID(), RunID: q.RunID, Key: q.Key}, nil
	}
	// The built-in workflows exist; others see their names, not their rules.
	all := decode[[]Workflow](t, h.call(admin, "GET", "/api/work/workflows", nil, 200))
	byKey := map[string]Workflow{}
	for _, w := range all {
		byKey[w.Builtin] = w
	}
	for _, k := range []string{"simple", "scrum", "kanban", "bug-triage", "incident", "change", "service-request"} {
		if byKey[k].Published != 1 || len(byKey[k].Definition.Transitions) == 0 {
			t.Fatalf("built-in %s: %+v", k, byKey[k])
		}
	}
	for _, w := range decode[[]Workflow](t, h.call(op, "GET", "/api/work/workflows", nil, 200)) {
		if len(w.Definition.Transitions) != 0 {
			t.Fatal("an operator reads a workflow's rules")
		}
	}
	h.call(op, "GET", "/api/work/workflows/"+byKey["change"].ID, nil, 403)
	h.call(op, "POST", "/api/work/workflows", WorkflowInput{Name: "Mine"}, 403)

	statuses := decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200))
	st := map[string]string{}
	for _, s := range statuses {
		st[s.Name] = s.ID
	}
	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	ty := map[string]string{}
	for _, x := range types {
		ty[x.Name] = x.ID
	}

	// A software project follows Scrum; issues start in its first status.
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment"}},
	}}, 200)
	if pw := decode[ProjectWorkflows](t, h.call(op, "GET", "/api/work/projects/OPS/workflows", nil, 200)); pw.Default != byKey["scrum"].ID {
		t.Fatalf("project workflows %+v", pw)
	}
	task := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "Rotate logs"}, 201))
	if task.StatusName != "To Do" {
		t.Fatalf("starts in %s", task.StatusName)
	}

	// A workflow of our own: work starts, then ships only when assigned,
	// by the assignee, raising the priority and commenting.
	gate := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Gate", CopyFrom: byKey["simple"].ID}, 201))
	draft := *gate.Draft
	draft.Transitions = []Transition{
		{Name: "Start", From: []string{st["To Do"]}, To: st["In Progress"]},
		{Name: "Ship", From: []string{st["In Progress"]}, To: st["Done"],
			Conditions: []Step{{Type: "who", Roles: []string{"assignee"}}},
			Validators: []Step{{Type: "required", Fields: []string{"assignee"}}},
			Actions:    []Step{{Type: "set_field", Field: "priority", Value: "high"}, {Type: "comment", Text: "Shipped"}}},
		{Name: "Release", From: []string{st["Done"]}, To: st["To Do"], Approval: &TransitionApproval{}},
	}
	h.call(admin, "PUT", "/api/work/workflows/"+gate.ID+"/draft", DraftInput{Definition: Definition{Statuses: draft.Statuses, Transitions: []Transition{{Name: "Bad", To: "nope"}}}, Version: gate.Version}, 400)
	gate = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+gate.ID+"/draft", DraftInput{Definition: draft, Version: gate.Version}, 200))
	gate = decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows/"+gate.ID+"/publish", PublishInput{Version: gate.Version, Note: "First"}, 200))
	if gate.Published != 1 || gate.Draft != nil {
		t.Fatalf("published %+v", gate)
	}
	h.call(op, "PUT", "/api/work/projects/OPS/workflows", ProjectWorkflows{Default: gate.ID}, 403)
	h.call(admin, "PUT", "/api/work/projects/OPS/workflows", ProjectWorkflows{Default: gate.ID}, 200)

	names := func(p person, key string) []string {
		out := []string{}
		for _, a := range decode[Transitions](t, h.call(p, "GET", "/api/work/issues/"+key+"/transitions", nil, 200)).Transitions {
			out = append(out, a.Name)
		}
		return out
	}
	if got := names(op, task.Key); strings.Join(got, ",") != "Start" {
		t.Fatalf("from To Do: %v", got)
	}
	h.call(op, "POST", "/api/work/issues/"+task.Key+"/transition", TransitionInput{Transition: "ship-2"}, 409)
	h.call(op, "POST", "/api/work/issues/"+task.Key+"/transition", TransitionInput{Transition: "start-1"}, 200)
	if got := names(op, task.Key); len(got) != 0 {
		t.Fatalf("unassigned, otto may ship: %v", got)
	}
	cur := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+task.Key, nil, 200))
	h.call(op, "PUT", "/api/work/issues/"+task.Key, map[string]any{"revision": cur.Revision, "assigneeId": op.id}, 200)
	shipped := decode[Issue](t, h.call(op, "POST", "/api/work/issues/"+task.Key+"/transition", TransitionInput{Transition: "ship-2"}, 200))
	if shipped.StatusName != "Done" || shipped.Resolution != "done" || shipped.Priority != "high" {
		t.Fatalf("shipped %+v", shipped)
	}
	if c := decode[[]Comment](t, h.call(op, "GET", "/api/work/issues/"+task.Key+"/comments", nil, 200)); len(c) != 1 || c[0].Body != "Shipped" {
		t.Fatalf("comments %+v", c)
	}

	// An approval holds the transition; approving makes it happen as the
	// person who asked.
	p := decode[Pending](t, h.call(op, "POST", "/api/work/issues/"+task.Key+"/transition", TransitionInput{Transition: "release-3"}, 202))
	if len(opened) != 1 || opened[0].Kind != ApprovalKind || !opened[0].DisallowSelf ||
		strings.Contains(opened[0].Title+opened[0].Description, task.Key) || strings.Contains(opened[0].Description, "Rotate logs") {
		t.Fatalf("approval %+v", opened)
	}
	h.call(op, "POST", "/api/work/issues/"+task.Key+"/transition", TransitionInput{Transition: "release-3"}, 409)
	ctx := tenant.With(context.Background(), tenant.Platform)
	var approvalID string
	if err := h.m.DB.QueryRow(ctx, `SELECT approval_id FROM work_pending_transitions WHERE id::text=$1`, p.ID).Scan(&approvalID); err != nil {
		t.Fatal(err)
	}
	a := approvals.Approval{ID: approvalID, Kind: ApprovalKind, Key: "change", RunID: p.ID, State: "approved", Responder: "ada"}
	if ok, _ := h.m.PermitApproval(ctx, a, platform.User{ID: platform.ID(), Username: "nobody", Role: "operator"}); ok {
		t.Fatal("someone who may not browse the project may approve")
	}
	h.m.ApprovalResolved(ctx, a)
	if back := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+task.Key, nil, 200)); back.StatusName != "To Do" || back.Resolution != "" {
		t.Fatalf("after approval %+v", back)
	}

	// Publishing a version without To Do moves its issues where mapped.
	gate = decode[Workflow](t, h.call(admin, "GET", "/api/work/workflows/"+gate.ID, nil, 200))
	d2 := gate.Definition
	d2.Statuses, d2.Initial = []string{st["In Progress"], st["Done"]}, st["In Progress"]
	d2.Transitions = []Transition{{Name: "Finish", Global: true, To: st["Done"]}}
	gate = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+gate.ID+"/draft", DraftInput{Definition: d2, Version: gate.Version}, 200))
	h.call(admin, "POST", "/api/work/workflows/"+gate.ID+"/publish", PublishInput{Version: gate.Version, StatusMap: map[string]string{st["To Do"]: st["Done"]}}, 200)
	if moved := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+task.Key, nil, 200)); moved.StatusName != "Done" {
		t.Fatalf("after publishing: %s", moved.StatusName)
	}
	// A project using a workflow keeps it from being archived.
	h.call(admin, "PUT", "/api/work/workflows/"+gate.ID, WorkflowInput{Name: "Gate", Archived: true, Version: gate.Version + 1}, 409)
	rec := h.resp(admin, "GET", "/api/work/workflows/"+gate.ID+"/export", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "# Workflow: Gate") {
		t.Fatalf("export %d %s", rec.Code, rec.Body.String())
	}
}
