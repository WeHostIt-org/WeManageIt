package work

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

// TestServiceManagement covers WMI-1878: every tenant gets the Problem and
// Change types, the Causes and Fixes link types and the Problem workflow
// once; incident projects give problems and changes their workflows; a
// change closes only after its post-implementation review, which people
// who may edit it record; open changes with a date are planned changes.
func TestServiceManagement(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	viewer := h.person("val", "operator", "")
	other := h.person("oz", "admin", "2")
	ctxP := tenant.With(context.Background(), tenant.Platform)

	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	links := map[string]bool{}
	for _, l := range decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200)) {
		links[l.Name+":"+l.Outward+":"+l.Inward] = true
	}
	byKey := map[string]Workflow{}
	for _, w := range decode[[]Workflow](t, h.call(admin, "GET", "/api/work/workflows", nil, 200)) {
		byKey[w.Builtin] = w
	}
	if ty["Problem"] == "" || ty["Change"] == "" || !links["Causes:causes:is caused by"] || !links["Fixes:fixes:is fixed by"] || byKey["problem"].Published != 1 {
		t.Fatalf("service management not seeded: %v %v", ty, links)
	}
	var seeded bool
	if err := h.m.DB.QueryRow(ctxP, `SELECT itsm_seeded FROM work_settings`).Scan(&seeded); err != nil || !seeded {
		t.Fatalf("seeded %v %v", seeded, err)
	}

	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "INC", Name: "Incidents", Template: "incident"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/INC/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/INC/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "transition"}},
		{PrincipalKind: "user", PrincipalID: viewer.id, Permissions: []string{"browse"}},
	}}, 200)
	problem := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Problem"], Summary: "Disk fills up"}, 201))
	change := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Change"], Summary: "Rotate logs daily"}, 201))
	if problem.StatusName != "Open" || change.StatusName != "Draft" {
		t.Fatalf("workflows by type: problem %q change %q", problem.StatusName, change.StatusName)
	}

	// Only change requests have a review.
	path := "/api/work/issues/" + change.Key
	if v := decode[ChangeReviewView](t, h.call(viewer, "GET", path+"/review", nil, 200)); !v.Change || v.Review != nil {
		t.Fatalf("change review %+v", v)
	}
	if v := decode[ChangeReviewView](t, h.call(op, "GET", "/api/work/issues/"+problem.Key+"/review", nil, 200)); v.Change {
		t.Fatal("a problem is a change")
	}
	h.call(op, "PUT", "/api/work/issues/"+problem.Key+"/review", ChangeReviewInput{Outcome: "successful"}, 409)
	h.call(other, "GET", path+"/review", nil, 404)

	// Closing from Verifying needs the review.
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues i SET status_id=(SELECT s.id FROM work_statuses s WHERE s.tenant_id=i.tenant_id AND s.name='Verifying') WHERE i.key=$1`, change.Key); err != nil {
		t.Fatal(err)
	}
	if b := h.call(op, "POST", path+"/transition", TransitionInput{Transition: "close-6"}, 409); !strings.Contains(string(b), "post-implementation review") {
		t.Fatalf("closed without a review: %s", b)
	}
	h.call(viewer, "PUT", path+"/review", ChangeReviewInput{Outcome: "successful"}, 403)
	h.call(op, "PUT", path+"/review", ChangeReviewInput{Outcome: "great"}, 400)
	h.call(op, "PUT", path+"/review", ChangeReviewInput{Outcome: "issues", Notes: "One node\x00 restarted"}, 400)
	v := decode[ChangeReviewView](t, h.call(op, "PUT", path+"/review", ChangeReviewInput{Outcome: "issues", Notes: "One node restarted late"}, 200))
	if v.Review == nil || v.Review.ReviewedBy != "otto" || v.Review.Outcome != "issues" {
		t.Fatalf("review %+v", v)
	}
	if got := decode[Issue](t, h.call(op, "POST", path+"/transition", TransitionInput{Transition: "close-6"}, 200)); got.StatusName != "Closed" {
		t.Fatalf("closed %+v", got.StatusName)
	}
	var history int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_history h JOIN work_issues i ON i.id=h.issue_id WHERE i.key=$1 AND h.field='review' AND h.to_value='Successful with Issues'`, change.Key).Scan(&history)
	if history != 1 {
		t.Fatal("the review is not in the history")
	}

	// A started change is closed without its review neither by Back Out
	// nor by Cancel; one not started yet is cancelled freely.
	started := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Change"], Summary: "Swap the load balancer"}, 201))
	draft := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Change"], Summary: "Never mind"}, 201))
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues i SET status_id=(SELECT s.id FROM work_statuses s WHERE s.tenant_id=i.tenant_id AND s.name='Implementing') WHERE i.key=$1`, started.Key); err != nil {
		t.Fatal(err)
	}
	sp := "/api/work/issues/" + started.Key
	h.call(op, "POST", sp+"/transition", TransitionInput{Transition: "cancel-7"}, 409)
	h.call(op, "POST", sp+"/transition", TransitionInput{Transition: "back-out-8"}, 409)
	if got := decode[Issue](t, h.call(op, "POST", "/api/work/issues/"+draft.Key+"/transition", TransitionInput{Transition: "cancel-7"}, 200)); got.StatusName != "Closed" {
		t.Fatalf("cancelled draft %q", got.StatusName)
	}
	// With Review by Someone Else, the assignee may not record it.
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_workflows SET definition=jsonb_set(definition,'{reviewBySomeoneElse}','true') WHERE builtin='change'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET assignee_id=$2 WHERE key=$1`, started.Key, op.id); err != nil {
		t.Fatal(err)
	}
	h.call(op, "PUT", sp+"/review", ChangeReviewInput{Outcome: "backed_out"}, 403)
	h.call(admin, "PUT", sp+"/review", ChangeReviewInput{Outcome: "backed_out"}, 200)
	if got := decode[Issue](t, h.call(op, "POST", sp+"/transition", TransitionInput{Transition: "back-out-8"}, 200)); got.StatusName != "Closed" {
		t.Fatalf("backed out %q", got.StatusName)
	}

	// Open changes with a date are planned changes; closed ones are not.
	next := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Change"], Summary: "Upgrade the database"}, 201))
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET start_date=current_date+1 WHERE key=ANY($1)`, []string{next.Key, change.Key}); err != nil {
		t.Fatal(err)
	}
	planned, err := h.m.PlannedChanges(ctxP, time.Now(), time.Now().AddDate(0, 0, 7))
	if err != nil || len(planned) != 1 || planned[0].Key != next.Key || planned[0].Summary != "Upgrade the database" {
		t.Fatalf("planned changes %+v %v", planned, err)
	}
	// One with a security level stays out of the calendar.
	level := decode[SecurityLevel](t, h.call(admin, "POST", "/api/work/projects/INC/security-levels", SecurityLevelInput{Name: "Few"}, 201))
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET security_id=$2::uuid WHERE key=$1`, next.Key, level.ID); err != nil {
		t.Fatal(err)
	}
	if planned, err = h.m.PlannedChanges(ctxP, time.Now(), time.Now().AddDate(0, 0, 7)); err != nil || len(planned) != 0 {
		t.Fatalf("planned changes with a level %+v %v", planned, err)
	}
}
