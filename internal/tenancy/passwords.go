package tenancy

import (
	"context"

	"wemanageit/internal/platform/tenant"
)

// A tenant may ask its members for longer passwords than the platform does.
// People have one account and one password for every tenant, so the rule is
// kept at three places: a changed or reset password meets the strictest of
// the person's tenants; a new account made with an invitation meets that
// tenant's; and a password sign-in notes, per tenant, whether the password
// met the rule as it then stood (tenant_password_checks), which the gate
// reads on every request inside the tenant. The length itself is never
// kept. Raising the rule makes people sign in once more, so it can be
// checked; sign-ins through an identity provider are not held to it.

// policyColumns are the policy's rules added after TN2.
const policyColumns = `ALTER TABLE tenant_policies ADD COLUMN IF NOT EXISTS password_min integer NOT NULL DEFAULT 0 CHECK(password_min=0 OR password_min BETWEEN 12 AND 64),
 ADD COLUMN IF NOT EXISTS key_days integer NOT NULL DEFAULT 0 CHECK(key_days BETWEEN 0 AND 365),
 ADD COLUMN IF NOT EXISTS support_approval boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS tenant_password_checks(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 meets integer NOT NULL,
 checked_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,user_id))`

// PasswordUsed implements auth.TenantRules.
func (m *Module) PasswordUsed(ctx context.Context, userID string, n int) {
	if !uuidShape.MatchString(userID) {
		return
	}
	_, _ = m.DB.Exec(tenant.AsPlatform(ctx), `INSERT INTO tenant_password_checks(tenant_id,user_id,meets)
 SELECT p.tenant_id,x.user_id,CASE WHEN $2>=p.password_min THEN p.password_min ELSE -1 END
 FROM tenant_members x JOIN tenant_policies p ON p.tenant_id=x.tenant_id WHERE x.user_id=$1::uuid AND x.removed_at IS NULL AND p.password_min>0
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET meets=EXCLUDED.meets,checked_at=now()`, userID, n)
}

// PasswordMinimum implements auth.TenantRules.
func (m *Module) PasswordMinimum(ctx context.Context, userID string) int {
	var n int
	if uuidShape.MatchString(userID) {
		_ = m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT COALESCE(max(p.password_min),0) FROM tenant_members x JOIN tenant_policies p ON p.tenant_id=x.tenant_id
 JOIN tenants t ON t.id=x.tenant_id AND t.status IN ('active','suspended') WHERE x.user_id=$1::uuid AND x.removed_at IS NULL`, userID).Scan(&n)
	}
	return n
}

// KeyDays implements auth.TenantRules.
func (m *Module) KeyDays(ctx context.Context) int {
	var n int
	_ = m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT key_days FROM tenant_policies WHERE tenant_id=$1`, int64(tenant.Of(ctx))).Scan(&n)
	return n
}

// passwordRule is the password minimum of the tenant an invitation is for.
func (m *Module) passwordRule(ctx context.Context, token string) int {
	o, err := openInvitation(ctx, m.DB, token, false)
	if err != nil {
		return 0
	}
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT password_min FROM tenant_policies WHERE tenant_id=$1`, int64(o.tenant)).Scan(&n)
	return n
}
