package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"wemanageit/internal/platform"
)

// Some kinds of execution are for instance administrators only, whatever
// lets someone else reach the Executions API (a right such as
// deployment.operate, or a workspace role, raised to administrator): their
// output, details, events and cancellation (Scripts on Server hosts).

var adminOnly sync.Map

// AdminOnly makes a kind of execution readable and cancellable only by
// instance administrators acting as themselves.
func (m *Module) AdminOnly(kind string) { adminOnly.Store(kind, true) }

// AdminOnlyKinds lists the kinds AdminOnly restricts.
func AdminOnlyKinds() []string {
	out := []string{}
	adminOnly.Range(func(k, _ any) bool {
		out = append(out, k.(string))
		return true
	})
	return out
}

// InstanceAdmin reports whether ctx is an instance administrator acting as
// themselves, not raised by a right or workspace role.
func InstanceAdmin(ctx context.Context) bool {
	_, delegated := platform.DelegationFrom(ctx)
	return platform.ContextUser(ctx).Role == "admin" && !delegated
}

// cancelGuards decide, per kind, whether an execution may still be
// cancelled (an infrastructure apply that has started may not).
var cancelGuards sync.Map

// ErrNotCancellable is an execution its kind will not let be cancelled now.
var ErrNotCancellable = errors.New("This execution cannot be stopped now")

// GuardCancel lets a kind refuse cancelling one of its executions: guard
// returns an error saying why. It is asked through every route that
// cancels, the Executions API included.
func (m *Module) GuardCancel(kind string, guard func(ctx context.Context, j Job) error) {
	cancelGuards.Store(kind, guard)
}

func cancelGuard(ctx context.Context, j Job) error {
	g, ok := cancelGuards.Load(j.Kind)
	if !ok {
		return nil
	}
	if err := g.(func(context.Context, Job) error)(ctx, j); err != nil {
		return fmt.Errorf("%w: %s", ErrNotCancellable, err.Error())
	}
	return nil
}

// IsAdminOnly reports whether AdminOnly restricts a kind.
func IsAdminOnly(kind string) bool { _, ok := adminOnly.Load(kind); return ok }

// Visible reports whether ctx may see or cancel an execution of kind.
func Visible(ctx context.Context, kind string) bool {
	if _, ok := adminOnly.Load(kind); !ok {
		return true
	}
	return InstanceAdmin(ctx)
}

// hidden answers 404 for an execution ctx may not see, as if it did not
// exist; it reports whether it answered.
func hidden(w http.ResponseWriter, r *http.Request, kind string) bool {
	if Visible(r.Context(), kind) {
		return false
	}
	platform.Error(w, 404, "Execution unavailable")
	return true
}
