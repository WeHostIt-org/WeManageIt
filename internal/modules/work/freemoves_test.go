package work

import (
	"slices"
	"strings"
	"testing"
)

// TestMoveFreely: a project that turns its workflows' limits off moves cards
// to statuses no workflow has, past approvals and rules, and changes types at
// any level; another project on the same workflow keeps its rules, and turning
// it off brings them back.
func TestMoveFreely(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	member := h.person("omar", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "kanban"}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "TWO", Name: "Two", Template: "kanban"}, 201)
	for _, key := range []string{"ONE", "TWO"} {
		rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
		h.call(admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "everyone", Permissions: []string{"browse", "edit", "transition"}}}}, 200)
	}
	id := func(raw []byte) string { return decode[map[string]any](t, raw)["id"].(string) }
	// One status every project shares, on the board, and one of the project's own.
	parked := id(h.call(admin, "POST", "/api/work/statuses", StatusInput{Name: "Parked", Category: "todo"}, 201))
	one := decode[Project](t, h.call(admin, "GET", "/api/work/projects/ONE", nil, 200))
	tasting := id(h.call(admin, "POST", "/api/work/statuses", StatusInput{Name: "Tasting", Category: "in_progress", OwnerID: one.ID}, 201))
	unused := id(h.call(admin, "POST", "/api/work/statuses", StatusInput{Name: "Unused", Category: "todo"}, 201))
	board := func(key string) Board {
		b := decode[[]Board](t, h.call(admin, "GET", "/api/work/boards?project="+key, nil, 200))[0]
		b.Config.Columns = append(b.Config.Columns, BoardColumn{Name: "Parked", StatusIDs: []string{parked}})
		if key == "ONE" {
			b.Config.Columns = append(b.Config.Columns, BoardColumn{Name: "Tasting", StatusIDs: []string{tasting}})
		}
		return decode[Board](t, h.call(admin, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: b.Name, Config: &b.Config, Version: b.Version}, 200))
	}
	b1, b2 := board("ONE"), board("TWO")
	task, bug, epic := typeNamed(t, h, admin, "Task"), typeNamed(t, h, admin, "Bug"), typeNamed(t, h, admin, "Epic")
	issue := func(key, summary string) Issue {
		return decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: key, TypeID: task, Summary: summary}, 201))
	}
	x, y := issue("ONE", "Soup"), issue("TWO", "Bread")
	move := func(who person, b Board, key string, column, want int) string {
		return string(h.call(who, "POST", "/api/work/boards/"+b.ID+"/move", MoveInput{Issue: key, Column: column}, want))
	}
	last := len(b1.Config.Columns) - 1
	if msg := move(admin, b1, x.Key, last, 409); !strings.Contains(msg, "Move Freely") {
		t.Errorf("the refusal names the way out: %s", msg)
	}

	// Bugs follow a workflow with rules.
	flows := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/ONE/workflows", nil, 200))
	list := decode[[]Workflow](t, h.call(admin, "GET", "/api/work/workflows", nil, 200))
	named := func(n string) Workflow {
		return list[slices.IndexFunc(list, func(w Workflow) bool { return w.Name == n })]
	}
	change := named("Change")
	flows.Types = []WorkflowAssignment{{TypeID: bug, WorkflowID: change.ID}}
	on, off := true, false
	flows.Free = &on
	h.call(member, "PUT", "/api/work/projects/ONE/workflows", flows, 403)
	flows = decode[ProjectWorkflows](t, h.call(admin, "PUT", "/api/work/projects/ONE/workflows", flows, 200))
	if flows.Free == nil || !*flows.Free || len(flows.Types) != 1 {
		t.Fatalf("workflows: %+v", flows)
	}
	if !decode[Project](t, h.call(admin, "GET", "/api/work/projects/ONE", nil, 200)).FreeMoves {
		t.Error("the project says so")
	}
	// Left out, it stays.
	flows.Free = nil
	h.call(admin, "PUT", "/api/work/projects/ONE/workflows", flows, 200)

	status := func(key string) string {
		return decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+key, nil, 200)).StatusID
	}
	for column := last; column >= 0; column-- {
		move(member, b1, x.Key, column, 204)
		if got := status(x.Key); got != b1.Config.Columns[column].StatusIDs[0] {
			t.Errorf("column %d: status %s", column, got)
		}
	}
	move(admin, b2, y.Key, len(b2.Config.Columns)-1, 409)
	offered := decode[Transitions](t, h.call(admin, "GET", "/api/work/issues/"+x.Key+"/transitions", nil, 200)).Transitions
	to := func(id string) bool {
		return slices.ContainsFunc(offered, func(a AvailableTransition) bool { return a.ToID == id })
	}
	if !to(parked) || !to(tasting) || to(unused) || to(status(x.Key)) {
		t.Errorf("offered: %+v", offered)
	}

	// A member changes the type to one with another workflow, past its approval,
	// and to another level.
	retype := func(key, typ string, want int) {
		is := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+key, nil, 200))
		h.call(member, "PUT", "/api/work/issues/"+key, map[string]any{"revision": is.Revision, "typeId": typ}, want)
	}
	move(member, b1, x.Key, last, 204)
	retype(x.Key, bug, 200)
	if status(x.Key) != tasting {
		t.Error("a new type keeps the status")
	}
	move(member, b1, x.Key, 0, 204)
	move(member, b1, x.Key, last, 204)
	retype(y.Key, epic, 400)
	retype(x.Key, epic, 200)
	child := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Salt", ParentID: x.Key}, 201))
	retype(x.Key, task, 409)
	retype(child.Key, epic, 200)
	if got := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+child.Key, nil, 200)); got.ParentID != "" || got.TypeID != epic {
		t.Errorf("a new level leaves the parent: %+v", got)
	}

	// Publishing the shared workflow without a status leaves the free project's
	// issues in it.
	kanban := named("Kanban")
	move(member, b1, child.Key, 1, 204)
	stays := status(child.Key)
	def := kanban.Definition
	def.Statuses = slices.DeleteFunc(slices.Clone(def.Statuses), func(s string) bool { return s == stays })
	def.Transitions = slices.DeleteFunc(slices.Clone(def.Transitions), func(tr Transition) bool { return tr.To == stays })
	kanban = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+kanban.ID+"/draft", DraftInput{Definition: def, Version: kanban.Version}, 200))
	h.call(admin, "POST", "/api/work/workflows/"+kanban.ID+"/publish", PublishInput{Version: kanban.Version}, 200)
	if status(child.Key) != stays {
		t.Error("publishing moved an issue of a project that moves freely")
	}

	// Off again: what no workflow has goes back to the first status.
	flows.Free = &off
	h.call(admin, "PUT", "/api/work/projects/ONE/workflows", flows, 200)
	if got := status(x.Key); got != def.Initial {
		t.Errorf("status after: %s", got)
	}
	move(admin, b1, x.Key, last, 409)
}
