package work

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestPendingRules covers the WK2 review's rules that need no database.
func TestPendingRules(t *testing.T) {
	// From a status the workflow lacks, only its first status is reachable.
	def := Definition{Initial: "a", Statuses: []string{"a", "b"}}
	if leaves(Transition{To: "b", Global: true}, def, "x") || !leaves(Transition{To: "a"}, def, "x") {
		t.Fatal("a foreign status skips the workflow's first status")
	}
	// A field the person may not see is never named.
	fields := []Field{{ID: "f1", Name: "Cost Centre", ViewAccess: "administer"}, {ID: "f2", Name: "Team"}}
	got := shownMissing([]string{"assignee", "cf:f1", "cf:f2", "cf:gone"}, fields, Can{"edit": true})
	if strings.Join(got, ",") != "assignee,unavailable,cf:f2" {
		t.Fatalf("missing %v", got)
	}
	if text := missingText([]string{"cf:f1", "cf:f2"}, fields, Can{}); strings.Contains(text, "Cost") || strings.Contains(text, "f1") || !strings.Contains(text, "Team") {
		t.Fatalf("message %q", text)
	}
	if text := missingText([]string{"cf:f1"}, fields, Can{"administer": true}); text != "Cost Centre" {
		t.Fatalf("administrator message %q", text)
	}
	// A changed transition no longer matches what was approved.
	a := Transition{ID: "go-1", Name: "Go", To: "b", From: []string{"a"}}
	b := a
	b.Validators = []Step{{Type: "required", Fields: []string{"assignee"}}}
	if transitionHash(a) == transitionHash(b) || transitionHash(a) != transitionHash(a) {
		t.Fatal("transition hash")
	}
}

