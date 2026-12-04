package procedures

import (
	"fmt"
	"strings"

	"wemanageit/internal/edition"
)

// In a standalone edition (docs/EDITIONS.md) Procedures offer only the steps
// of modules the edition serves: in WeRecoverIt, the backup steps and the
// Core database backup. A Procedure made in the full WeManageIt keeps its
// other steps in the database, but cannot be saved with them or run until
// Core runs an edition that serves them again.

// stepModules is the module each step (by its action) belongs to.
var stepModules = map[string]string{
	"git.sync": "git", "git.deploy": "git",
	"compose.validate": "stacks", "compose.deploy": "stacks", "compose.start": "stacks", "compose.stop": "stacks", "compose.down": "stacks",
	"image.pull": "containers", "image.updates": "updates", "vulnerability.scan": "vulnerabilities",
	"checkout.pull": "checkouts", "checkout.run": "checkouts",
	"build.run":       "builds",
	"database.backup": "backups",
	"backup.run":      "backuppolicies", "backup.restoretest": "backuppolicies", "backup.verify": "backuppolicies", "backup.replicate": "backuppolicies",
	"action.run": "actions",
}

// StepModule is the module a step's action belongs to: plugins for a
// plugin's step, "" for an unknown action.
func StepModule(action string) string {
	if strings.HasPrefix(action, "plugin:") {
		return "plugins"
	}
	return stepModules[action]
}

// stepServed reports whether the edition runs a step's action; a nil Serves
// (the full edition) runs every one.
func (m *Module) stepServed(action string) bool {
	return m.Serves == nil || m.Serves(StepModule(action))
}

// served refuses a Procedure with a step the edition does not run.
func (m *Module) served(p Procedure) error {
	for _, s := range p.Stages {
		for _, a := range s.Steps {
			if !m.stepServed(a.Action) {
				return fmt.Errorf("Stage %s: the %s step is not included in %s; remove it, or run the full WeManageIt", s.Name, a.Action, edition.Product())
			}
		}
	}
	return nil
}

// servedTargets keeps the targets of the steps the edition runs.
func (m *Module) servedTargets(targets []Target) []Target {
	if m.Serves == nil {
		return targets
	}
	kinds := map[string]bool{}
	for action := range stepModules {
		if m.stepServed(action) {
			kinds[actionKind(action)] = true
		}
	}
	out := []Target{}
	for _, t := range targets {
		if kinds[t.Kind] || (strings.HasPrefix(t.Kind, "plugin:") && m.Serves("plugins")) {
			out = append(out, t)
		}
	}
	return out
}
