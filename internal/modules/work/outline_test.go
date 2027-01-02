package work

import (
	"slices"
	"testing"
)

// TestPlaceStatuses: every status stands in one column, by its category when
// the board does not name it, and limits stay behind.
func TestPlaceStatuses(t *testing.T) {
	all := []Status{{ID: "a", Category: "todo"}, {ID: "b", Category: "in_progress"}, {ID: "c", Category: "done"}, {ID: "x", Category: "in_progress"}, {ID: "y", Category: "done"}, {ID: "z", Category: "todo"}}
	cols := []BoardColumn{{Name: "To Do", StatusIDs: []string{"a"}, Max: 3}, {Name: "Doing", StatusIDs: []string{"b"}}, {Name: "Done", StatusIDs: []string{"c"}}}
	got := placeStatuses(cols, all)
	if !slices.Equal(got[0].StatusIDs, []string{"a", "z"}) || !slices.Equal(got[1].StatusIDs, []string{"b", "x"}) || !slices.Equal(got[2].StatusIDs, []string{"c", "y"}) || got[0].Max != 0 {
		t.Fatalf("%+v", got)
	}
	if len(cols[0].StatusIDs) != 1 || cols[0].Max != 3 {
		t.Fatalf("the board changed: %+v", cols)
	}
	// A board without a column for a category puts it at the nearest end.
	got = placeStatuses([]BoardColumn{{Name: "Only", StatusIDs: []string{"b"}}}, all)
	if len(got[0].StatusIDs) != len(all) {
		t.Fatalf("%+v", got)
	}
}

// TestOutline: initiatives hold epics, also of other projects, and the
// boards of each level show what the person may browse and no more.
func TestOutline(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	bob := h.person("bob", "operator", "")
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	for _, k := range []string{"SHOP", "PAY"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: k, Name: k, Template: "software"}, 201)
	}
	// Everyone signed in may use SHOP; PAY stays with its administrators.
	rules := func(key string, list []Rule) {
		was := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
		h.call(admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: was.Fingerprint, Rules: list}, 200)
	}
	rules("SHOP", []Rule{{PrincipalKind: "everyone", Permissions: []string{"browse", "create", "edit", "transition"}}})
	rules("PAY", []Rule{})
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "SHOP", Name: "Flow", Kind: "scrum"}, 201))
	add := func(project, typ, summary, parent string, want int) Issue {
		t.Helper()
		rec := h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: project, TypeID: ty[typ], Summary: summary, ParentID: parent}, want)
		if want != 201 {
			return Issue{}
		}
		return decode[Issue](t, rec)
	}
	top := add("SHOP", "Initiative", "Faster checkout", "", 201)
	own := add("SHOP", "Epic", "Redesign", top.ID, 201)
	loose := add("SHOP", "Epic", "Accessibility", "", 201)
	cards := add("PAY", "Epic", "Saved cards", top.Key, 201)
	story := add("PAY", "Story", "Pay with a saved card", cards.ID, 201)
	add("SHOP", "Story", "Address form", own.ID, 201)
	// Only an epic's parent may be of another project, one level above.
	add("SHOP", "Story", "Wrong project", cards.ID, 400)
	add("PAY", "Epic", "Wrong level", own.ID, 400)

	outline := func(who person, project string) map[string]OutlineItem {
		t.Helper()
		by := map[string]OutlineItem{}
		for _, x := range decode[Outline](t, h.call(who, "GET", "/api/work/projects/"+project+"/outline", nil, 200)).Items {
			by[x.Key] = x
		}
		return by
	}
	by := outline(admin, "SHOP")
	if len(by) != 4 || by[top.Key].Open != 2 || by[cards.Key].ParentID != top.ID || by[cards.Key].ProjectKey != "PAY" || by[loose.Key].ParentID != "" || by[own.Key].Open != 1 {
		t.Fatalf("outline %+v", by)
	}
	if by = outline(admin, "PAY"); by[cards.Key].ParentID != top.ID || by[top.Key].ProjectKey != "SHOP" {
		t.Fatalf("PAY's outline %+v", by)
	}
	if by = outline(bob, "SHOP"); len(by) != 3 || by[top.Key].Open != 1 || !by[own.Key].CanEdit {
		t.Fatalf("bob's outline %+v", by)
	}

	view := func(who person, in string, want int) map[string]Card {
		t.Helper()
		rec := h.call(who, "GET", "/api/work/boards/"+board.ID+"/cards?in="+in, nil, want)
		if want != 200 {
			return nil
		}
		v := decode[BoardView](t, rec)
		out, n := map[string]Card{}, 0
		for _, c := range v.Cards {
			out[c.Key] = c
		}
		for _, c := range v.Columns {
			n += c.Count
		}
		if n != len(v.Cards) {
			t.Fatalf("in=%s: %d cards, the columns count %d", in, len(v.Cards), n)
		}
		return out
	}
	if got := view(admin, "initiatives", 200); len(got) != 1 || got[top.Key].Children != 2 {
		t.Fatalf("initiatives %+v", got)
	}
	if got := view(admin, "none", 200); len(got) != 1 || got[loose.Key].ID == "" {
		t.Fatalf("no initiative %+v", got)
	}
	if got := view(admin, top.Key, 200); len(got) != 2 || got[cards.Key].Children != 1 {
		t.Fatalf("epics %+v", got)
	}
	if got := view(admin, cards.Key, 200); len(got) != 1 || got[story.Key].ID == "" {
		t.Fatalf("issues %+v", got)
	}
	if got := view(bob, top.Key, 200); len(got) != 1 || got[own.Key].ID == "" {
		t.Fatalf("bob's epics %+v", got)
	}
	if got := view(bob, "initiatives", 200); got[top.Key].Children != 1 {
		t.Fatalf("bob's initiatives %+v", got)
	}
	view(bob, cards.Key, 404)
	view(admin, story.Key, 400)
	if is := decode[Issue](t, h.call(bob, "GET", "/api/work/issues/"+top.Key, nil, 200)); len(is.Children) != 1 {
		t.Fatalf("bob sees the children %+v", is.Children)
	}
	// Bob cannot put an epic under what he may not see.
	hidden := add("PAY", "Initiative", "Hidden", "", 201)
	h.call(bob, "PUT", "/api/work/issues/"+loose.Key, map[string]any{"revision": loose.Revision, "parentId": hidden.Key}, 400)
	h.call(bob, "PUT", "/api/work/issues/"+loose.Key, map[string]any{"revision": loose.Revision, "parentId": top.Key}, 200)

	// An epic of another project moves on this board, by its own workflow.
	last := len(board.Config.Columns) - 1
	move := MoveInput{Issue: cards.Key, Column: 1, Revision: cards.Revision}
	h.call(admin, "POST", "/api/work/boards/"+board.ID+"/move", move, 404)
	move.In = top.Key
	h.call(admin, "POST", "/api/work/boards/"+board.ID+"/move", move, 204)
	if got := view(admin, top.Key, 200)[cards.Key]; got.StatusID == cards.StatusID {
		t.Fatalf("the epic did not move: %+v (last column %d)", got, last)
	}
	h.call(bob, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: cards.Key, Column: 0, In: top.Key}, 404)
}
