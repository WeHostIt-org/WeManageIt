package backuppolicies

import (
	"context"
	"encoding/json"
	"fmt"

	"wemanageit/internal/edition"
)

// What a standalone edition that runs backup policies without the rest of
// WeManageIt leaves out (WeRecoverIt, docs/WERECOVERIT.md):
//
//   - the backup gate before updates, which only image updates, vulnerability
//     fixes, host and Proxmox package updates consult: without any of those
//     it cannot be changed or asked;
//   - new references to shared values (Shared configuration belongs to
//     Stacks): repositories keep those they already use, which still
//     resolve, but cannot take others.
//
// Policies, repositories, snapshots, restores, recovery of containers and
// machines, restore tests, replication and Core's own database stay.

// product names the running app in messages: WeRecoverIt in WeRecoverIt,
// WeManageIt in the full edition.
func product() string { return edition.Product() }

// repositoryRemoved is the answer about a snapshot whose repository was
// removed from Core's list; to says what adding it again allows.
func repositoryRemoved(to string) string {
	return "This snapshot's repository was removed from " + product() + "; add it again with its password to " + to
}

// serves reports whether Core's edition serves a module; a nil Serves (the
// full edition) serves every module.
func (m *Module) serves(module string) bool { return m.Serves == nil || m.Serves(module) }

// gateModules are the modules whose changes consult the backup gate.
var gateModules = []string{"updates", "vulnerabilities", "hosts", "proxmox"}

// GateIncluded reports whether anything in the edition consults the backup
// gate before updates.
func (m *Module) GateIncluded() bool {
	for _, module := range gateModules {
		if m.serves(module) {
			return true
		}
	}
	return false
}

// gateNotIncluded is the answer to changing or asking the gate where nothing
// consults it.
func gateNotIncluded() string {
	return "The backup gate before updates is not included in " + edition.Product() +
		": it holds up image updates and vulnerability fixes, which the full WeManageIt runs"
}

// sharedIncluded reports whether repositories may take new shared values.
func (m *Module) sharedIncluded() bool { return m.serves("stacks") }

// keepShared refuses shared values a repository (id, empty for a new one)
// does not already use, where Shared configuration is left out.
func (m *Module) keepShared(ctx context.Context, id string, in RepositoryInput) error {
	if m.sharedIncluded() || (in.PasswordSecret == "" && len(in.SharedEnv) == 0) {
		return nil
	}
	var secret string
	var raw []byte
	saved := map[string]string{}
	if id != "" {
		if m.DB.QueryRow(ctx, `SELECT password_secret,shared_env FROM backup_repositories WHERE id::text=$1`, id).Scan(&secret, &raw) == nil {
			_ = json.Unmarshal(raw, &saved)
		}
	}
	return sharedAllowed(secret, saved, in)
}

// sharedAllowed is keepShared's rule: the password and each variable may
// keep the shared value they had, and take no other.
func sharedAllowed(secret string, saved map[string]string, in RepositoryInput) error {
	notIncluded := func(what string) error {
		return fmt.Errorf("Shared values are not included in %s: type the %s here instead", edition.Product(), what)
	}
	if in.PasswordSecret != "" && in.PasswordSecret != secret {
		return notIncluded("password")
	}
	for k, v := range in.SharedEnv {
		if saved[k] != v {
			return notIncluded(k)
		}
	}
	return nil
}
