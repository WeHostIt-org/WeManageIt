package tenancy

import (
	"context"

	"wemanageit/internal/platform/tenant"
)

// PublicLook is what a tenant's public pages (its status page and its Docs
// sites) show of it. Withheld is whether the platform withheld the section
// the page belongs to.
type PublicLook struct {
	Slug, Status string
	Withheld     bool
	Brand        Brand
}

// PublicLook reads it. A tenant whose branding the platform withheld has
// none.
func (m *Module) PublicLook(ctx context.Context, id tenant.ID, section string) (PublicLook, error) {
	ctx = tenant.AsPlatform(ctx)
	var p PublicLook
	var plain bool
	if err := m.DB.QueryRow(ctx, `SELECT t.slug,t.status,
 EXISTS(SELECT 1 FROM tenant_sections s WHERE s.tenant_id IN (t.id,t.parent_tenant_id) AND s.audience='tenant' AND s.section=$2 AND s.hidden),
 EXISTS(SELECT 1 FROM tenant_sections s WHERE s.tenant_id IN (t.id,t.parent_tenant_id) AND s.audience='tenant' AND s.section='tenant/branding' AND s.hidden)
 FROM tenants t WHERE t.id=$1`, int64(id), section).Scan(&p.Slug, &p.Status, &p.Withheld, &plain); err != nil || plain {
		return p, err
	}
	var err error
	p.Brand, err = readBrand(ctx, m.DB, id)
	return p, err
}

// BrandImage reads a tenant's logo or icon, nil when it has none.
func (m *Module) BrandImage(ctx context.Context, id tenant.ID, kind string) ([]byte, error) {
	col, ok := brandAssets[kind]
	if !ok {
		return nil, nil
	}
	var img []byte
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT `+col+` FROM tenant_branding WHERE tenant_id=$1`, int64(id)).Scan(&img)
	return img, err
}

// Managers are the user IDs of a tenant's Owners and Admins.
func (m *Module) Managers(ctx context.Context, id tenant.ID) ([]string, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT x.user_id::text FROM tenant_members x JOIN users u ON u.id=x.user_id AND u.status='active'
 WHERE x.tenant_id=$1 AND x.role IN ('owner','admin') AND x.removed_at IS NULL ORDER BY 1 LIMIT 50`, int64(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
