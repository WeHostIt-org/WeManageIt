package work

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestRuleEvents: what starts automation rules says what happened, and an
// issue's buttons are for those who may edit it.
func TestRuleEvents(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	reader := h.person("rita", "operator", "")
	type ev struct {
		typ, kind string
		data      map[string]any
	}
	var seen []ev
	h.m.Event = func(_ context.Context, typ, kind, _ string, data map[string]any) {
		seen = append(seen, ev{typ, kind, data})
	}
	last := func(typ string) map[string]any {
		t.Helper()
		for _, e := range slices.Backward(seen) {
			if e.typ == typ {
				return e.data
			}
		}
		t.Fatalf("no %s in %+v", typ, seen)
		return nil
	}
	for _, k := range []string{"ONE", "TWO"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: k, Name: k, Template: "kanban"}, 201)
	}
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}}}}, 200)
	task := typeNamed(t, h, admin, "Task")
	one := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "First"}, 201))
	two := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Second"}, 201))

	high := "high"
	h.call(admin, "PUT", "/api/work/issues/"+one.Key, map[string]any{"revision": one.Revision, "priority": high, "assigneeId": admin.id}, 200)
	d := last("work.issue.updated")
	if c, _ := d["changed"].([]string); !slices.Equal(c, []string{"priority", "assignee"}) || d["assigneeId"] != admin.id || d["reporterId"] != admin.id {
		t.Errorf("updated: %+v", d)
	}
	h.call(admin, "POST", "/api/work/issues/"+one.Key+"/worklogs", map[string]any{"minutes": 30}, 201)
	if d := last("work.issue.work_logged"); d["minutes"] != 30 || d["key"] != one.Key {
		t.Errorf("work logged: %+v", d)
	}
	links := decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200))
	h.call(admin, "POST", "/api/work/issues/"+one.Key+"/links", map[string]any{"typeId": links[0].ID, "issueId": two.Key, "direction": "outward"}, 201)
	if d := last("work.issue.linked"); d["linkedIssueId"] != two.ID {
		t.Errorf("linked: %+v", d)
	}
	ver := decode[Version](t, h.call(admin, "POST", "/api/work/projects/ONE/versions", VersionInput{Name: "1.0"}, 201))
	h.call(admin, "POST", "/api/work/versions/"+ver.ID+"/release", ReleaseInput{Date: "2026-03-01"}, 200)
	last("work.version.created")
	if d := last("work.version.released"); d["name"] != "1.0" || d["releaseDate"] != "2026-03-01" || d["project"] != "ONE" {
		t.Errorf("released: %+v", d)
	}
	// Rules name a transition, or the status it leads to.
	if x := decode[Issue](t, h.call(admin, "POST", "/api/work/issues/"+one.Key+"/transition", TransitionInput{Transition: "in progress"}, 200)); x.StatusName != "In Progress" {
		t.Errorf("moved to %s", x.StatusName)
	}
	h.call(admin, "POST", "/api/work/issues/"+one.Key+"/transition", TransitionInput{Transition: "Nowhere"}, 409)
	h.m.emitCode(h.ctx, devRef{kind: "pipeline", state: "failed", ref: "7", title: "Pipeline 7"}, one.Key)
	if d := last("work.code.build_failed"); d["ref"] != "7" || d["key"] != one.Key {
		t.Errorf("build: %+v", d)
	}
	h.call(admin, "DELETE", "/api/work/issues/"+two.Key, nil, 200)
	if d := last("work.issue.deleted"); d["key"] != two.Key {
		t.Errorf("deleted: %+v", d)
	}

	// Buttons.
	pressed := ""
	h.m.Buttons = func(_ context.Context, data map[string]any) ([]IssueButton, error) {
		return []IssueButton{{ID: "f1", Name: "Escalate " + data["project"].(string)}}, nil
	}
	h.m.Press = func(_ context.Context, flow, issue string, data map[string]any) bool {
		pressed = strings.Join([]string{flow, issue, data["actor"].(string)}, " ")
		return true
	}
	path := "/api/work/issues/" + one.Key + "/buttons"
	if l := decode[[]IssueButton](t, h.call(reader, "GET", path, nil, 200)); len(l) != 0 {
		t.Errorf("a reader is offered %+v", l)
	}
	h.call(reader, "POST", path+"/f1", nil, 404)
	if l := decode[[]IssueButton](t, h.call(admin, "GET", path, nil, 200)); len(l) != 1 || l[0].Name != "Escalate ONE" {
		t.Errorf("buttons %+v", l)
	}
	h.call(admin, "POST", path+"/f2", nil, 404)
	h.call(admin, "POST", path+"/f1", nil, 202)
	if pressed != "f1 "+one.ID+" ada" {
		t.Errorf("pressed %q", pressed)
	}
}
