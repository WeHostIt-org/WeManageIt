package recovery

import (
	"slices"
	"testing"

	"wemanageit/internal/agentprotocol"
)

const clusterID = "55555555-5555-5555-5555-555555555555"

// TestVerifySteps: a verify step takes exactly what its probe needs, and
// only a database probe restores a backup (so only it gets a snapshot
// chosen when the run starts and needs the right to use its policy).
func TestVerifySteps(t *testing.T) {
	good := []Step{
		{ID: "pve", Type: StepVerify, Title: "Verify the guest backup", Probe: ProbeProxmox, Cluster: clusterID, VMID: 120},
		{ID: "lite", Type: StepVerify, Title: "Probe the app database", Probe: "sqlite", Backup: policyID, Target: serverID, Path: "/srv/app/app.db"},
		{ID: "pg", Type: StepVerify, Title: "Probe the dump", Probe: "postgres-dump", Backup: policyID, Target: serverID, Path: "/var/backups/pg/all.dump", Retries: 2},
	}
	for i := range good {
		if err := normalizeStep(&good[i]); err != nil {
			t.Errorf("%s: %v", good[i].ID, err)
		}
	}
	if good[0].RestoresBackup() || !good[1].RestoresBackup() || !good[2].RestoresBackup() {
		t.Fatal("only database probes restore a backup")
	}
	if refs := refsOf(good[0]); len(refs) != 1 || refs[0].Kind != "proxmox-cluster" || useLevel("proxmox-cluster") != 2 {
		t.Fatalf("Proxmox refs: %v", refs)
	}
	if !slices.Equal(Probes[1:], agentprotocol.ProbeEngines) {
		t.Fatal("the probes are the agent's")
	}
	bad := map[string]Step{
		"no probe":                {Type: StepVerify, Probe: ""},
		"unknown probe":           {Type: StepVerify, Probe: "oracle", Backup: policyID, Target: serverID, Path: "/x.db"},
		"proxmox without guest":   {Type: StepVerify, Probe: ProbeProxmox, Cluster: clusterID},
		"proxmox with a backup":   {Type: StepVerify, Probe: ProbeProxmox, Cluster: clusterID, VMID: 120, Backup: policyID},
		"database with a guest":   {Type: StepVerify, Probe: "sqlite", Backup: policyID, Target: serverID, Path: "/x.db", VMID: 120},
		"database without path":   {Type: StepVerify, Probe: "sqlite", Backup: policyID, Target: serverID},
		"relative path":           {Type: StepVerify, Probe: "sqlite", Backup: policyID, Target: serverID, Path: "srv/x.db"},
		"climbing path":           {Type: StepVerify, Probe: "mysql-dump", Backup: policyID, Target: serverID, Path: "/srv/../etc/x.sql"},
		"database without Server": {Type: StepVerify, Probe: "postgres-data", Backup: policyID, Path: "/var/lib/postgresql/16/main"},
		"probe on a check":        {Type: StepCheck, Target: serverID, Probe: "sqlite"},
		"malformed cluster":       {Type: StepVerify, Probe: ProbeProxmox, Cluster: "pve one", VMID: 120},
	}
	for name, s := range bad {
		s.ID, s.Title = "v", "Verify"
		if normalizeStep(&s) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Failback verifies again, with the same probe.
	n, note := failbackStep(good[1], CutoverState{})
	if n.Type != StepVerify || n.Probe != "sqlite" || n.Path != "/srv/app/app.db" || n.Backup != policyID || note != "" || normalizeStep(&n) != nil {
		t.Fatalf("failback: %+v %q", n, note)
	}
	// A drill without the verify executor refuses the step; the step's
	// fields show in a version diff.
	if why := drillStepRefusal(good[0], map[string]Executor{}); why == "" {
		t.Fatal("a drill without the verify executor must refuse")
	}
	if why := drillStepRefusal(good[1], map[string]Executor{StepVerify: fakeVerify{}}); why != "" {
		t.Fatalf("a drill may verify: %s", why)
	}
	if f := stepFields(good[1], good[2]); !slices.Contains(f, "probe") || !slices.Contains(f, "path") {
		t.Fatalf("diff fields: %v", f)
	}
}

type fakeVerify struct{ Executor }
