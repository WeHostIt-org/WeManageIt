package workspaces

import (
	"context"
	"net/http"

	"wemanageit/internal/platform"
)

// A request raised by a workspace role runs as an instance administrator
// (see auth's serveAs), so Role and ItemLevel would answer owner and 3 for
// it. Handlers that take a workspace or an item from the body check the
// caller's own access with these instead.

// Caller is the request's user with their own role: a delegated request
// carries the role it was raised from.
func Caller(ctx context.Context) platform.User {
	u := platform.ContextUser(ctx)
	if d, ok := platform.DelegationFrom(ctx); ok {
		u.Role = d.Role
	}
	return u
}

// Delegated reports whether a request runs with a role it was raised to.
func Delegated(ctx context.Context) bool {
	_, ok := platform.DelegationFrom(ctx)
	return ok
}

// CallerRole is the caller's own role in a workspace.
func CallerRole(ctx context.Context, db querier, workspaceID string) string {
	return Role(ctx, db, workspaceID, Caller(ctx))
}

// CallerDevelops reports whether the caller may edit in a workspace:
// instance administrators, and its admins and developers.
func CallerDevelops(ctx context.Context, db querier, workspaceID string) bool {
	switch CallerRole(ctx, db, workspaceID) {
	case "owner", "admin", "developer":
		return true
	}
	return false
}

// CallerItemLevel is the caller's own level on a workspace item.
func CallerItemLevel(ctx context.Context, db querier, kind, id string) (int, bool) {
	return ItemLevel(ctx, db, Caller(ctx), kind, id)
}

// RequireDeveloper writes 403 unless the caller develops in a workspace.
func RequireDeveloper(w http.ResponseWriter, r *http.Request, db querier, workspaceID string) bool {
	if CallerDevelops(r.Context(), db, workspaceID) {
		return true
	}
	platform.Error(w, 403, "You need the developer role in that workspace")
	return false
}
