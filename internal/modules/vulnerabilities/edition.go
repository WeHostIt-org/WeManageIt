package vulnerabilities

import (
	"fmt"

	"wemanageit/internal/edition"
)

// What a standalone edition that runs vulnerability management without the
// rest of WeManageIt fixes (WeSecureIt, docs/WESECUREIT.md): findings are
// fixed by replacing containers' images (recreating a container with a
// newer, scanned image, or with a fresh pull of its tag) and by installing
// host packages through the agent (package upgrades and installs, kernel
// upgrades with their restarts). Everything else a plan of the full
// WeManageIt may do is refused, in plans, dry runs and runs:
//
//   - changes to saved Compose stacks and their redeploys (Stacks);
//   - merge requests to the Git repositories that own stacks (Git);
//   - app and plugin updates (plugins);
//   - running a saved image build (Builds);
//   - Procedures substituted for a step, which can run anything;
//   - the backup before each step, which needs backup policies.
//
// Plans the full WeManageIt made with such steps stay, and those steps are
// left to a person when they run here. Scans, findings, exceptions,
// priorities, reports, gates of deployments and the rest stay.

// product names the running app in messages: WeSecureIt in WeSecureIt,
// WeManageIt in the full edition.
func product() string { return edition.Product() }

// serves reports whether Core's edition serves a module; a nil Serves (the
// full edition) serves every module.
func (m *Module) serves(module string) bool { return m.Serves == nil || m.Serves(module) }

// fullFixes reports whether fixes may do everything a plan offers: only in
// the full edition. Standalone editions replace images and install host
// packages only.
func (m *Module) fullFixes() bool { return m.Serves == nil }

// changeModules are the modules each kind of change an update-image step
// makes needs; container and manual changes need none.
var changeModules = map[string][]string{
	"stack-pull": {"stacks"},
	"stack":      {"stacks"},
	"git":        {"stacks", "git"},
	"app":        {"plugins"},
	"plugin":     {"plugins"},
}

// changeNames name each kind of change in refusals.
var changeNames = map[string]string{
	"stack-pull": "Redeploying a saved stack",
	"stack":      "Changing a saved stack's Compose file",
	"git":        "Proposing the change to Git",
	"app":        "Running a plugin's app update",
	"plugin":     "Updating a plugin",
}

// fixesOnly is how a standalone edition fixes findings, for refusals.
func fixesOnly() string {
	return product() + " fixes findings by replacing containers' images and installing host packages"
}

// fixNotIncluded says why a plan step cannot run in this edition, or ""
// when it can. procedure is the Procedure substituted for the step, if any.
func (m *Module) fixNotIncluded(item PlanItem, procedure string) string {
	if m.fullFixes() {
		return ""
	}
	if procedure != "" {
		return procedureNotIncluded()
	}
	if item.Action == "rebuild" && !m.serves("builds") {
		return fmt.Sprintf("Running the build %s is not included in %s; %s. Run the build where it is managed, then scan again", firstNonEmpty(item.BuildName, item.BuildID), product(), fixesOnly())
	}
	for _, c := range item.Changes {
		for _, module := range changeModules[c.Kind] {
			if !m.serves(module) {
				return fmt.Sprintf("%s is not included in %s; %s. Do it by hand: %s", changeNames[c.Kind], product(), fixesOnly(), c.Detail)
			}
		}
	}
	return ""
}

// procedureNotIncluded is the answer to substituting a Procedure for a step
// outside the full edition.
func procedureNotIncluded() string {
	return "Procedure substitutions are not included in " + product() + "; " + fixesOnly()
}

// backupsIncluded reports whether remediation can require a recent backup
// of each server first (backup policies).
func (m *Module) backupsIncluded() bool { return m.serves("backuppolicies") }

// backupNotIncluded is the answer where the policy asks for a backup before
// each step but backup policies are left out.
func backupNotIncluded() string {
	return "Backups before each step are not included in " + product() + ": turn off Backup before each step under Policy, or run the fix in the full WeManageIt"
}

// stacksIncluded reports whether Compose projects can be redeployed as
// saved Stacks.
func (m *Module) stacksIncluded() bool { return m.serves("stacks") }
