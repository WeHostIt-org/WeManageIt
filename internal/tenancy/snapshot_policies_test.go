package tenancy

import (
	"testing"

	"wemanageit/internal/backup"
)

// TestSnapshotsKnowTenantPolicies: snapshots accept only the policies this
// package puts back on every start (backup.TenancyPolicies); a policy name
// added here and not there would make every snapshot fail.
func TestSnapshotsKnowTenantPolicies(t *testing.T) {
	for _, class := range []Class{Platform, Tenant, Shared} {
		for _, mode := range []Mode{Off, Audit, Enforce} {
			for _, name := range policyNames(class, mode) {
				if !backup.TenancyPolicies[name] {
					t.Errorf("policy %s (%s, %s) is not in backup.TenancyPolicies", name, class, mode)
				}
				if policySQL("t", name) == "" {
					t.Errorf("policy %s has no definition", name)
				}
			}
		}
	}
}
