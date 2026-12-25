package stacks

import (
	"context"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestSharedValuesOwnAdmin: the values of the whole installation are for
// its administrators, not for whom a request was raised to one.
func TestSharedValuesOwnAdmin(t *testing.T) {
	admin := platform.WithUser(context.Background(), platform.User{ID: "a", Username: "dana", Role: "admin"})
	for name, c := range map[string]struct {
		ctx context.Context
		ok  bool
	}{
		"an administrator":          {admin, true},
		"an operator":               {platform.WithUser(context.Background(), platform.User{ID: "o", Role: "operator"}), false},
		"raised to administrator":   {platform.WithDelegation(admin, platform.Delegation{Grant: "right:x", Role: "operator"}), false},
		"raised, by nothing named":  {platform.WithDelegation(admin, platform.Delegation{Role: "admin"}), false},
		"an AI client":              {platform.WithAIPrincipal(admin, platform.AIPrincipal{}), false},
		"a tenant's administrator":  {tenant.With(admin, 7), false},
		"an administrator, renamed": {platform.WithDelegation(admin, platform.Delegation{Grant: "right:x", Role: "admin"}), true},
	} {
		w := httptest.NewRecorder()
		if got := ownAdmin(w, httptest.NewRequest("GET", "/api/shared-values", nil).WithContext(c.ctx)); got != c.ok || !got && w.Code != 403 {
			t.Errorf("%s: %v, status %d", name, got, w.Code)
		}
	}
}
