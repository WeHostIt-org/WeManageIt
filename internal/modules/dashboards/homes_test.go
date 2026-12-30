package dashboards

import (
	"context"
	"testing"

	"wemanageit/internal/platform"
)

func widgetTypes(d Dashboard) []string {
	out := []string{}
	for _, w := range d.Widgets {
		out = append(out, w.Type)
	}
	return out
}

// People start on the home page an administrator chose for their group,
// else the one for everyone, until they choose their own; and they may view
// it although it is someone's private dashboard.
func TestHomePages(t *testing.T) {
	m, h := testModule(t)
	ctx := context.Background()
	admin, ann, bob := addUser(t, m.DB, "root", "admin"), addUser(t, m.DB, "ann", "viewer"), addUser(t, m.DB, "bob", "viewer")
	ops, web := platform.ID(), platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO iam_groups(id,name) VALUES($1,'Ops'),($2,'Web')`, ops, web); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO iam_group_members VALUES($1,$3),($2,$3)`, ops, web, ann.ID); err != nil {
		t.Fatal(err)
	}
	make := func(u platform.User, body map[string]any) Dashboard {
		code, b := call(t, h, u, "POST", "/api/dashboards", body)
		return must[Dashboard](t, code, b, 201)
	}
	prefs := func(u platform.User) PreferencesView {
		code, b := call(t, h, u, "GET", "/api/dashboards/preferences", nil)
		return must[PreferencesView](t, code, b, 200)
	}
	status := func(u platform.User, method, path string, body any, want int) {
		t.Helper()
		if code, b := call(t, h, u, method, path, body); code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, code, b, want)
		}
	}
	company, opsHome := make(admin, map[string]any{"name": "Company", "widgets": []map[string]any{{"id": "c", "type": "costs"}, {"id": "a", "type": "attention"}},
		"layouts": map[string]any{"lg": []map[string]any{{"i": "c", "x": 0, "y": 0, "w": 6, "h": 7}, {"i": "a", "x": 6, "y": 0, "w": 6, "h": 7}}}}), make(admin, clockDashboard("Ops"))

	if p := prefs(bob); p.Home != nil || !p.OwnHome || p.StartPage != "overview" {
		t.Fatalf("without a home page: %+v", p)
	}
	status(bob, "GET", "/api/dashboards/home", nil, 403)
	status(bob, "PUT", "/api/dashboards/home", map[string]any{"everyone": company.ID, "groups": []any{}, "ownPages": true}, 403)
	status(admin, "PUT", "/api/dashboards/home", map[string]any{"everyone": platform.ID(), "groups": []any{}, "ownPages": true}, 404)
	status(admin, "PUT", "/api/dashboards/home", map[string]any{"everyone": "", "groups": []map[string]any{{"groupId": platform.ID(), "dashboardId": opsHome.ID}}, "ownPages": true}, 404)
	status(admin, "PUT", "/api/dashboards/home", map[string]any{"everyone": "", "groups": []map[string]any{{"groupId": ops, "dashboardId": opsHome.ID}, {"groupId": ops, "dashboardId": company.ID}}, "ownPages": true}, 400)
	status(bob, "GET", "/api/dashboards/"+company.ID, nil, 404)

	code, b := call(t, h, admin, "PUT", "/api/dashboards/home", map[string]any{"everyone": company.ID,
		"groups": []map[string]any{{"groupId": ops, "dashboardId": opsHome.ID}, {"groupId": web, "dashboardId": company.ID}}, "ownPages": true})
	set := must[HomeSettings](t, code, b, 200)
	if set.EveryoneName != "Company" || len(set.Groups) != 2 || set.Groups[0].Group != "Ops" || set.Groups[0].Members != 1 || set.Groups[0].Dashboard != "Ops" {
		t.Fatalf("saved home pages %+v", set)
	}
	if p := prefs(ann); p.DefaultDashboardID != opsHome.ID || p.StartPage != "dashboard" || p.Home.Name != "Ops" {
		t.Fatalf("ann's group comes first: %+v", p)
	}
	if p := prefs(bob); p.DefaultDashboardID != company.ID || p.StartPage != "dashboard" {
		t.Fatalf("bob has everyone's: %+v", p)
	}

	// The home page chosen for someone is theirs to view, nothing more.
	code, b = call(t, h, bob, "GET", "/api/dashboards/"+company.ID, nil)
	if d := must[Dashboard](t, code, b, 200); d.CanEdit {
		t.Fatal("bob may edit the default home page")
	}
	status(bob, "GET", "/api/dashboards/"+opsHome.ID, nil, 404)
	status(bob, "DELETE", "/api/dashboards/"+company.ID, nil, 403)
	code, b = call(t, h, bob, "GET", "/api/dashboards", nil)
	if l := must[[]Summary](t, code, b, 200); len(l) != 1 || l[0].Access != "view" {
		t.Fatalf("bob's list %+v", l)
	} else {
		// Its link name is the owner's, so the list gives one bob can open.
		status(bob, "GET", "/api/dashboards/"+l[0].Slug, nil, 200)
	}

	// A copy leaves out the widgets the person may not add.
	mine := make(bob, map[string]any{"name": "My Home", "from": company.ID})
	if got := widgetTypes(mine); len(got) != 1 || got[0] != "attention" || len(mine.Layouts["lg"]) != 1 {
		t.Fatalf("bob's copy %v %+v", got, mine.Layouts)
	}
	status(bob, "PUT", "/api/dashboards/preferences", map[string]any{"defaultDashboardId": mine.ID, "startPage": "dashboard"}, 200)
	if p := prefs(bob); p.DefaultDashboardID != mine.ID || p.Home.DashboardID != company.ID {
		t.Fatalf("bob's own %+v", p)
	}

	// Reset: back to the default as a new version; others' dashboards and
	// the default itself are refused.
	own := make(bob, clockDashboard("Clocks"))
	status(ann, "POST", "/api/dashboards/"+own.ID+"/reset", nil, 404)
	status(admin, "POST", "/api/dashboards/"+own.ID+"/reset", nil, 403)
	status(admin, "POST", "/api/dashboards/"+company.ID+"/reset", nil, 409)
	code, b = call(t, h, bob, "POST", "/api/dashboards/"+own.ID+"/reset", nil)
	if d := must[Dashboard](t, code, b, 200); d.Name != "Clocks" || d.Version != own.Version+1 || len(d.Widgets) != 1 || d.Widgets[0].Type != "attention" {
		t.Fatalf("reset %+v", d)
	}

	// Without pages of their own, everyone but administrators keeps the
	// chosen one.
	status(admin, "PUT", "/api/dashboards/home", map[string]any{"everyone": company.ID, "groups": []any{}, "ownPages": false}, 200)
	if p := prefs(bob); p.OwnHome || p.DefaultDashboardID != company.ID {
		t.Fatalf("bob without their own %+v", p)
	}
	status(bob, "PUT", "/api/dashboards/preferences", map[string]any{"startPage": "overview"}, 403)
	status(admin, "PUT", "/api/dashboards/preferences", map[string]any{"startPage": "overview"}, 200)
	if p := prefs(admin); !p.OwnHome || p.StartPage != "overview" {
		t.Fatalf("the administrator's own %+v", p)
	}

	// Deleting the default gives back each person's own choice, and a reset
	// then makes what Overview shows.
	status(admin, "DELETE", "/api/dashboards/"+company.ID, nil, 200)
	if p := prefs(bob); p.Home != nil || !p.OwnHome || p.DefaultDashboardID != mine.ID {
		t.Fatalf("after the default is deleted %+v", p)
	}
	code, b = call(t, h, bob, "POST", "/api/dashboards/"+mine.ID+"/reset", nil)
	if d := must[Dashboard](t, code, b, 200); len(d.Widgets) != 4 || d.Widgets[0].Type != "estate-summary" {
		t.Fatalf("reset without a default %v", widgetTypes(d))
	}
}
