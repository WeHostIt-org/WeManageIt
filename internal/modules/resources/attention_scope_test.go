package resources

import (
	"testing"

	"wemanageit/internal/platform"
)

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
	for _, i := range scopedAlerts(items, reach, platform.User{ID: "u1", Role: "viewer"}) {
		got += i.ID
	}
	if got != "35" {
		t.Fatal(got)
	}
	all := func(string, string) bool { return true }
	if len(scopedAlerts(items, all, platform.User{ID: "a1", Role: "admin"})) != len(items) {
		t.Fatal("unrestricted queue changed")
	}
}

// Administrator-only alerts stay out of everyone else's queue: account
// security and quota alerts (an identity alert also shows to the person it
// names), and alerts about Proxmox, backup servers and network paths.
func TestAttentionAlertsAdminOnly(t *testing.T) {
	items := []AttentionItem{
		{ID: "1", alertType: "identity"},
		{ID: "2", alertType: "identity", userID: "u1"},
		{ID: "3", alertType: "tenant_quota"},
		{ID: "4", ResourceKind: "proxmox", ResourceID: "c1"},
		{ID: "5", ResourceKind: "network-path", ResourceID: "p1"},
		{ID: "6", alertType: "security_detection"},
	}
	all := func(string, string) bool { return true }
	got := ""
	for _, i := range scopedAlerts(items, all, platform.User{ID: "u1", Role: "operator"}) {
		got += i.ID
	}
	if got != "26" {
		t.Fatal(got)
	}
	if len(scopedAlerts(items, all, platform.User{ID: "a1", Role: "admin"})) != len(items) {
		t.Fatal("administrators see every alert")
	}
}
