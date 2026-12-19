package remote

import (
	"context"
	"net/http"
	"time"

	"wemanageit/internal/modules/teleport"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Teleport sessions (docs/REMOTE-ACCESS.md, "Teleport sessions"): the
// Sessions page lists the sessions of connected Teleport clusters beside
// Core's own, as the clusters' audit logs report them. They run in
// Teleport, under Teleport's own recording and controls, and replay in
// Teleport's player; Core does not import their recordings, which are in
// Teleport's own format.

// TeleportSessions lists Teleport sessions (teleport.Module.RecentSessions).
type TeleportSessions func(ctx context.Context, before time.Time, live bool, limit int) ([]teleport.SessionSummary, error)

// listTeleportSessions answers GET /api/remote/teleport-sessions:
// administrators of the platform organisation only, since Teleport
// clusters are the installation's, not a tenant's.
func (m *Module) listTeleportSessions(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) || tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 404, "Not found")
		return
	}
	if m.Teleport == nil {
		platform.JSON(w, 200, []teleport.SessionSummary{})
		return
	}
	var before time.Time
	if t, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("before")); err == nil {
		before = t
	}
	list, err := m.Teleport(r.Context(), before, r.URL.Query().Get("state") == "live", pageLimit(r))
	if err != nil {
		platform.Error(w, 500, "Could not load Teleport sessions")
		return
	}
	if list == nil {
		list = []teleport.SessionSummary{}
	}
	platform.JSON(w, 200, list)
}
