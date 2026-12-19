package flows

import (
	"strings"
	"testing"
)

// TestProxmoxGuestNode: the node is an infrastructure node (once, with an
// Approval), checks what it needs, and maps its parameters to the create
// wizard's request without anything that would publish the guest.
func TestProxmoxGuestNode(t *testing.T) {
	s := nodeTypes["wmi.proxmox.guest"].Spec()
	// Its Approval is fixed (stage 8 review M1): no node setting chooses
	// the approvers or lets the starter approve, and approving needs a
	// recent sign-in.
	if s.PerItem || s.Mode != "once" || strings.Contains(paramNames(s), "approvers") || strings.Contains(paramNames(s), "approverNotStarter") ||
		!strings.Contains(paramNames(s), "approvalTimeout") || strings.Contains(paramNames(s), "expose") {
		t.Fatalf("spec %+v", s)
	}
	if g := proxmoxGuestGate; !g.Fixed || !g.StepUp || len(g.Roles) != 1 || g.Roles[0] != "admin" || len(g.Groups) != 0 {
		t.Fatalf("gate %+v", g)
	}
	// Stage 8 review L5: a name already taken, missing values or no
	// fingerprint are refused before asking.
	ok := proxmoxPlan{Name: "web-01", Fingerprint: "f"}
	if err := ok.usable(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []proxmoxPlan{{Name: "web-01", NameTaken: true, Fingerprint: "f"}, {Name: "x", Missing: []string{"domain"}, Fingerprint: "f"}, {Name: "x"}} {
		if p.usable() == nil {
			t.Fatalf("usable %+v", p)
		}
	}
	// The Approval shows the whole plan the fingerprint covers.
	label := proxmoxPlanLabel("lab", proxmoxPlan{Name: "web-01", Summary: []string{"Kind: qemu", "Address: 10.0.0.21/24 (pool)"}, Actions: []string{"Start the guest"}})
	for _, want := range []string{"web-01", "lab", "Kind: qemu", "10.0.0.21/24", "Start the guest"} {
		if !strings.Contains(label, want) {
			t.Fatalf("label %q lacks %q", label, want)
		}
	}
	if got := problemsOf(proxmoxGuestNode{}, map[string]any{"cluster": "lab", "node": "pve1", "storage": "local-lvm", "kind": "qemu"}); got != "" {
		t.Fatalf("problems %s", got)
	}
	if got := problemsOf(proxmoxGuestNode{}, map[string]any{"kind": "kvm"}); !strings.Contains(got, "cluster") || !strings.Contains(got, "qemu or lxc") {
		t.Fatalf("problems %s", got)
	}
	in := proxmoxCreateInput(map[string]any{"cluster": "lab", "node": "pve1", "storage": "s", "template": float64(9000), "cores": float64(4), "tags": "web, db", "start": false, "expose": "public"})
	if in["template"] != 9000 || in["cores"] != 4 || in["bridge"] != "vmbr0" || in["ipMode"] != "dhcp" || in["start"] != false || in["expose"] != nil || in["confirm"] != nil {
		t.Fatalf("input %v", in)
	}
	if tags, _ := in["tags"].([]string); len(tags) != 2 {
		t.Fatalf("tags %v", in["tags"])
	}
}
