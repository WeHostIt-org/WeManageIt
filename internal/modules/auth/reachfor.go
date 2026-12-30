package auth

import (
	"context"
	"errors"
)

// SendInstanceMail sends a plain-text message through the instance's mail
// settings (the ones password resets use), for other modules' pages.
func (m *Module) SendInstanceMail(ctx context.Context, to, subject, body string) error {
	s, err := m.mailServer(ctx)
	if err != nil {
		return err
	}
	if s.Host == "" || m.SendMail == nil {
		return errors.New("no mail server is set up")
	}
	return m.SendMail(ctx, s, to, subject, body)
}

// HasMail says the instance's mail settings can send.
func (m *Module) HasMail(ctx context.Context) bool {
	s, err := m.mailServer(ctx)
	return err == nil && s.Configured && m.SendMail != nil
}

// HasRight reports whether a person holds a right, through their groups
// and role templates; administrators hold every right.
func (m *Module) HasRight(ctx context.Context, userID, right string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND kind NOT IN ('share','customer')`, userID).Scan(&role); err != nil {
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

// UserHoldsRight is HasRight for rights separated from administration, such
// as a plugin's (plugin API 11): when separation of duties is on, an
// administrator who is not a super administrator holds one only when it
// is granted to them.
func (m *Module) UserHoldsRight(ctx context.Context, userID, right string) bool {
	if !m.HasRight(ctx, userID, right) {
		return false
	}
	r, ok := rightOf(right)
	if !ok || !r.Separated || !m.accessSettings(ctx).SeparateDuties || m.isSuperAdmin(ctx, userID) {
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
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND kind NOT IN ('share','customer')`, userID).Scan(&role); err != nil {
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

// CanExecute reports whether a person may run things on one resource of a
// permission kind (a server an agent field of a plugin connection names),
// for checks made outside a request's own route. Outside resource mode
// operators and administrators execute; viewers do not.
func (m *Module) CanExecute(ctx context.Context, userID, kind, id string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND kind NOT IN ('share','customer')`, userID).Scan(&role); err != nil {
		return false
	}
	if role == "admin" {
		return true
	}
	policy := m.accessSettings(ctx)
	if policy.Mode != "resources" {
		return role == "operator"
	}
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return false
	}
	return m.permits(ctx, e, policy, target2(kind, id, "execute"))
}

// CanWrite reports whether a person may change one Server (environment),
// for routes a right opens: the gateway lets a right's holder through
// without the Server's own resource check, so the route asks this too.
// Outside resource mode operators and administrators write; anyone else
// writes where a permission grants it.
func (m *Module) CanWrite(ctx context.Context, userID, envID string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND kind NOT IN ('share','customer')`, userID).Scan(&role); err != nil {
		return false
	}
	if role == "admin" {
		return true
	}
	policy := m.accessSettings(ctx)
	if policy.Mode != "resources" && role == "operator" {
		return true
	}
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return false
	}
	return m.permits(ctx, e, policy, target2("server", envID, "write"))
}
