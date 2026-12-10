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
