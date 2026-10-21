package auth

import "context"

// Separated reports whether someone may use a right separated from
// administration: always while duties are not separated, and otherwise
// for super administrators and holders of the right. Modules that act
// outside the API catalog's operations check it themselves, such as
// approving a remediation plan through its approval.
func (m *Module) Separated(ctx context.Context, userID, right string) bool {
	if !m.accessSettings(ctx).SeparateDuties || m.isSuperAdmin(ctx, userID) {
		return true
	}
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return false
	}
	_, held := e.Rights[right]
	return held
}