// TestPendingChanges covers the WK2 review's findings about waiting
// changes, approvals, actions and moving issues.
func TestPendingChanges(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	stranger := h.person("sam", "operator", "")
	outsider := h.person("tia", "operator", "2")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	flowID := platform.ID()

	// Flows: only ada may read and run the Flow.
	var mu sync.Mutex
	var runs []string
	h.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ada := platform.CurrentUser(r).Username == "ada"
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/flows/"+flowID && ada:
			w.Write([]byte(`{"version":1}`))
		case r.Method == "POST" && r.URL.Path == "/api/changes/check":
			w.Write([]byte(`{"outcome":"allow"}`))
		case r.Method == "POST" && r.URL.Path == "/api/flows/"+flowID+"/run" && ada:
			mu.Lock()
			runs = append(runs, platform.CurrentUser(r).Username)
			mu.Unlock()
			w.WriteHeader(202)
		case r.Method == "POST":
			w.WriteHeader(403)
		default:
			w.WriteHeader(404)
		}
	})
	var opened []approvals.Request
	states := map[string]string{}
	h.m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		mu.Lock()
		defer mu.Unlock()
		opened = append(opened, q)
		id := platform.ID()
		states[id] = "waiting"
		return approvals.Approval{ID: id, Kind: q.Kind, RunID: q.RunID, Key: q.Key}, nil
	}
	h.m.CloseApproval = func(context.Context, string, string) {}
	h.m.ApprovalByID = func(_ context.Context, id string) (approvals.Approval, error) {
		mu.Lock()
		defer mu.Unlock()
		s, ok := states[id]
		if !ok {
			return approvals.Approval{}, errors.New("gone")
		}
		return approvals.Approval{ID: id, Kind: ApprovalKind, State: s}, nil
	}

	st := map[string]string{}
	for _, s := range decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200)) {
		st[s.Name] = s.ID
	}
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	byKey := map[string]Workflow{}
	for _, w := range decode[[]Workflow](t, h.call(admin, "GET", "/api/work/workflows", nil, 200)) {
		byKey[w.Builtin] = w
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment"}},
	}}, 200)
	wf := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Bound", CopyFrom: byKey["simple"].ID}, 201))
	draft := *wf.Draft
	draft.Transitions = []Transition{
		{Name: "Start", From: []string{st["To Do"]}, To: st["In Progress"], Actions: []Step{{Type: "flow", FlowID: flowID}}},
		{Name: "Release", From: []string{st["In Progress"]}, To: st["To Do"], Approval: &TransitionApproval{}},
		{Name: "Close", From: []string{st["In Progress"]}, To: st["Done"], Approval: &TransitionApproval{}, Validators: []Step{{Type: "children", Category: "done"}}},
	}
	wf = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: draft, Version: wf.Version}, 200))
	wf = decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/workflows", ProjectWorkflows{Default: wf.ID}, 200)
	issue := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "Bound change"}, 201))
	path := "/api/work/issues/" + issue.Key

	state := func(id string) (string, string) {
		var s, msg string
		if err := h.m.DB.QueryRow(ctxP, `SELECT state,message FROM work_pending_transitions WHERE id::text=$1`, id).Scan(&s, &msg); err != nil {
			t.Fatal(err)
		}
		return s, msg
	}
	approvalOf := func(p Pending) approvals.Approval {
		return approvals.Approval{ID: p.ApprovalID, Kind: ApprovalKind, RunID: p.ID, Key: "change", State: "approved", Responder: "ada"}
	}
	status := func() string { return decode[Issue](t, h.call(op, "GET", path, nil, 200)).StatusName }
	start := func() { h.call(op, "POST", path+"/transition", TransitionInput{Transition: "start-1"}, 200) }
	request := func() Pending {
		return decode[Pending](t, h.call(op, "POST", path+"/transition", TransitionInput{Transition: "release-2"}, 202))
	}

	// 11. A Flow action waits in the queue: the transition does not run it.
	start()
	if len(runs) != 0 {
		t.Fatal("the transition waited for its Flow")
	}
	// 5. Otto may not run the Flow himself, so it is skipped with a note.
	if n := h.m.RunActions(ctxP); n != 1 || len(runs) != 0 {
		t.Fatalf("ran %d, runs %v", n, runs)
	}
	var actState, actMsg string
	if err := h.m.DB.QueryRow(ctxP, `SELECT state,message FROM work_actions ORDER BY id DESC LIMIT 1`).Scan(&actState, &actMsg); err != nil || actState != "skipped" || !strings.Contains(actMsg, "may not run it") {
		t.Fatalf("action %s %q %v", actState, actMsg, err)
	}
	// A Flow that led to the change, or too many, are not started.
	if s, _ := h.m.runAction(ctxP, admin.id, "flow", Step{FlowID: flowID}, nil, []string{flowID}); s != "skipped" {
		t.Fatal("a Flow starts itself again")
	}
	if s, _ := h.m.runAction(ctxP, admin.id, "flow", Step{FlowID: flowID}, nil, []string{"a", "b", "c"}); s != "skipped" {
		t.Fatal("a long chain of Flows goes on")
	}
	if s, _ := h.m.runAction(ctxP, admin.id, "flow", Step{FlowID: flowID}, nil, nil); s != "done" || len(runs) != 1 {
		t.Fatalf("ada's Flow: %s %v", s, runs)
	}
	// A tenant runs at most actionsPerMinute actions a minute.
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_actions(tenant_id,issue_id,actor_id,kind,step,event,state,done_at)
 SELECT 1,$1,$2,'webhook','{}','{}','done',now() FROM generate_series(1,$3)`, issue.ID, admin.id, actionsPerMinute); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_actions(tenant_id,issue_id,actor_id,kind,step,event) VALUES(1,$1,$2,'flow','{}','{}')`, issue.ID, admin.id); err != nil {
		t.Fatal(err)
	}
	if n := h.m.RunActions(ctxP); n != 0 {
		t.Fatalf("over the limit, %d ran", n)
	}
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_actions SET state='done' WHERE state='queued'`); err != nil {
		t.Fatal(err)
	}

	// 1, 4, 10. The approval names no issue and is keyed by the change; a
	// change to the issue while it waits fails it with a fixed note.
	p := request()
	if q := opened[len(opened)-1]; q.RunID != p.ID || q.SourceID != "" || q.SourceName != "" || strings.Contains(q.Title+q.Description, issue.Key) {
		t.Fatalf("approval %+v", q)
	}
	cur := decode[Issue](t, h.call(op, "GET", path, nil, 200))
	h.call(op, "PUT", path, map[string]any{"revision": cur.Revision, "summary": "Bound change, edited"}, 200)
	h.m.ApprovalResolved(ctxP, approvalOf(p))
	if s, msg := state(p.ID); s != "failed" || msg != "The issue or its workflow changed while it waited; ask again" || status() != "In Progress" {
		t.Fatalf("after an edit: %s %q %s", s, msg, status())
	}
	// 4. Only people who may browse the issue, in its tenant, see it.
	a := approvalOf(p)
	if !h.m.ApprovalHidden(ctxP, a, platform.User{ID: stranger.id, Role: "operator"}) || h.m.ApprovalHidden(ctxP, a, platform.User{ID: op.id, Role: "operator"}) {
		t.Fatal("approval visibility")
	}
	if !h.m.ApprovalHidden(tenant.With(context.Background(), 2), a, platform.User{ID: admin.id, Role: "admin"}) {
		t.Fatal("another tenant sees the approval")
	}
	// 9. Someone of another tenant neither sees nor answers it.
	if !h.m.ApprovalHidden(ctxP, a, platform.User{ID: outsider.id, Role: "operator"}) {
		t.Fatal("a tenant member sees a platform approval")
	}
	if ok, _ := h.m.PermitApproval(ctxP, a, platform.User{ID: outsider.id, Role: "admin"}); ok {
		t.Fatal("a tenant member may approve")
	}

	// 8. One change waits per issue, and only one answer applies it.
	p = request()
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_pending_transitions(tenant_id,id,issue_id,workflow_id,transition,from_status,to_status) VALUES(1,$1,$2,$3,'release-2',$4,$5)`,
		platform.ID(), issue.ID, wf.ID, st["In Progress"], st["To Do"]); !isUnique(err) {
		t.Fatalf("a second waiting change: %v", err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); h.m.ApprovalResolved(ctxP, approvalOf(p)) }()
	}
	wg.Wait()
	var moves int
	if err := h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_history WHERE issue_id::text=$1 AND field='status' AND to_value='To Do'`, issue.ID).Scan(&moves); err != nil || moves != 1 {
		t.Fatalf("applied %d times: %v", moves, err)
	}
	if s, _ := state(p.ID); s != "applied" || status() != "To Do" {
		t.Fatalf("approved: %s %s", s, status())
	}

	// 3. An expired approval closes its change when read; a cancelled one
	// when swept; an approved one the sweeper applies.
	start()
	p = request()
	states[p.ApprovalID] = "expired"
	if tr := decode[Transitions](t, h.call(op, "GET", path+"/transitions", nil, 200)); len(tr.Pending) != 0 {
		t.Fatalf("an expired change waits: %+v", tr.Pending)
	}
	if s, _ := state(p.ID); s != "expired" {
		t.Fatalf("expired: %s", s)
	}
	p = request()
	states[p.ApprovalID] = "cancelled"
	h.m.Sweep(ctxP)
	if s, _ := state(p.ID); s != "cancelled" {
		t.Fatalf("cancelled: %s", s)
	}
	p = request()
	states[p.ApprovalID] = "approved"
	h.m.Sweep(ctxP)
	if s, _ := state(p.ID); s != "applied" || status() != "To Do" {
		t.Fatalf("swept approval: %s %s", s, status())
	}

	// 9. The requester is rebuilt as they are now: disabled, nothing happens.
	start()
	p = request()
	h.m.DB.Exec(ctxP, `UPDATE users SET status='disabled' WHERE id=$1`, op.id)
	h.m.ApprovalResolved(ctxP, approvalOf(p))
	h.m.DB.Exec(ctxP, `UPDATE users SET status='active' WHERE id=$1`, op.id)
	if s, msg := state(p.ID); s != "failed" || msg != "The person who asked may no longer act here" {
		t.Fatalf("disabled requester: %s %q", s, msg)
	}

	// 14. Child issues are checked when the approval is asked for.
	child := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Sub-task"], Summary: "Child", ParentID: issue.Key}, 201))
	h.call(op, "POST", path+"/transition", TransitionInput{Transition: "close-3"}, 409)

	// 2. A type on another workflow needs project administration, and
	// waits for no approval.
	h.call(admin, "PUT", "/api/work/projects/OPS/workflows", ProjectWorkflows{Default: wf.ID, Types: []WorkflowAssignment{{TypeID: ty["Bug"], WorkflowID: byKey["simple"].ID}}}, 200)
	cur = decode[Issue](t, h.call(op, "GET", path, nil, 200))
	h.call(op, "PUT", path, map[string]any{"revision": cur.Revision, "typeId": ty["Bug"]}, 403)
	p = request()
	h.call(admin, "PUT", path, map[string]any{"revision": cur.Revision, "typeId": ty["Bug"]}, 409)
	h.call(op, "POST", "/api/work/pending/"+p.ID+"/cancel", nil, 204)
	h.call(admin, "PUT", path, map[string]any{"revision": cur.Revision, "typeId": ty["Bug"]}, 200)

	// 7. A transition that changed after it was read is refused under the
	// lock.
	x, pr, can, err := h.m.issue(ctxP, Viewer{UserID: op.id, Name: "otto", Role: "operator", Groups: map[string]bool{}}, child.Key)
	if err != nil {
		t.Fatal(err)
	}
	stale := Transition{ID: "start-1", Name: "Start (old)", From: []string{st["To Do"]}, To: st["In Progress"]}
	r := httptest.NewRequest("POST", "/", nil).WithContext(platform.WithUser(ctxP, platform.User{ID: op.id, Username: "otto", Role: "operator"}))
	var he httpError
	if _, err := h.m.apply(r.Context(), r, Viewer{UserID: op.id, Name: "otto"}, can, x, pr, stale, TransitionInput{}, nil, "", nil); !errors.As(err, &he) || he.status != 409 {
		t.Fatalf("stale transition: %v", err)
	}

	// 12. A template takes its built-in workflow only when not archived.
	kanban := decode[Workflow](t, h.call(admin, "GET", "/api/work/workflows/"+byKey["kanban"].ID, nil, 200))
	h.call(admin, "PUT", "/api/work/workflows/"+kanban.ID, WorkflowInput{Name: kanban.Name, Description: kanban.Description, Archived: true, Version: kanban.Version}, 200)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "KAN", Name: "Board", Template: "kanban"}, 201)
	if pw := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/KAN/workflows", nil, 200)); pw.Default == kanban.ID {
		t.Fatal("a new project takes an archived workflow")
	}

	// 13. Publishing refuses to move more than maxMoves issues at once.
	h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "One"}, 201)
	h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "Two"}, 201)
	wf = decode[Workflow](t, h.call(admin, "GET", "/api/work/workflows/"+wf.ID, nil, 200))
	d2 := wf.Definition
	d2.Statuses, d2.Initial = []string{st["In Progress"], st["Done"]}, st["In Progress"]
	d2.Transitions = []Transition{{Name: "Finish", Global: true, To: st["Done"]}}
	wf = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: d2, Version: wf.Version}, 200))
	maxMoves = 1
	defer func() { maxMoves = 10000 }()
	h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 409)
	maxMoves = 10000
	h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 200)

	// 7. Seeding moves issues out of statuses their workflow lacks, with
	// history.
	tx, err := h.m.DB.Begin(ctxP)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctxP)
	parked := platform.ID()
	for _, sql := range []string{
		`INSERT INTO work_statuses(tenant_id,id,name,category,position) VALUES(1,'` + parked + `','Parked','todo',99)`,
		`DELETE FROM work_actions`, `DELETE FROM work_pending_transitions`, `DELETE FROM work_workflow_assignments`,
		`UPDATE work_issues SET workflow_id=NULL,status_id='` + parked + `'`, `DELETE FROM work_workflow_versions`, `DELETE FROM work_workflows`,
	} {
		if _, err := tx.Exec(ctxP, sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	if err := seedWorkflows(ctxP, tx, 1); err != nil {
		t.Fatal(err)
	}
	var left, noted int
	if err := tx.QueryRow(ctxP, `SELECT count(*) FROM work_issues WHERE status_id::text=$1`, parked).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d issues stay parked: %v", left, err)
	}
	if err := tx.QueryRow(ctxP, `SELECT count(*) FROM work_history WHERE field='status' AND from_value='Parked' AND actor_name='WeManageIt'`).Scan(&noted); err != nil || noted == 0 {
		t.Fatalf("no history of the move: %v", err)
	}
}
