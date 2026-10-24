package resources

import "testing"

// The attention queue keeps the alerts GET /api/alerts would show: an alert
// about a stack on a server the person cannot read is left out, since its
// title and resource name can name the server.
func TestAttentionAlertsScopedLikeAlerts(t *testing.T) {
	reach := func(kind, id string) bool {
		return kind == "stack" && id == "shop" || kind == "server" && id == "seen"
	}
	items := []AttentionItem{
		{ID: "1", EnvironmentID: "hidden", ResourceKind: "stack", ResourceID: "shop", Title: "Stack shop is down on web-01"},
		{ID: "2", EnvironmentID: "hidden", ResourceKind: "environment", ResourceID: "hidden", Title: "Cpu above 90% on web-01"},
		{ID: "3", EnvironmentID: "seen", ResourceKind: "container", ResourceID: "db"},
		{ID: "4", ResourceKind: "monitor", ResourceID: "m1"},
		{ID: "5", Title: "Core certificate"},
	}
	got := ""
	for _, i := range scopedAlerts(items, reach) {
		got += i.ID
	}
	if got != "35" {
		t.Fatal(got)
	}
	all := func(string, string) bool { return true }
	if len(scopedAlerts(items, all)) != len(items) {
		t.Fatal("unrestricted queue changed")
	}
}
