package proxmox

import (
	"strings"
	"testing"
)

// TestReviewChecks covers the Phase 3 security review's pure checks: a
// waiting deletion's guest identity, retention changes that remove more,
// problems a reboot request did not accept, disk imports and network
// options.
func TestReviewChecks(t *testing.T) {
	cfg := GuestConfig{Name: "web", Created: "1700000000", Digest: "d1"}
	if err := sameGuest(cfg.identity(), cfg); err != nil {
		t.Fatal(err)
	}
	// Same name and ID, but created again: another guest.
	other := cfg
	other.Created, other.Digest = "1800000000", "d2"
	if err := sameGuest(cfg.identity(), other); err == nil {
		t.Fatal("a recreated guest passed")
	}
	renamed := cfg
	renamed.Name = "web2"
	if err := sameGuest(cfg.identity(), renamed); err == nil {
		t.Fatal("a renamed guest passed")
	}
	// Without a creation time the digest decides.
	ct := GuestConfig{Name: "db", Digest: "a"}
	changed := ct
	changed.Digest = "b"
	if sameGuest(ct.identity(), ct) != nil || sameGuest(ct.identity(), changed) == nil || sameGuest(nil, ct) == nil {
		t.Fatal("digest comparison")
	}

	for _, c := range []struct {
		old, next int
		want      bool
	}{{0, 7, true}, {14, 7, true}, {7, 14, false}, {7, 0, false}, {7, 7, false}} {
		if lowers(c.old, c.next) != c.want {
			t.Errorf("lowers(%d, %d)", c.old, c.next)
		}
	}

	p := RebootPlan{Problems: []string{"a", "b"}}
	if newProblems(p, map[string]any{"problems": []any{"a", "b"}}) != nil {
		t.Fatal("accepted problems refused")
	}
	if err := newProblems(p, map[string]any{"problems": []any{"a"}}); err == nil || !strings.Contains(err.Error(), "b") {
		t.Fatalf("a new problem passed: %v", err)
	}
	if newProblems(RebootPlan{Blockers: []string{"quorum"}}, map[string]any{}) == nil {
		t.Fatal("a blocker passed")
	}

	for value, ok := range map[string]bool{
		"local-lvm:0,import-from=local:import/disk.qcow2": true,
		"local-lvm:0,import-from=local:iso/disk.img":      true,
		"local-lvm:32,discard=on":                         true,
		"local-lvm:0,import-from=/etc/shadow":             false,
		"local-lvm:0,import-from=local-lvm:vm-101-disk-0": false,
	} {
		if (checkImport("scsi1", value) == nil) != ok {
			t.Errorf("checkImport(%q)", value)
		}
	}
	if b, ok := netOption("virtio=BC:24:11:00:00:01,bridge=vmbr1,firewall=0", "bridge"); !ok || b != "vmbr1" {
		t.Fatal("netOption bridge")
	}
	if f, _ := netOption("virtio=BC:24:11:00:00:01,bridge=vmbr1,firewall=0", "firewall"); f != "0" {
		t.Fatal("netOption firewall")
	}
}
