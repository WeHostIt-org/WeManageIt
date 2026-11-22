package jobs

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"

	"wemanageit/internal/platform"
)

// Executions of an admin-only kind are hidden from everyone but instance
// administrators acting as themselves: an operator with a right such as
// deployment.operate, or someone raised to administrator, gets 404.
func TestAdminOnlyKinds(t *testing.T) {
	m := &Module{}
	m.AdminOnly("test.private")
	admin := platform.WithUser(context.Background(), platform.User{ID: "u1", Role: "admin"})
	raised := platform.WithDelegation(admin, platform.Delegation{Grant: "right:deployment.operate", Role: "operator"})
	operator := platform.WithUser(context.Background(), platform.User{ID: "u2", Role: "operator"})
	if !Visible(admin, "test.private") || Visible(raised, "test.private") || Visible(operator, "test.private") {
		t.Error("an admin-only kind")
	}
	if !Visible(raised, "action") || !Visible(operator, "action") {
		t.Error("other kinds are hidden")
	}
	if len(hiddenKinds(admin)) != 0 || !slices.Contains(hiddenKinds(raised), "test.private") {
		t.Error("listing filter")
	}
	w := httptest.NewRecorder()
	if !hidden(w, httptest.NewRequest("GET", "/api/jobs/x", nil).WithContext(raised), "test.private") || w.Code != 404 {
		t.Errorf("answered %d", w.Code)
	}
	w = httptest.NewRecorder()
	if hidden(w, httptest.NewRequest("GET", "/api/jobs/x", nil).WithContext(admin), "test.private") {
		t.Error("hidden from an instance administrator")
	}
}
