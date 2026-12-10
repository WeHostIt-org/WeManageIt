package observability

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

var testNoon = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

const grafanaTree = `{"receiver":"Ops","group_by":["alertname"],"routes":[
 {"receiver":"DB Team","object_matchers":[["team","=","db"]],"continue":true,"mute_time_intervals":["nights"]},
 {"receiver":"Nobody","matchers":["severity=~\"critical|page\""],"routes":[{"match":{"env":"staging"}}]}]}`

func TestConvertGrafanaPolicies(t *testing.T) {
	var g grafanaRoute
	if err := json.Unmarshal([]byte(grafanaTree), &g); err != nil {
		t.Fatal(err)
	}
	var notes []string
	p := convertGrafanaPolicies(g, map[string][]string{"Ops": {alerterA}, "DB Team": {alerterB}}, &notes)
	if !slices.Equal(p.Receivers, []string{alerterA}) || len(p.Routes) != 2 {
		t.Fatalf("%+v", p)
	}
	db := p.Routes[0]
	if !db.Continue || db.Matchers[0] != (PolicyMatcher{"team", "=", "db"}) || db.MuteTimeIntervals[0] != "nights" || db.Receivers[0] != alerterB {
		t.Fatalf("db %+v", db)
	}
	crit := p.Routes[1]
	if crit.Matchers[0] != (PolicyMatcher{"severity", "=~", "critical|page"}) || len(crit.Receivers) != 0 || crit.Routes[0].Matchers[0] != (PolicyMatcher{"env", "=", "staging"}) {
		t.Fatalf("crit %+v", crit)
	}
	if len(notes) != 1 {
		t.Fatalf("notes %v", notes)
	}
}

func TestMigrationAppliesPolicies(t *testing.T) {
	m, _ := testModule(t)
	h, _ := mux(m)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS alerters(id uuid PRIMARY KEY, name text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO alerters(id, name) VALUES($1,'Ops'),($2,'DB Team')`, alerterA, alerterB)
	plan, _ := json.Marshal(map[string]any{
		"policies":    json.RawMessage(grafanaTree),
		"muteTimings": json.RawMessage(`[{"name":"nights","time_intervals":[{"times":[{"start_time":"00:00","end_time":"06:00"}]}]}]`),
	})
	id := "11111111-2222-3333-4444-555555555555"
	if _, err := m.DB.Exec(ctx, `INSERT INTO obs_migrations(id, source_url, state, plan, created_by) VALUES($1,'https://grafana.example.com','planned',$2,'admin')`, id, plan); err != nil {
		t.Fatal(err)
	}
	// Only administrators list and apply migrations.
	if w := call(t, h, "GET", "/api/observe/migrations", nil, operatorUser, nil); w.Code != 403 {
		t.Fatalf("operator listed: %d", w.Code)
	}
	var list []MigrationSummary
	_ = json.Unmarshal(call(t, h, "GET", "/api/observe/migrations", nil, adminUser, nil).Body.Bytes(), &list)
	if len(list) != 1 || list[0].State != "planned" {
		t.Fatalf("%+v", list)
	}
	w := call(t, h, "POST", "/api/observe/migrations/"+id+"/apply", ApplyInput{Policies: true}, adminUser, nil)
	if w.Code != 200 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	var report struct {
		TimeIntervals int      `json:"timeIntervals"`
		Policies      bool     `json:"policies"`
		NotMigrated   []string `json:"notMigrated"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &report)
	if report.TimeIntervals != 1 || !report.Policies {
		t.Fatalf("report %s", w.Body)
	}
	tree, iv, _ := m.loadPolicies(ctx)
	if !tree.active() || len(iv["nights"]) != 1 {
		t.Fatalf("tree %+v", tree)
	}
	r, held := deliver(tree.Route(map[string]string{"team": "db"}, testNoon, iv))
	if held || !slices.Equal(r, []string{alerterB}) {
		t.Fatalf("route %v %v", r, held)
	}
	// A second apply keeps the tree that is there now.
	w = call(t, h, "POST", "/api/observe/migrations/"+id+"/apply", ApplyInput{Policies: true}, adminUser, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &report)
	if report.Policies {
		t.Fatalf("replaced an existing tree: %s", w.Body)
	}
}
