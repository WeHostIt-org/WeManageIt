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
	if s.PerItem || s.Mode != "once" || !strings.Contains(paramNames(s), "approvers") || strings.Contains(paramNames(s), "expose") {
		t.Fatalf("spec %+v", s)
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
