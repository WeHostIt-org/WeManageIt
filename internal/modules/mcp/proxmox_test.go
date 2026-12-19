package mcp

import "testing"

// TestProxmoxPlanReadOnly: the plan route is the only Proxmox POST a read
// tool may make; creating a guest is not.
func TestProxmoxPlanReadOnly(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/proxmox/0b7c6f1e-2a4d-4e8f-9c1a-3d5e7f9a1b2c/provision/plan": true,
		"/api/proxmox/0b7c6f1e-2a4d-4e8f-9c1a-3d5e7f9a1b2c/provision":      false,
		"/api/proxmox/x/y/provision/plan":                                  false,
		"/api/observe/query":                                               true,
	} {
		if readOnlyPost(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
	m := &Module{}
	found := 0
	for _, s := range m.catalog() {
		if s.Domain == "proxmox" {
			found++
			if s.Tier != "read" || s.read == nil || s.exec != nil {
				t.Errorf("%s is not a read tool", s.Name)
			}
		}
	}
	if found != 2 {
		t.Fatalf("%d Proxmox tools", found)
	}
}
