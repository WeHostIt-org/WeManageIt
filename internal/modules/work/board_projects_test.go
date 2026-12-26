package work

import (
	"slices"
	"testing"
)

// TestBoardProjects: a kanban board shows and moves the issues of other
// projects, each with the person's rights there.
func TestBoardProjects(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	both := h.person("bo", "operator", "")
	one := h.person("otis", "operator", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	task := ""
	projects := map[string]Project{}
	issues := map[string]Issue{}
	for _, key := range []string{"ONE", "TWO"} {
		projects[key] = decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: key, Name: key, Template: "software"}, 201))
		if task == "" {
			for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
				if x.Name == "Task" {
					task = x.ID
				}
			}
		}
		issues[key] = decode[Issue](t, h.call(admin, "POST", "/api/work/issues", map[string]any{"projectId": key, "typeId": task, "summary": "In " + key}, 201))
		rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
		list := []Rule{{PrincipalKind: "user", PrincipalID: both.id, Permissions: []string{"browse"}}}
		if key == "ONE" {
			list = []Rule{{PrincipalKind: "user", PrincipalID: both.id, Permissions: []string{"browse", "edit", "transition"}},
				{PrincipalKind: "user", PrincipalID: one.id, Permissions: []string{"browse", "edit", "transition"}}}
		}
		h.call(admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: list}, 200)
	}
	theirs := decode[Project](t, h.call(other, "POST", "/api/work/projects", ProjectInput{Key: "FAR", Name: "Far", Template: "software"}, 201))

	h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "ONE", Name: "Sprints", Kind: "scrum", Config: &BoardConfig{ProjectIDs: []string{projects["TWO"].ID}}}, 400)
	h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "ONE", Name: "Far", Kind: "kanban", Config: &BoardConfig{ProjectIDs: []string{theirs.ID}}}, 400)
	b := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "ONE", Name: "Together", Kind: "kanban",
		Config: &BoardConfig{ProjectIDs: []string{projects["TWO"].ID, projects["ONE"].ID}}}, 201))
	if len(b.Config.ProjectIDs) != 1 {
		t.Fatalf("other projects %v", b.Config.ProjectIDs)
	}
	keys := func(who person) (out []string) {
		t.Helper()
		for _, c := range decode[BoardView](t, h.call(who, "GET", "/api/work/boards/"+b.ID+"/cards", nil, 200)).Cards {
			out = append(out, c.Key)
		}
		slices.Sort(out)
		return
	}
	if got := keys(both); !slices.Equal(got, []string{issues["ONE"].Key, issues["TWO"].Key}) {
		t.Fatalf("both projects: %v", got)
	}
	if got := keys(one); !slices.Equal(got, []string{issues["ONE"].Key}) {
		t.Fatalf("one project: %v", got)
	}
	// The board names the other projects only to people who may browse them,
	// and a change by somebody who does not see one leaves it there.
	named := func(who person) (out []int) {
		t.Helper()
		out = append(out, len(decode[Board](t, h.call(who, "GET", "/api/work/boards/"+b.ID, nil, 200)).Config.ProjectIDs))
		// The project came with a board of its own, so ours is found by id.
		list := decode[[]Board](t, h.call(who, "GET", "/api/work/boards?project=ONE", nil, 200))
		out = append(out, len(list[slices.IndexFunc(list, func(x Board) bool { return x.ID == b.ID })].Config.ProjectIDs))
		return append(out, len(decode[BoardView](t, h.call(who, "GET", "/api/work/boards/"+b.ID+"/cards", nil, 200)).Board.Config.ProjectIDs))
	}
	if got := named(both); !slices.Equal(got, []int{1, 1, 1}) {
		t.Fatalf("named to someone who sees both: %v", got)
	}
	if got := named(one); !slices.Equal(got, []int{0, 0, 0}) {
		t.Fatalf("named to someone who sees one: %v", got)
	}
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: both.id, Permissions: []string{"browse", "edit", "transition"}},
		{PrincipalKind: "user", PrincipalID: one.id, Permissions: []string{"browse", "edit", "transition", "administer"}}}}, 200)
	seen := decode[Board](t, h.call(one, "GET", "/api/work/boards/"+b.ID, nil, 200))
	seen = decode[Board](t, h.call(one, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: "Together Again", Config: &seen.Config, Version: seen.Version}, 200))
	if len(seen.Config.ProjectIDs) != 0 {
		t.Fatalf("the answer names %v", seen.Config.ProjectIDs)
	}
	if got := named(both); !slices.Equal(got, []int{1, 1, 1}) {
		t.Fatalf("a change dropped a project its author does not see: %v", got)
	}
	h.call(stranger, "GET", "/api/work/boards/"+b.ID+"/cards", nil, 404)
	h.call(other, "GET", "/api/work/boards/"+b.ID+"/cards", nil, 404)

	// A column that a transition leads to from the first status.
	column := -1
	for _, tr := range decode[Transitions](t, h.call(admin, "GET", "/api/work/issues/"+issues["TWO"].Key+"/transitions", nil, 200)).Transitions {
		if tr.Approval || len(tr.Missing) > 0 {
			continue
		}
		if i := slices.IndexFunc(b.Config.Columns, func(c BoardColumn) bool { return slices.Contains(c.StatusIDs, tr.ToID) }); i >= 0 {
			column = i
			break
		}
	}
	if column < 0 {
		t.Fatal("no column to move to")
	}
	move := "/api/work/boards/" + b.ID + "/move"
	h.call(both, "POST", move, MoveInput{Issue: issues["TWO"].Key, Column: column}, 403)
	h.call(one, "POST", move, MoveInput{Issue: issues["TWO"].Key, Column: column}, 404)
	h.call(both, "POST", move, MoveInput{Issue: issues["ONE"].Key, Column: column}, 204)
	h.call(admin, "POST", move, MoveInput{Issue: issues["TWO"].Key, Column: column}, 204)
	// Ranks stay within a project.
	h.call(admin, "POST", move, MoveInput{Issue: issues["TWO"].Key, Column: column, Before: issues["ONE"].Key}, 409)
}
