package remote

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// AccessReview is one standing Connect or Watch grant as an access review
// shows it: when it was last confirmed and last used.
type AccessReview struct {
	Access
	ReviewedAt *time.Time `json:"reviewedAt,omitempty"`
	ReviewedBy string     `json:"reviewedBy,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	// Due: not confirmed within the review period. Unused: not used to
	// open a connection within it (Connect grants only).
	Due    bool `json:"due"`
	Unused bool `json:"unused"`
}

// Reviews is the access review page: standing grants, and break-glass
// uses that wait for a review.
type Reviews struct {
	ReviewDays int             `json:"reviewDays"`
	Grants     []AccessReview  `json:"grants"`
	BreakGlass []AccessRequest `json:"breakGlass"`
}

func (m *Module) listReviews(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	set, err := m.accessSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load access reviews")
		return
	}
	t := int64(tenant.Of(ctx))
	since := m.now().Add(-time.Duration(set.ReviewDays) * 24 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.scope,a.scope_id,a.principal,a.access,a.created_by,a.created_at,a.reviewed_at,a.reviewed_by,a.last_used_at,a.use_tracked_since,
 CASE WHEN a.scope='folder' AND a.scope_id='servers' THEN 'Servers'
  WHEN a.scope='folder' THEN COALESCE((SELECT f.name FROM remote_connection_folders f WHERE f.id::text=a.scope_id),'')
  ELSE COALESCE((SELECT c.name FROM remote_connections c WHERE c.id::text=a.scope_id),'') END
 FROM remote_connection_access a WHERE a.tenant_id=$1 ORDER BY COALESCE(a.reviewed_at,a.created_at),a.id LIMIT 2000`, t)
	if err != nil {
		platform.Error(w, 500, "Could not load access reviews")
		return
	}
	out := Reviews{ReviewDays: set.ReviewDays, Grants: []AccessReview{}, BreakGlass: []AccessRequest{}}
	principals := []string{}
	for rows.Next() {
		var a AccessReview
		var tracked time.Time
		if err = rows.Scan(&a.ID, &a.Scope, &a.ScopeID, &a.Principal, &a.Right, &a.CreatedBy, &a.CreatedAt, &a.ReviewedAt, &a.ReviewedBy, &a.LastUsedAt, &tracked, &a.ScopeName); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load access reviews")
			return
		}
		confirmed := a.CreatedAt
		if a.ReviewedAt != nil {
			confirmed = *a.ReviewedAt
		}
		a.Due = confirmed.Before(since)
		// Unused only when use was recorded for the whole period: grants
		// older than the recording of use are not called unused for the
		// time before it.
		a.Unused = a.Right == "connect" && a.CreatedAt.Before(since) && tracked.Before(since) && (a.LastUsedAt == nil || a.LastUsedAt.Before(since))
		out.Grants = append(out.Grants, a)
		principals = append(principals, a.Principal)
	}
	rows.Close()
	names := m.principalNames(ctx, principals)
	servers, _, _ := m.agentServers(ctx)
	for i := range out.Grants {
		out.Grants[i].Name = names[out.Grants[i].Principal]
		if envID, ok := strings.CutPrefix(out.Grants[i].ScopeID, inventoryPrefix); ok && out.Grants[i].Scope == "connection" {
			out.Grants[i].ScopeName = servers[envID].Name
		}
	}
	u := person(r)
	brows, err := m.DB.Query(ctx, `SELECT `+requestColumns+` FROM remote_access_requests q WHERE q.tenant_id=$1 AND q.review_state='pending' ORDER BY q.created_at LIMIT 500`, t)
	if err != nil {
		platform.Error(w, 500, "Could not load access reviews")
		return
	}
	defer brows.Close()
	for brows.Next() {
		q, err := scanRequest(brows)
		if err != nil {
			platform.Error(w, 500, "Could not load access reviews")
			return
		}
		q.CanReview = q.UserID != u.ID
		q.CanRevoke = q.Active
		out.BreakGlass = append(out.BreakGlass, q)
	}
	platform.JSON(w, 200, out)
}

// confirmAccess records that an administrator reviewed a standing grant
// and keeps it.
func (m *Module) confirmAccess(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not confirm the access")
		return
	}
	defer tx.Rollback(ctx)
	var in AccessInput
	err = tx.QueryRow(ctx, `UPDATE remote_connection_access SET reviewed_at=now(),reviewed_by=$3 WHERE id::text=$1 AND tenant_id=$2 RETURNING scope,scope_id,principal,access`,
		r.PathValue("id"), int64(tenant.Of(ctx)), platform.CurrentUser(r).Username).Scan(&in.Scope, &in.ScopeID, &in.Principal, &in.Right)
	if err != nil {
		platform.Error(w, 404, "Access not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.access.review", "remote-access:"+r.PathValue("id"), "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not confirm the access")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// used marks the standing Connect grants that let a person open a
// connection as used now, for access reviews.
func (m *Module) used(ctx context.Context, u platform.User, connection string) {
	c, err := m.one(ctx, connection)
	if err != nil {
		return
	}
	principals, err := m.principalsOf(ctx, u.ID)
	if err != nil {
		return
	}
	folders := []string{}
	if c.FolderID == ServersFolder || isInventory(c.ID) {
		folders = append(folders, ServersFolder)
	} else if all, err := m.folders(ctx); err == nil {
		folders = ancestors(all, c.FolderID)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE remote_connection_access SET last_used_at=$5 WHERE tenant_id=$1 AND access='connect' AND principal=ANY($2)
 AND (scope='connection' AND scope_id=$3 OR scope='folder' AND scope_id=ANY($4))`, int64(tenant.Of(ctx)), principals, c.ID, folders, m.now()); err != nil {
		slog.WarnContext(ctx, "Remote Access: could not note a grant's use", "error", err)
	}
}
