package auth

import "context"

// HasRight reports whether a person holds a right, through their groups
// and role templates; administrators hold every right.
func (m *Module) HasRight(ctx context.Context, userID, right string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&role); err != nil {
		return false
	}
	if role == "admin" {
		return true
	}
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return false
	}
	_, held := e.Rights[right]
	return held
}

// CanRead reports whether a person may read one resource of a permission
// kind, for checks made without their request (such as whether someone
// added to an incident can see what it names). Outside resource mode every
// active person reads everything their role shows.
func (m *Module) CanRead(ctx context.Context, userID, kind, id string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&role); err != nil {
		return false
	}
	policy := m.accessSettings(ctx)
	if role == "admin" || policy.Mode != "resources" || policy.Transparent {
		return true
	}
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return false
	}
	return m.permits(ctx, e, policy, target2(kind, id, "read"))
}
