package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestDashboards covers personal dashboards: templates, link names,
// privacy, versions, preferences, and widget data read as the viewer.
func TestDashboards(t *testing.T) {
	f := newInfraFixture(t, "dashboards", nil)
	viewer := f.user("dash-viewer", "viewer")
	other := f.user("dash-other", "viewer")

	type dashboard struct {
		ID, Name, Slug string
		Version        int
		CanEdit        bool
		Widgets        []map[string]any
		Layouts        map[string][]map[string]any
	}
	var tpls []struct {
		Key     string
		Widgets []map[string]any
	}
	f.decode(f.call(viewer, "GET", "/api/dashboards/templates", nil, 200), &tpls)
	if len(tpls) < 2 || tpls[0].Key != "overview" || tpls[1].Key != "operator-home" || len(tpls[1].Widgets) == 0 {
		t.Fatalf("templates %+v", tpls)
	}
	var catalog struct {
		Categories []string
		Widgets    []struct{ Type string }
	}
	f.decode(f.call(viewer, "GET", "/api/dashboards/widgets", nil, 200), &catalog)
	if len(catalog.Widgets) < 14 || len(catalog.Categories) == 0 {
		t.Fatalf("catalog %+v", catalog)
	}

	// A template fills the widgets; link names stay unique per person.
	var home, home2 dashboard
	f.decode(f.call(viewer, "POST", "/api/dashboards", map[string]any{"template": "operator-home"}, 201), &home)
	if home.Name != "Operator Home" || home.Slug != "operator-home" || !home.CanEdit || len(home.Widgets) != len(tpls[1].Widgets) || len(home.Layouts["lg"]) != len(home.Widgets) {
		t.Fatalf("from template %+v", home)
	}
	f.decode(f.call(viewer, "POST", "/api/dashboards", map[string]any{"name": "Operator Home"}, 201), &home2)
	if home2.Slug != "operator-home-2" || len(home2.Widgets) != 0 {
		t.Fatalf("second %+v", home2)
	}
	var bySlug dashboard
	f.decode(f.call(viewer, "GET", "/api/dashboards/operator-home", nil, 200), &bySlug)
	if bySlug.ID != home.ID {
		t.Fatal("slug lookup found another dashboard")
	}
	var copied dashboard
	f.decode(f.call(viewer, "POST", "/api/dashboards", map[string]any{"from": home.ID}, 201), &copied)
	if copied.Name != "Operator Home (copy)" || len(copied.Widgets) != len(home.Widgets) {
		t.Fatalf("copy %+v", copied)
	}

	// Dashboards are private.
	f.call(other, "GET", "/api/dashboards/"+home.ID, nil, 404)
	f.call(other, "GET", "/api/dashboards/"+home.ID+"/data", nil, 404)
	f.call(other, "PUT", "/api/dashboards/"+home.ID, map[string]any{"name": "Mine", "version": home.Version}, 404)
	f.call(other, "DELETE", "/api/dashboards/"+home.ID, nil, 404)
	f.call(other, "POST", "/api/dashboards", map[string]any{"from": home.ID}, 404)
	var others []dashboard
	f.decode(f.call(other, "GET", "/api/dashboards", nil, 200), &others)
	if len(others) != 0 {
		t.Fatalf("other sees %+v", others)
	}

	// Saves need the current version and valid widgets.
	widgets := []map[string]any{{"id": "c", "type": "clock", "config": map[string]any{"zones": []string{"Europe/Berlin"}}}, {"id": "a", "type": "alerts", "config": map[string]any{"limit": 5}}}
	lg := []map[string]any{{"i": "c", "x": 0, "y": 0, "w": 3, "h": 4}, {"i": "a", "x": 3, "y": 0, "w": 9, "h": 8}}
	body := map[string]any{"name": "Ops", "widgets": widgets, "layouts": map[string]any{"lg": lg}, "version": home2.Version}
	var saved dashboard
	f.decode(f.call(viewer, "PUT", "/api/dashboards/"+home2.ID, body, 200), &saved)
	if saved.Version != home2.Version+1 || saved.Slug != "ops" || len(saved.Widgets) != 2 {
		t.Fatalf("saved %+v", saved)
	}
	f.call(viewer, "PUT", "/api/dashboards/"+home2.ID, body, 409)
	body["version"] = saved.Version
	body["widgets"] = []map[string]any{{"id": "c", "type": "clock", "config": map[string]any{"zones": []string{"Nowhere/Land"}}}, widgets[1]}
	f.call(viewer, "PUT", "/api/dashboards/"+home2.ID, body, 400)
	body["widgets"] = widgets
	body["layouts"] = map[string]any{"lg": lg[:1]}
	f.call(viewer, "PUT", "/api/dashboards/"+home2.ID, body, 400)

	// Widget data is read once per API path, as the viewer.
	type result struct {
		Status int
		Data   json.RawMessage
		Error  string
	}
	var data struct {
		Keys    map[string]result
		Widgets map[string][]string
	}
	f.decode(f.call(viewer, "GET", "/api/dashboards/"+home.ID+"/data", nil, 200), &data)
	summary := data.Keys["/api/summary"]
	if summary.Status != 200 || !strings.Contains(string(summary.Data), `"servers"`) || strings.Contains(string(summary.Data), `"executions"`) {
		t.Fatalf("viewer's summary %+v", summary)
	}
	if len(data.Widgets["summary"]) == 0 || len(data.Widgets["recent"]) != 0 {
		t.Fatalf("widget reads %+v", data.Widgets)
	}
	for key, r := range data.Keys {
		if r.Status != 200 {
			t.Errorf("%s: %d %s", key, r.Status, r.Error)
		}
	}
	var adminHome dashboard
	f.decode(f.call(f.admin, "POST", "/api/dashboards", map[string]any{"template": "operator-home"}, 201), &adminHome)
	data.Keys, data.Widgets = nil, nil
	f.decode(f.call(f.admin, "GET", "/api/dashboards/"+adminHome.ID+"/data?widgets=summary", nil, 200), &data)
	if !strings.Contains(string(data.Keys["/api/summary"].Data), `"executions"`) || len(data.Widgets) != 1 {
		t.Fatalf("admin's summary %+v", data)
	}
	// A widget being set up reads its data before it is saved.
	q := url.Values{"type": {"alerts"}, "config": {`{"limit":5}`}}
	data.Keys, data.Widgets = nil, nil
	f.decode(f.call(viewer, "GET", "/api/dashboards/data?"+q.Encode(), nil, 200), &data)
	if data.Keys["/api/alerts?state=open&limit=5"].Status != 200 {
		t.Fatalf("preview %+v", data)
	}
	q.Set("config", `{"limit":0}`)
	f.call(viewer, "GET", "/api/dashboards/data?"+q.Encode(), nil, 400)
	if res, err := http.Get(f.srv.URL + "/api/dashboards/data?type=clock"); err != nil || res.StatusCode != 401 {
		t.Fatalf("anonymous data: %v %v", res, err)
	}

	// Preferences name one of your own dashboards.
	var prefs struct{ DefaultDashboardID, StartPage string }
	f.decode(f.call(viewer, "GET", "/api/dashboards/preferences", nil, 200), &prefs)
	if prefs.StartPage != "overview" || prefs.DefaultDashboardID != "" {
		t.Fatalf("default preferences %+v", prefs)
	}
	f.decode(f.call(viewer, "PUT", "/api/dashboards/preferences", map[string]string{"defaultDashboardId": home.ID, "startPage": "dashboard"}, 200), &prefs)
	if prefs.DefaultDashboardID != home.ID || prefs.StartPage != "dashboard" {
		t.Fatalf("preferences %+v", prefs)
	}
	f.call(other, "PUT", "/api/dashboards/preferences", map[string]string{"defaultDashboardId": home.ID}, 404)
	f.call(viewer, "PUT", "/api/dashboards/preferences", map[string]string{"startPage": "elsewhere"}, 400)

	// Order, then delete: the default falls back to none.
	f.call(viewer, "PUT", "/api/dashboards/order", map[string][]string{"ids": {copied.ID, home2.ID, home.ID}}, 200)
	var list []struct{ ID string }
	f.decode(f.call(viewer, "GET", "/api/dashboards", nil, 200), &list)
	if len(list) != 3 || list[0].ID != copied.ID || list[2].ID != home.ID {
		t.Fatalf("order %+v", list)
	}
	f.call(other, "PUT", "/api/dashboards/order", map[string][]string{"ids": {home.ID}}, 404)
	f.call(viewer, "DELETE", "/api/dashboards/"+home.ID, nil, 200)
	f.decode(f.call(viewer, "GET", "/api/dashboards/preferences", nil, 200), &prefs)
	if prefs.DefaultDashboardID != "" {
		t.Fatalf("deleted default kept %+v", prefs)
	}
}
