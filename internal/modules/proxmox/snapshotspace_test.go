package proxmox

import (
	"fmt"
	"strings"
	"testing"
)

// TestSnapshotSpace: the agent's ZFS and LVM-thin lines are summed per
// pool and guest, hostile lines are skipped, and a guest whose snapshots
// take the share of a storage is named (WMI-2627).
func TestSnapshotSpace(t *testing.T) {
	out := strings.Join([]string{
		"zfs\trpool/data/vm-100-disk-0@before-update\t4000",
		"zfs\trpool/data/vm-100-disk-1@before-update\t2000",
		"zfs\trpool/data/subvol-101-disk-0@daily\t500",
		"zfs\trpool/data/vm-100-disk-0@x\t-5",
		"zfs\trpool/data/vm-100-disk-0@x\tlots",
		"zfs\trpool/ROOT/pve-1@install\t9999",
		"lvm\tpve\tsnap_vm-102-disk-0_before\t10000\t25.00\tvm-102-disk-0",
		"lvm\tpve\tvm-102-disk-0\t10000\t80.00\t",
		"lvm\tpve\tsnap_vm-102-disk-0_bad\t10000\t250.00\tvm-102-disk-0",
		"lvm\tpve; rm -rf /\tsnap_vm-103-disk-0_s\t10000\t50\tvm-103-disk-0",
		"garbage",
	}, "\n")
	uses := parseSnapshotSpace(out)
	got := map[string]int64{}
	for _, u := range uses {
		got[fmt.Sprintf("%s:%s:%d", u.Kind, u.Pool, u.VMID)] = u.Bytes
	}
	if len(uses) != 3 || got["zfs:rpool/data:100"] != 6000 || got["zfs:rpool/data:101"] != 500 || got["lvm:pve:102"] != 2500 {
		t.Fatalf("uses %+v", uses)
	}
	defs := []StorageDefinition{
		{Storage: "local-zfs", Type: "zfspool", Pool: "rpool/data"},
		{Storage: "local-lvm", Type: "lvmthin", VGName: "pve", Nodes: []string{"pve1"}},
	}
	storage := []Storage{{Name: "local-zfs", Node: "pve1", Total: 20000}, {Name: "local-lvm", Node: "pve1", Total: 10000}}
	found := snapshotShares(uses, defs, storage, map[int]string{100: "web"}, "pve1", 25)
	if len(found) != 2 || !strings.Contains(strings.Join(found, ";"), "web on pve1/local-zfs (30%)") || !strings.Contains(strings.Join(found, ";"), "102 on pve1/local-lvm (25%)") {
		t.Fatalf("found %v", found)
	}
	// The LVM storage is not on pve2, and nothing reaches 50%.
	if f := snapshotShares(uses, defs, storage, nil, "pve2", 25); len(f) != 0 {
		t.Fatalf("pve2 %v", f)
	}
	if f := snapshotShares(uses, defs, storage, nil, "pve1", 50); len(f) != 0 {
		t.Fatalf("50%% %v", f)
	}
}
