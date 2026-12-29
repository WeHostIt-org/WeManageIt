package work

import (
	"slices"
	"testing"
)

// TestBoardEpics: epics group a board's cards and sub-tasks stay in their
// parent's card, unless the board names their types.
func TestBoardEpics(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Flow", Kind: "kanban"}, 201))
	add := func(typ, summary, parent string) Issue {
		return decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty[typ], Summary: summary, ParentID: parent}, 201))
	}
	top := add("Initiative", "Top", "")
	epic := add("Epic", "Backups", top.ID)
	empty := add("Epic", "Empty", "")
	story := add("Story", "Restore", epic.ID)
	sub := add("Sub-task", "Try it", story.ID)
	loose := add("Bug", "Loose", "")
	cards := func() (BoardView, map[string]Card) {
		v := decode[BoardView](t, h.call(admin, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200))
		by := map[string]Card{}
		for _, c := range v.Cards {
			by[c.Key] = c
		}
		return v, by
	}

	v, by := cards()
	if len(by) != 2 || by[story.Key].EpicID != epic.ID || by[story.Key].Children != 1 || by[story.Key].ChildrenDone != 0 || by[loose.Key].EpicID != "" {
		t.Fatalf("cards %+v", v.Cards)
	}
	count := 0
	for _, c := range v.Columns {
		count += c.Count
	}
	if count != 2 {
		t.Fatalf("columns count %d cards", count)
	}
	if len(v.Epics) != 2 || v.Epics[0].ID != epic.ID || v.Epics[0].Open != 1 || v.Epics[1].ID != empty.ID || v.Epics[1].Open != 0 {
		t.Fatalf("epics %+v", v.Epics)
	}
	flow := decode[Report](t, h.call(admin, "GET", "/api/work/boards/"+board.ID+"/reports/cumulative-flow", nil, 200))
	total := 0.0
	for _, s := range flow.Series {
		if n := len(s.Points); n > 0 {
			total += s.Points[n-1].Value
		}
	}
	if total != 2 {
		t.Fatalf("the flow counts %v issues: %+v", total, flow.Series)
	}

	// A board that names the types shows them; a sub-task's epic is its
	// parent's, and an epic's parent is no epic.
	cfg := board.Config
	cfg.TypeIDs = []string{ty["Epic"], ty["Sub-task"]}
	h.call(admin, "PUT", "/api/work/boards/"+board.ID, BoardInput{Name: board.Name, Config: &cfg, Version: board.Version}, 200)
	if v, by = cards(); len(by) != 3 || by[sub.Key].EpicID != epic.ID || by[epic.Key].EpicID != "" {
		t.Fatalf("chosen types %+v", v.Cards)
	}
}

// TestBoardLabels: a board with the card fields every board began with gets
// labels, once; one whose fields were chosen keeps them.
func TestBoardLabels(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	add := func(name string, fields []string) string {
		b := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: name, Kind: "kanban", Config: &BoardConfig{CardFields: fields}}, 201))
		return b.ID
	}
	shows := func(id string) bool {
		return slices.Contains(decode[Board](t, h.call(admin, "GET", "/api/work/boards/"+id, nil, 200)).Config.CardFields, "labels")
	}
	old := add("Old", []string{"type", "priority", "assignee", "estimate", "epic"})
	chosen := add("Chosen", []string{"type", "epic"})
	if !shows(add("New", nil)) || shows(old) || shows(chosen) {
		t.Fatal("only a new board starts with labels")
	}
	if _, err := h.m.DB.Exec(h.ctx, `DELETE FROM module_migrations WHERE module='work' AND version=60`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(h.ctx, h.m.DB); err != nil {
		t.Fatal(err)
	}
	if !shows(old) || shows(chosen) {
		t.Fatalf("after the update: old %v, chosen %v", shows(old), shows(chosen))
	}
}

// TestColumnColours: a column keeps a colour the board knows, and no other.
func TestColumnColours(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	b := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Flow", Kind: "kanban"}, 201))
	cfg := b.Config
	cfg.Columns[0].Colour = "#ff0000"
	h.call(admin, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: b.Name, Config: &cfg, Version: b.Version}, 400)
	cfg.Columns[0].Colour = "violet"
	h.call(admin, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: b.Name, Config: &cfg, Version: b.Version}, 200)
	v := decode[BoardView](t, h.call(admin, "GET", "/api/work/boards/"+b.ID+"/cards", nil, 200))
	if v.Columns[0].Colour != "violet" || v.Columns[1].Colour != "" {
		t.Fatalf("columns %+v", v.Columns)
	}
}
