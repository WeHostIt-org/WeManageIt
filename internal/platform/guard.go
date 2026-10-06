package platform

import (
	"context"
	"net/http"
)

// Guard reports who owns a resource that may only change through Git, or ""
// when manual changes are allowed. Kinds and keys follow Resource Sync
// ownership: repository (name), stack (environment ID/project) and deployment
// (environment ID/container name).
type Guard func(ctx context.Context, kind, key string) (string, error)

// Locked writes a 409 and returns true when guard refuses a manual change to
// any of the given kind/key pairs.
func Locked(w http.ResponseWriter, r *http.Request, guard Guard, pairs ...[2]string) bool {
	if guard == nil {
		return false
	}
	for _, p := range pairs {
		owner, err := guard(r.Context(), p[0], p[1])
		if err != nil {
			Error(w, 503, "Could not check Git-only locks")
			return true
		}
		if owner != "" {
			Error(w, 409, owner)
			return true
		}
	}
	return false
}
