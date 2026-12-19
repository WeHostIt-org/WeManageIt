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
	for _, a := range scoped(list, reach, false) {
		got = append(got, a.ID)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] != 6 {
		t.Fatal(got)
	}
	all := func(string, string) bool { return true }
	if len(scoped(list, all, false)) != len(list) {
		t.Fatal("unscoped list changed")
	}
}

// TestAdminOnlyAlertKinds (PX6 review): alerts about a Proxmox cluster, a
// backup server or a Network Paths finding without a Server are for
// administrators, whatever else the person reaches.
func TestAdminOnlyAlertKinds(t *testing.T) {
	all := func(string, string) bool { return true }
	list := []Alert{{ID: 1, ResourceKind: "proxmox", ResourceID: "c1"}, {ID: 2, ResourceKind: "network-path"}, {ID: 3, ResourceKind: "proxmox-backup-server"}, {ID: 4, Type: "certificate"}}
	if got := scoped(list, all, false); len(got) != 1 || got[0].ID != 4 {
		t.Fatalf("operator sees %+v", got)
	}
	if len(scoped(list, all, true)) != 4 {
		t.Fatal("administrator misses alerts")
	}
	id := int64(7)
	if inboxVisible(InboxItem{AlertID: &id, resourceKind: "proxmox"}, all, false) || !inboxVisible(InboxItem{AlertID: &id, resourceKind: "proxmox"}, all, true) {
		t.Fatal("inbox")
	}
}

// TestNetworkPathTypes: each Network Paths finding kind has its own alert
// type; an unknown kind keeps network_path.
func TestNetworkPathTypes(t *testing.T) {
	for kind, want := range map[string]string{"docker_bypass": NetworkPathDockerBypass, "no_outbound": NetworkPathNoOutbound, "private_exposed": NetworkPathPrivateExposed, "other": NetworkPath} {
		if got := NetworkPathType(kind); got != want {
			t.Errorf("%s: %s", kind, got)
		}
	}
}
