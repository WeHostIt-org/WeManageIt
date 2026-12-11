package auth

import "testing"

// TestRightScopes fails when a right has no tenancy scope, or a scope
// names a right that no longer exists (docs/TENANCY.md, "Rights").
func TestRightScopes(t *testing.T) {
	known := map[string]bool{}
	for _, r := range Rights {
		known[r.Name] = true
		s, ok := rightScopes[r.Name]
		if !ok {
			t.Errorf("right %s has no tenancy scope: add it to rightScopes in tenancyscope.go and the Rights table in docs/TENANCY.md", r.Name)
			continue
		}
		if s != PlatformOnly && s != TenantSafe {
			t.Errorf("right %s has unknown scope %q", r.Name, s)
		}
	}
	for name := range rightScopes {
		if !known[name] {
			t.Errorf("rightScopes names %s, which is not a right", name)
		}
	}
	if ScopeOf("no.such") != PlatformOnly {
		t.Error("an unknown right is not platform-only")
	}
}

// TestTenantRoleRights: every tenant role is listed and holds only rights
// that exist and are tenant-safe; owners hold what admins hold, and admins
// what operators hold.
func TestTenantRoleRights(t *testing.T) {
	order := []string{"owner", "admin", "operator", "billing", "viewer"}
	if len(TenantRoleRights) != len(order) {
		t.Fatalf("tenant roles %v", TenantRoleRights)
	}
	for _, role := range order {
		rights, ok := TenantRoleRights[role]
		if !ok {
			t.Fatalf("tenant role %s has no rights entry", role)
		}
		for _, r := range rights {
			if _, known := rightScopes[r]; !known {
				t.Errorf("%s holds %s, which is not a right", role, r)
			}
			if ScopeOf(r) != TenantSafe {
				t.Errorf("%s holds %s, which is platform-only", role, r)
			}
		}
	}
	for _, pair := range [][2]string{{"owner", "admin"}, {"admin", "operator"}} {
		for _, r := range TenantRoleRights[pair[1]] {
			found := false
			for _, h := range TenantRoleRights[pair[0]] {
				found = found || h == r
			}
			if !found {
				t.Errorf("%s holds %s but %s does not", pair[1], r, pair[0])
			}
		}
	}
}
