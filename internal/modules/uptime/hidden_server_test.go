package uptime

import "testing"

// A permission on a monitor does not reveal the servers it is on or that
// check it.
func TestMonitorsHideUnreadableServers(t *testing.T) {
	reach := func(kind, id string) bool { return kind == "server" && id == "seen" }
	list := []Monitor{
		{ID: "a", Resource: &Resource{Kind: "server", EnvironmentID: "hidden", Label: "web-01"}},
		{ID: "b", Resource: &Resource{Kind: "container", EnvironmentID: "seen", Name: "db", Label: "db on web-02"}},
		{ID: "c"},
	}
	stored := list[0].Resource
	hideServers(list, reach)
	if r := list[0].Resource; r.EnvironmentID != "" || r.Label != "" || r.Kind != "server" {
		t.Fatalf("hidden server shown %+v", r)
	}
	if stored.EnvironmentID != "hidden" {
		t.Fatal("hiding changed the loaded monitor's resource")
	}
	if r := list[1].Resource; r.EnvironmentID != "seen" || r.Label != "db on web-02" {
		t.Fatalf("readable server hidden %+v", r)
	}

	// Saving it back without the server keeps the server; choosing another
	// resource does not.
	in := &Resource{Kind: "server"}
	keepHiddenServer(in, stored, reach)
	if in.EnvironmentID != "hidden" || in.Label != "web-01" {
		t.Fatalf("kept %+v", in)
	}
	other := &Resource{Kind: "server", EnvironmentID: "seen"}
	keepHiddenServer(other, stored, reach)
	if other.EnvironmentID != "seen" {
		t.Fatalf("replaced %+v", other)
	}

	points := []VantagePoint{{ID: "core", Name: "WeManageIt"}, {ID: "hidden", Name: "web-01"}, {ID: "seen", Name: "web-02"}}
	hidePoints(points, reach)
	if points[0].ID != "core" || points[1].ID != "hidden-1" || points[1].Name != "Another server" || points[2].Name != "web-02" {
		t.Fatalf("points %+v", points)
	}

	v := VantagePoints{Agents: []VantageAgent{{ID: "hidden"}, {ID: "seen"}}, Requests: []VantageRequest{{ID: "hidden"}}, Watchers: []Watcher{{AgentID: "hidden"}, {AgentID: "seen"}}}
	scopeVantage(&v, reach)
	if len(v.Agents) != 1 || v.Agents[0].ID != "seen" || len(v.Requests) != 0 || len(v.Watchers) != 1 {
		t.Fatalf("vantage %+v", v)
	}
	all := func(string, string) bool { return true }
	v = VantagePoints{Agents: []VantageAgent{{ID: "hidden"}}}
	if scopeVantage(&v, all); len(v.Agents) != 1 {
		t.Fatal("unrestricted vantage changed")
	}
}
