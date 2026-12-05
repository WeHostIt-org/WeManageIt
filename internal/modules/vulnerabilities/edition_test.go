package vulnerabilities

import (
	"context"
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// TestFixesInWeSecureIt: a standalone edition replaces images and installs
// host packages; stack, Git, app, plugin and build changes and Procedure
// substitutions are left to a person. The full edition runs them all.
func TestFixesInWeSecureIt(t *testing.T) {
	edition.SetRunning(edition.MustGet(edition.Vulnerabilities))
	defer edition.SetRunning(edition.Edition{})
	app := &Module{Serves: edition.MustGet(edition.Vulnerabilities).Has}
	full := &Module{}
	steps := map[string]struct {
		item      PlanItem
		procedure string
		refused   bool
	}{
		"container":       {PlanItem{Action: "update-image", Changes: []PlanChange{{Kind: "container"}, {Kind: "manual"}}}, "", false},
		"fixed image":     {PlanItem{Action: "use-fixed-image"}, "", false},
		"fresh pull":      {PlanItem{Action: "rebuild-image"}, "", false},
		"host packages":   {PlanItem{Action: "install-packages", Kind: "host"}, "", false},
		"package upgrade": {PlanItem{Action: "upgrade-packages", Kind: "host"}, "", false},
		"kernel":          {PlanItem{Action: "kernel-upgrade", Kind: "host"}, "", false},
		"stack":           {PlanItem{Action: "update-image", Changes: []PlanChange{{Kind: "container"}, {Kind: "stack", Detail: "Change the stack"}}}, "", true},
		"stack pull":      {PlanItem{Action: "update-image", Changes: []PlanChange{{Kind: "stack-pull"}}}, "", true},
		"git":             {PlanItem{Action: "update-image", Changes: []PlanChange{{Kind: "git"}}}, "", true},
		"app":             {PlanItem{Action: "update-image", Changes: []PlanChange{{Kind: "app"}}}, "", true},
		"plugin":          {PlanItem{Action: "update-image", Changes: []PlanChange{{Kind: "plugin"}}}, "", true},
		"build":           {PlanItem{Action: "rebuild", BuildID: "b1", BuildName: "web"}, "", true},
		"procedure":       {PlanItem{Action: "install-packages", Kind: "host"}, "p1", true},
	}
	for name, s := range steps {
		why := app.fixNotIncluded(s.item, s.procedure)
		if (why != "") != s.refused {
			t.Errorf("%s: refused %q, want refused %v", name, why, s.refused)
		}
		if s.refused && !strings.Contains(why, "not included in WeSecureIt") {
			t.Errorf("%s: %q does not name WeSecureIt", name, why)
		}
		if why := full.fixNotIncluded(s.item, s.procedure); why != "" {
			t.Errorf("%s: the full edition refuses it: %q", name, why)
		}
	}
	// WMI_MODULES can add Stacks back: their changes then run.
	more, err := edition.MustGet(edition.Vulnerabilities).WithModules([]string{"stacks"})
	if err != nil {
		t.Fatal(err)
	}
	if why := (&Module{Serves: more.Has}).fixNotIncluded(steps["stack"].item, ""); why != "" {
		t.Errorf("stacks added: %q", why)
	}
	// Procedure substitutions stay with the full edition.
	if why := (&Module{Serves: more.Has}).fixNotIncluded(steps["procedure"].item, "p1"); why == "" {
		t.Error("a standalone edition took a Procedure substitution")
	}
}

// TestNoStacksInWeSecureIt: without Stacks no Compose project is a saved
// stack (the database is not asked), so its containers are left to a
// person, and backups before each step are not included.
func TestNoStacksInWeSecureIt(t *testing.T) {
	edition.SetRunning(edition.MustGet(edition.Vulnerabilities))
	defer edition.SetRunning(edition.Edition{})
	app := &Module{Serves: edition.MustGet(edition.Vulnerabilities).Has}
	if id := app.savedStack(context.Background(), "e1", "shop"); id != "" {
		t.Fatalf("saved stack %q", id)
	}
	if app.stacksIncluded() || app.backupsIncluded() || app.fullFixes() {
		t.Fatal("WeSecureIt includes Stacks, backups or every fix")
	}
	if got := unmanagedReason("shop"); got != "Managed outside WeSecureIt (Compose project shop)" {
		t.Fatalf("reason %q", got)
	}
	if !strings.Contains(backupNotIncluded(), "WeSecureIt") || !strings.Contains(procedureNotIncluded(), "WeSecureIt") {
		t.Fatal("refusals do not name WeSecureIt")
	}
	full := &Module{}
	if !full.stacksIncluded() || !full.backupsIncluded() || !full.fullFixes() {
		t.Fatal("the full edition leaves something out")
	}
}
