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
		if err := m.RecordEvidence(r, "recovery", "iso27001", "A.5.30", "2026-Q4", "x", ""); !errors.Is(err, ErrEvidenceRole) {
			t.Errorf("%s: %v", name, err)
		}
	}
	op := httptest.NewRequest("POST", "/", nil).WithContext(platform.WithUser(context.Background(), platform.User{ID: "o", Username: "o", Role: "operator"}))
	if err := m.RecordEvidence(op, "recovery", "iso27001", "A.5.30", "2026-Q9", "x", ""); !errors.Is(err, ErrEvidence) {
		t.Errorf("a bad period: %v", err)
	}
	if err := m.RecordEvidence(op, "recovery", "iso27001", "A.5.30", "2026-Q4", "x", "http://example.com"); !errors.Is(err, ErrEvidence) {
		t.Errorf("a plain http link: %v", err)
	}
}

// Evidence another module recorded is found by its source mark, never by
// its text: evidence a person typed that starts like Recovery's is not
// Recovery's, and typing over Recovery's clears the mark.
func TestEvidenceIsFoundByItsSourceMark(t *testing.T) {
	m, _ := assessDB(t)
	ctx := context.Background()
	var framework, control string
	if err := m.DB.QueryRow(ctx, `SELECT framework_id,control FROM compliance_controls ORDER BY framework_id,control LIMIT 1`).Scan(&framework, &control); err != nil {
		t.Fatal(err)
	}
	op := httptest.NewRequest("POST", "/", nil).WithContext(platform.WithUser(ctx, platform.User{ID: "o", Username: "o", Role: "operator"}))
	if err := m.RecordEvidence(op, "recovery", framework, control, "2026-Q4", "Recovery report 2026-Q4: 2 drills", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := m.EvidenceFrom(ctx, "2026-Q4", "recovery"); err != nil || len(got) != 1 || got[0].Control != control {
		t.Fatalf("recorded by Recovery: %+v %v", got, err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_manual(framework_id,control,period,evidence,actor) VALUES($1,$2,'2026-Q3','Recovery report 2026-Q3: typed','p')`, framework, control); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.EvidenceFrom(ctx, "2026-Q3", "recovery"); len(got) != 0 {
		t.Fatalf("typed evidence counted as Recovery's: %+v", got)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE compliance_manual SET evidence='typed over',source='' WHERE period='2026-Q4'`); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.EvidenceFrom(ctx, "2026-Q4", "recovery"); len(got) != 0 {
		t.Fatalf("evidence typed over Recovery's: %+v", got)
	}
}
