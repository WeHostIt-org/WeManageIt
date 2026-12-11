package tenancy

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Support access lets a member of platform staff enter one tenant for a
// limited time (15 minutes to 8 hours) as a viewer, with a reason (grants
// made as admin before phase TN3 act as viewers too). It needs the tenants.support right, a browser session with a
// fresh sign-in, and is recorded in the platform's trail and in the
// tenant's own, where its members see who entered, why and until when.
// It ends at its expiry, when the person ends it, or when the tenant is
// archived; the gate reads it on every request.

// SupportInput starts support access.
type SupportInput struct {
	Role    string `json:"role"`
	Reason  string `json:"reason"`
	Minutes int    `json:"minutes"`
}

func (m *Module) StartSupport(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.support") || !m.stepUp(w, r, true) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in SupportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// Support access sees what a viewer sees (phase TN3); the field stays
	// so clients that send "viewer" keep working.
	if in.Role == "" {
		in.Role = "viewer"
	}
	if in.Role != "viewer" {
		platform.Error(w, 400, "Support access is as a viewer")
		return
	}
	reason, okText := cleanText(in.Reason, 500)
	if !okText || len(reason) < 5 {
		platform.Error(w, 400, "Give a reason of 5 to 500 characters on one line")
		return
	}
	if in.Minutes == 0 {
		in.Minutes = 60
	}
	if in.Minutes < 15 || in.Minutes > 480 {
		platform.Error(w, 400, "Support access lasts 15 to 480 minutes")
		return
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT status FROM tenants WHERE id=$1 AND id<>1 FOR SHARE`, int64(id)).Scan(&status); err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	if status != "active" && status != "suspended" {
		platform.Error(w, 409, "This tenant is "+status)
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE tenant_support_access SET ended_at=now(),ended_by=$3 WHERE tenant_id=$1 AND user_id=$2::uuid AND ended_at IS NULL`, int64(id), u.ID, u.Username+" (replaced)"); err != nil {
		platform.Error(w, 500, "Could not start support access")
		return
	}
	g := SupportGrant{ID: platform.ID(), Reason: reason}
	if err := tx.QueryRow(r.Context(), `INSERT INTO tenant_support_access(id,tenant_id,user_id,role,reason,expires_at) VALUES($1,$2,$3::uuid,$4,$5,now()+make_interval(mins=>$6)) RETURNING expires_at`,
		g.ID, int64(id), u.ID, in.Role, reason, in.Minutes).Scan(&g.ExpiresAt); err != nil {
		platform.Error(w, 500, "Could not start support access")
		return
	}
	details := map[string]any{"role": in.Role, "reason": reason, "until": g.ExpiresAt.UTC().Format(time.RFC3339)}
	if err := both(r.Context(), tx, id, platform.Entry(r, "tenancy.support.start", g.ID, "success", details)); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not start support access")
		return
	}
	platform.JSON(w, 201, g)
}

// endSupport ends the person's own support access grant.
func (m *Module) EndSupport(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	if !uuidShape.MatchString(id) || !uuidShape.MatchString(u.ID) {
		platform.Error(w, 404, "Support access not found")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var to int64
	if err := tx.QueryRow(r.Context(), `UPDATE tenant_support_access SET ended_at=now(),ended_by=$3 WHERE id=$1::uuid AND user_id=$2::uuid AND ended_at IS NULL RETURNING tenant_id`, id, u.ID, u.Username).Scan(&to); err != nil {
		platform.Error(w, 404, "Support access not found")
		return
	}
	if m.SessionID != nil {
		if s := m.SessionID(r.Context()); uuidShape.MatchString(s) {
			_, _ = tx.Exec(r.Context(), `DELETE FROM tenant_sessions WHERE session_id=$1::uuid AND tenant_id=$2`, s, to)
		}
	}
	if err := both(r.Context(), tx, tenant.ID(to), platform.Entry(r, "tenancy.support.end", id, "success", nil)); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not end support access")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// exportTenant downloads what TN2 keeps about a tenant: its record,
// members, invitations (never their tokens), security policy, support
// access and activity. The data of its servers and stacks joins the
// export as their modules are scoped by tenant (TN3, TN7).
func (m *Module) ExportTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	t, err := m.tenantByID(ctx, m.DB, id)
	if err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	out := map[string]any{"format": "wemanageit.tenant/1", "exportedAt": time.Now().UTC(), "tenant": t}
	collect := func(name, sql string) bool {
		rows, err := m.DB.Query(ctx, `SELECT COALESCE(json_agg(x),'[]'::json) FROM (`+sql+`) x`, int64(id))
		if err != nil {
			platform.Error(w, 500, "Could not export the tenant")
			return false
		}
		defer rows.Close()
		var raw []byte
		for rows.Next() {
			if err := rows.Scan(&raw); err != nil {
				platform.Error(w, 500, "Could not export the tenant")
				return false
			}
		}
		if rows.Err() != nil {
			platform.Error(w, 500, "Could not export the tenant")
			return false
		}
		out[name] = json.RawMessage(raw)
		return true
	}
	if !collect("members", `SELECT u.username,u.display_name AS "displayName",x.role,x.added_by AS "addedBy",x.added_at AS "addedAt",x.removed_at AS "removedAt",x.removed_by AS "removedBy" FROM tenant_members x JOIN users u ON u.id=x.user_id WHERE x.tenant_id=$1 ORDER BY x.added_at`) ||
		!collect("invitations", `SELECT id,role,note,created_by AS "createdBy",created_at AS "createdAt",expires_at AS "expiresAt",accepted_at AS "acceptedAt",revoked_at AS "revokedAt" FROM tenant_invitations WHERE tenant_id=$1 ORDER BY created_at`) ||
		!collect("policy", `SELECT mfa_required AS "mfaRequired",session_hours AS "sessionHours",ip_allow AS "ipAllow",updated_at AS "updatedAt",updated_by AS "updatedBy" FROM tenant_policies WHERE tenant_id=$1`) ||
		!collect("supportAccess", `SELECT s.id,u.username,s.role,s.reason,s.started_at AS "startedAt",s.expires_at AS "expiresAt",s.ended_at AS "endedAt" FROM tenant_support_access s JOIN users u ON u.id=s.user_id WHERE s.tenant_id=$1 ORDER BY s.started_at`) ||
		!collect("activity", `SELECT id,created_at AS "at",actor,action,resource,outcome,details FROM audit WHERE tenant_id=$1 AND tenant_id<>1 ORDER BY id`) {
		return
	}
	if err := both(ctx, m.DB, id, platform.Entry(r, "tenancy.tenant.export", strconv.FormatInt(int64(id), 10), "success", nil)); err != nil {
		platform.Error(w, 500, "Could not export the tenant")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="tenant-`+t.Slug+`.json"`)
	platform.JSON(w, 200, out)
}
