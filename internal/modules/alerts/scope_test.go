package alerts

import "testing"

func TestAlertsScopedToReachableResources(t *testing.T) {
	reach := func(kind, id string) bool {
		return kind == "server" && id == "s1" || kind == "uptime-monitor" && id == "m1"
	}
	list := []Alert{
		{ID: 1, EnvironmentID: "s1", ResourceKind: "container", ResourceID: "web"},
		{ID: 2, EnvironmentID: "s2", ResourceKind: "container", ResourceID: "web"},
		{ID: 3, ResourceKind: "monitor", ResourceID: "m1"},
		{ID: 4, ResourceKind: "monitor", ResourceID: "m2"},
		{ID: 5, ResourceKind: "environment", ResourceID: "s2"},
		{ID: 6, Type: "certificate"},
	}
	got := []int64{}
	for _, a := range scoped(list, reach) {
		got = append(got, a.ID)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] != 6 {
		t.Fatal(got)
	}
	all := func(string, string) bool { return true }
	if len(scoped(list, all)) != len(list) {
		t.Fatal("unscoped list changed")
	}
}
