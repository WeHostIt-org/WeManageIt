package auth

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// Identity administration "never grants rights its holder does not have".
// A holder who is not an administrator acts through a request raised to
// administrator (a delegation), so the handlers would let them hand out
// anything. These checks keep what they grant, on any principal, within
// what they hold themselves, and treat service accounts they own as
// their own principals (see checkPrincipal).

var errNotHeld = errors.New("You can only grant rights and permissions you hold yourself")

// mayHandOut refuses a delegated caller rights or grants they do not hold.
// Administrators acting as themselves and super administrators hand out
// anything (separated rights keep their own checks).
func (m *Module) mayHandOut(r *http.Request, rights []string, grants []Grant) error {
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	if !delegated(r) || m.isSuperAdmin(ctx, actor.ID) {
		return nil
	}
	e, err := m.effectiveFor(ctx, actor.ID)
	if err != nil {
		return err
	}
	return holdsAll(e, rights, grants)
}

// holdsAll reports errNotHeld unless e holds every right and covers every
// grant.
func holdsAll(e effective, rights []string, grants []Grant) error {
	for _, name := range rights {
		if _, ok := e.Rights[name]; !ok {
			return errNotHeld
		}
	}
	for _, g := range grants {
		if !holdsGrant(e, g) {
			return errNotHeld
		}
	}
	return nil
}

// holdsGrant reports whether one of e's grants covers g: the same kind, a
// target that is every resource ("*") or the same target, at least its
// level, and all of its specific permissions.
func holdsGrant(e effective, g Grant) bool {
	for _, have := range e.Grants {
		if have.Kind != g.Kind || levelRank(have.Level) < levelRank(g.Level) {
			continue
		}
		if have.Target != "*" && !strings.EqualFold(have.Target, g.Target) {
			continue
		}
		covered := true
		for _, s := range g.Specific {
			covered = covered && slices.Contains(have.Specific, s)
		}
		if covered {
			return true
		}
	}
	return false
}

// withinRunCaps reports whether every one of a run's caps (the code's
// authors other than the runner, carried in the context from its token)
// could make this request themselves, with the same body (H-3). The
// runner's own access is checked as usual after. authorize calls it for
// every request, the in-process ones included.
func (m *Module) withinRunCaps(r *http.Request) bool {
	caps := platform.RunCapsFrom(r.Context())
	if len(caps) == 0 {
		return true
	}
	body := rawBody(r)
	for _, id := range caps {
		if !m.UserCan(r.Context(), id, r.Method, r.URL.Path, body) {
			return false
		}
	}
	return true
}

// accountWithin refuses a delegated caller a service account (to create,
// change or mint a key for) whose role is above their own, or whose
// rights and grants they do not hold.
func (m *Module) accountWithin(ctx context.Context, r *http.Request, accountID, role string) error {
	actor := platform.CurrentUser(r)
	d, ok := platform.DelegationFrom(ctx)
	if !ok || m.isSuperAdmin(ctx, actor.ID) {
		return nil
	}
	if roleRank(role) > roleRank(d.Role) {
		return errors.New("You can only give a service account a role up to your own")
	}
	if accountID == "" {
		return nil
	}
	account, err := m.effectiveFor(ctx, accountID)
	if err != nil {
		return err
	}
	rights := []string{}
	for name := range account.Rights {
		rights = append(rights, name)
	}
	grants := []Grant{}
	for _, g := range account.Grants {
		grants = append(grants, g.Grant)
	}
	return m.mayHandOut(r, rights, grants)
}
