package jobs

import (
	"context"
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
