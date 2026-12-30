package tenancy

import (
	"context"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// What the platform lets one tenant reach (docs/TENANTS.md, "Limits and
// Access"), beside its quotas: set by platform staff on the tenant's page.

// TenantLimits are those settings.
type TenantLimits struct {
	// PrivateSignIn lets the tenant's own identity provider be at an
	// address on a private network, which Core refuses otherwise: a tenant
	// could use it to see what answers there.
	PrivateSignIn bool `json:"privateSignIn"`
	// OwnServers lets the tenant's Owners and Admins connect servers of
	// their own, which belong to the tenant from then on (enrol.go).
	OwnServers bool `json:"ownServers"`
	// PullRegistries are the registries and image names the tenant's
	// images may be pulled from (pulls.go); none by default.
	PullRegistries []string `json:"pullRegistries"`
	// EgressHosts are the only hosts Core connects to for the tenant's own
	// integrations; empty is every public address.
	EgressHosts []string `json:"egressHosts"`
	Version     int      `json:"version"`
}

const limitTables = `ALTER TABLE tenants ADD COLUMN IF NOT EXISTS private_sign_in boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS own_servers boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS pull_registries text[] NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS egress_hosts text[] NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS limits_version integer NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS tenant_data_keys(tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE RESTRICT, wrapped text NOT NULL, created_at timestamptz NOT NULL DEFAULT now())`

// EgressHosts is the list tenant t's integrations are held to; empty is
// every public address.
func (m *Module) EgressHosts(ctx context.Context, t tenant.ID) ([]string, error) {
	l, err := reach(ctx, m.DB, t)
	return l.EgressHosts, err
}

var egressHost = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

func cleanHosts(in []string) ([]string, string) {
	out := []string{}
	for _, s := range in {
		if s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".")); s == "" {
			continue
		}
		if _, err := netip.ParseAddr(s); err != nil && (len(s) > 255 || !egressHost.MatchString(s) || !strings.Contains(strings.TrimPrefix(s, "*."), ".")) {
			return nil, "Write each allowed address as a host name, an IP address, or *. and a domain, such as hooks.slack.com or *.example.com"
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > 100 {
		return nil, "Allow at most 100 outgoing addresses"
	}
	return out, ""
}

// GetTenantLimits reads them.
func (m *Module) GetTenantLimits(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var l TenantLimits
	if err := m.DB.QueryRow(r.Context(), `SELECT private_sign_in,own_servers,pull_registries,egress_hosts,limits_version FROM tenants WHERE id=$1 AND id<>1`, int64(id)).Scan(&l.PrivateSignIn, &l.OwnServers, &l.PullRegistries, &l.EgressHosts, &l.Version); err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	platform.JSON(w, 200, l)
}

// PutTenantLimits saves them, in both trails.
func (m *Module) PutTenantLimits(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	var in TenantLimits
	if !platform.Decode(w, r, &in) {
		return
	}
	var problem string
	if in.PullRegistries, problem = cleanRegistries(in.PullRegistries); problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	if in.EgressHosts, problem = cleanHosts(in.EgressHosts); problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE tenants SET private_sign_in=$2,own_servers=$4,pull_registries=$5,egress_hosts=$6,limits_version=limits_version+1 WHERE id=$1 AND id<>1 AND limits_version=$3 AND status<>'archived'`, int64(id), in.PrivateSignIn, in.Version, in.OwnServers, in.PullRegistries, in.EgressHosts)
	if err == nil && tag.RowsAffected() != 1 {
		m.conflict(w, r, id)
		return
	}
	if err == nil {
		err = both(ctx, tx, id, platform.Entry(r, "tenancy.limits.update", strconv.FormatInt(int64(id), 10), "success", in))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the limits")
		return
	}
	in.Version++
	platform.JSON(w, 200, in)
}
