package compliance

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// Evidence another module records follows Compliance's rule: an operator
// or administrator, by their own role, not one a right raised.
func TestRecordEvidenceNeedsAnOperator(t *testing.T) {
	m := &Module{}
	for name, ctx := range map[string]context.Context{
		"viewer": platform.WithUser(context.Background(), platform.User{ID: "v", Username: "v", Role: "viewer"}),
		"raised": platform.WithDelegation(platform.WithUser(context.Background(), platform.User{ID: "v", Username: "v", Role: "admin"}),
			platform.Delegation{Grant: "recovery.view", Role: "viewer"}),
	} {
		r := httptest.NewRequest("POST", "/", nil).WithContext(ctx)
		if err := m.RecordEvidence(r, "iso27001", "A.5.30", "2026-Q4", "x", ""); !errors.Is(err, ErrEvidenceRole) {
			t.Errorf("%s: %v", name, err)
		}
	}
	op := httptest.NewRequest("POST", "/", nil).WithContext(platform.WithUser(context.Background(), platform.User{ID: "o", Username: "o", Role: "operator"}))
	if err := m.RecordEvidence(op, "iso27001", "A.5.30", "2026-Q9", "x", ""); !errors.Is(err, ErrEvidence) {
		t.Errorf("a bad period: %v", err)
	}
	if err := m.RecordEvidence(op, "iso27001", "A.5.30", "2026-Q4", "x", "http://example.com"); !errors.Is(err, ErrEvidence) {
		t.Errorf("a plain http link: %v", err)
	}
}
