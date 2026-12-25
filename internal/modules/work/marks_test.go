package work

import "testing"

// TestMarks: stars and visits on boards, filters and dashboards are each
// person's own, only on what they may open, and gone with the right to it.
func TestMarks(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	reader := h.person("rita", "viewer", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	saved := decode[Rules](t, h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}}}}, 200))
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "ONE", Name: "Flow", Kind: "kanban"}, 201))
	filter := decode[Filter](t, h.call(admin, "POST", "/api/work/filters", FilterInput{Name: "Mine", Shares: []Share{{Kind: "user", ID: reader.id}}}, 201))
	dash := decode[Dashboard](t, h.call(admin, "POST", "/api/work/dashboards", DashboardInput{Name: "Wall"}, 201))
	marks := func(who person) []Mark {
		t.Helper()
		return decode[[]Mark](t, h.call(who, "GET", "/api/work/marks", nil, 200))
	}

	h.call(reader, "POST", "/api/work/marks/filter/"+filter.ID+"/visit", nil, 204)
	h.call(reader, "POST", "/api/work/marks/board/"+board.ID+"/star", nil, 204)
	h.call(reader, "POST", "/api/work/marks/dashboard/"+dash.ID+"/star", nil, 404)
	h.call(reader, "POST", "/api/work/marks/project/"+board.ID+"/star", nil, 404)
	for _, who := range []person{stranger, other} {
		h.call(who, "POST", "/api/work/marks/board/"+board.ID+"/star", nil, 404)
		h.call(who, "POST", "/api/work/marks/filter/"+filter.ID+"/visit", nil, 404)
	}
	got := marks(reader)
	if len(got) != 2 || !got[0].Starred || got[0].Name != "Flow" || got[0].ProjectKey != "ONE" || got[1].Starred || got[1].ViewedAt == nil {
		t.Fatalf("the reader's marks %+v", got)
	}
	if len(marks(admin)) != 0 || len(marks(other)) != 0 {
		t.Fatal("marks show to someone else")
	}
	// Visiting keeps the star; unstarring keeps the visit.
	h.call(reader, "POST", "/api/work/marks/board/"+board.ID+"/visit", nil, 204)
	if got = marks(reader); !got[0].Starred || got[0].ViewedAt == nil {
		t.Fatalf("after a visit %+v", got)
	}
	h.call(reader, "DELETE", "/api/work/marks/board/"+board.ID+"/star", nil, 204)
	if got = marks(reader); len(got) != 2 || got[0].Starred || got[1].Starred {
		t.Fatalf("after unstarring %+v", got)
	}
	// Losing the project, or the filter, takes the mark off the list.
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: saved.Fingerprint, Rules: []Rule{}}, 200)
	h.call(admin, "DELETE", "/api/work/filters/"+filter.ID, nil, 204)
	if got = marks(reader); len(got) != 0 {
		t.Fatalf("marks on what the reader may not open %+v", got)
	}
}
