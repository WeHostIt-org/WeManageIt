package approvals

import (
	"context"
	"testing"

	"wemanageit/internal/platform"
)

// TestKindHidden: a kind's own visibility check holds for administrators
// too (Work approvals list only for people who may browse the issue).
func TestKindHidden(t *testing.T) {
	m := &Module{}
	m.RegisterKind("work", Kind{Hidden: func(_ context.Context, _ Approval, u platform.User) bool { return u.ID != "allowed" }})
	admin := platform.User{ID: "someone", Role: "admin"}
	if !m.hidden(context.Background(), Approval{Kind: "work"}, admin) {
		t.Fatal("an administrator sees a hidden work approval")
	}
	if m.hidden(context.Background(), Approval{Kind: "work"}, platform.User{ID: "allowed", Role: "operator"}) {
		t.Fatal("the kind's check is not used")
	}
	if m.hidden(context.Background(), Approval{Kind: "flow"}, admin) {
		t.Fatal("other kinds change")
	}
}
