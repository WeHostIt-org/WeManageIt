package tenancy

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/tenant"
)

// sessionLimit is a sign-in a tenant's session limit refuses. auth shows
// its words to the person.
type sessionLimit struct{ most int64 }

func (e sessionLimit) Error() string { return "the tenant's session limit is reached" }

func (e sessionLimit) SessionRefused() string {
	return fmt.Sprintf("Your tenant has reached its limit of %d signed-in sessions. Try again when someone has signed out, or ask a Tenant Owner", e.most)
}

// sessionRoom keeps each of the person's tenants within its limit of
// signed-in sessions (kind sessions), in the transaction that made session
// id. The person's own oldest other sessions make room first; when they
// have none the sign-in is refused, except an Owner's, who must always be
// able to come in and sort it out.
func (m *Module) sessionRoom(ctx context.Context, tx pgx.Tx, id string) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := tx.Query(ctx, `SELECT m.tenant_id,m.role='owner',m.user_id::text,wmi_quota_limit(m.tenant_id,'sessions','hard') FROM tenant_members m
 JOIN sessions s ON s.user_id=m.user_id JOIN tenants t ON t.id=m.tenant_id
 WHERE s.id=$1::uuid AND m.removed_at IS NULL AND m.tenant_id<>1 AND t.status<>'archived' AND wmi_quota_limit(m.tenant_id,'sessions','hard') IS NOT NULL ORDER BY 1`, id)
	if err != nil {
		return err
	}
	type limited struct {
		Tenant int64
		Owner  bool
		User   string
		Most   int64
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[limited])
	if err != nil {
		return err
	}
	kind, _ := KindOf("sessions")
	for _, l := range all {
		// Two sign-ins at once queue here, and the second counts the first.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(current_schema()||':wmi.quota:sessions:'||$1::bigint::text,0))`, l.Tenant); err != nil {
			return err
		}
		var used int64
		if err := tx.QueryRow(ctx, `SELECT `+kind.usedSQL("$1"), l.Tenant).Scan(&used); err != nil {
			return err
		}
		// A reseller and its customers share its limit.
		if most, err := hardLimit(ctx, tx, tenant.ID(l.Tenant), "sessions"); err != nil {
			return err
		} else if most != nil {
			l.Most = *most
		}
		if used <= l.Most {
			continue
		}
		tag, err := tx.Exec(ctx, `DELETE FROM sessions WHERE id IN (SELECT id FROM sessions WHERE user_id=$1::uuid AND id<>$2::uuid AND expires_at>now() ORDER BY created_at LIMIT $3)`, l.User, id, used-l.Most)
		if err != nil {
			return err
		}
		if used-tag.RowsAffected() > l.Most && !l.Owner {
			return sessionLimit{l.Most}
		}
	}
	return nil
}
