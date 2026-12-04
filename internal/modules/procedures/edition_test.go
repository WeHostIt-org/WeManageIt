package procedures

import (
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// TestStepModules: every step Procedures run belongs to a module, so a
// standalone edition can leave it out.
func TestStepModules(t *testing.T) {
	for action := range stepModules {
		if actionKind(action) == "" {
			t.Errorf("%s has a module but is not a step", action)
		}
		if !edition.Known(StepModule(action)) {
			t.Errorf("%s belongs to unknown module %q", action, StepModule(action))
		}
	}
	for _, action := range []string{"git.sync", "compose.deploy", "image.pull", "image.updates", "vulnerability.scan", "checkout.run", "build.run",
		"database.backup", "backup.run", "backup.restoretest", "backup.verify", "backup.replicate", "action.run"} {
		if StepModule(action) == "" {
			t.Errorf("step %s has no module", action)
		}
	}
	if StepModule("plugin:wemanageit.pangolin:change") != "plugins" {
		t.Error("plugin steps belong to plugins")
	}
}

// TestBackupEditionSteps: WeRecoverIt runs only the backup steps and the
// Core database backup, on save and on run, and lists only their targets.
func TestBackupEditionSteps(t *testing.T) {
	backup := edition.MustGet(edition.Backup)
	m := &Module{Serves: backup.Has}
	for action := range stepModules {
		want := action == "database.backup" || strings.HasPrefix(action, "backup.")
		if m.stepServed(action) != want {
			t.Errorf("%s served %v in WeRecoverIt", action, !want)
		}
	}
	if m.stepServed("plugin:x:y") {
		t.Error("plugin steps served without plugins")
	}
	ok := Procedure{Stages: []Stage{{Name: "Nightly", Steps: []Step{{Action: "backup.run"}, {Action: "database.backup"}}}}}
	if err := m.served(ok); err != nil {
		t.Fatal(err)
	}
	bad := Procedure{Stages: []Stage{{Name: "Deploy", Steps: []Step{{Action: "backup.run"}, {Action: "compose.deploy"}}}}}
	if err := m.served(bad); err == nil || !strings.Contains(err.Error(), "compose.deploy") {
		t.Fatalf("compose.deploy accepted: %v", err)
	}
	targets := []Target{{ID: "1", Kind: "environment"}, {ID: "2", Kind: "stack"}, {ID: "3", Kind: "backup-policy"}, {ID: "4", Kind: "backup-repository"},
		{ID: "5", Kind: "database"}, {ID: "6", Kind: "action"}, {ID: "7", Kind: "plugin:x:y"}}
	var kept []string
	for _, tg := range m.servedTargets(targets) {
		kept = append(kept, tg.ID)
	}
	if strings.Join(kept, ",") != "3,4,5" {
		t.Fatalf("targets kept %v", kept)
	}
	full := &Module{}
	if err := full.served(bad); err != nil || len(full.servedTargets(targets)) != len(targets) {
		t.Fatalf("the full edition refused steps or targets: %v", err)
	}
}
