package tenancy

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// A tenant's servers (TN5 part three, docs/TENANTS.md "Servers"). Members
// see the servers offered to their tenant (shared, or dedicated to it) and,
// on each, their own containers. Host facts are not shown: no address,
// tags, operating system, agent version, other containers, or anything an
// agent reports about the host. A server that does not exist and one not
// offered to the tenant answer the same "Server not found".

// TenantServer is a server offered to the tenant, as its members see it.
type TenantServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Mode is shared (with every tenant) or dedicated (to this tenant).
	Mode string `json:"mode"`
	// Online is whether its agent checked in within the last two minutes.
	Online bool `json:"online"`
	// Ready is whether its agent enforces the workload policy, so it can
	// run the tenant's work.
	Ready bool `json:"ready"`
	// CanChange is whether the person may change what runs there.
	CanChange bool `json:"canChange"`
	// Own is a server the tenant enrolled itself, which it can remove.
	Own bool `json:"own"`
}

// errServerNotFound is the one answer for a server that does not exist and
// one that is not offered to the tenant.
var errServerNotFound = errors.New("Server not found")

var serverID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// OwnServers lists the servers offered to the request's tenant.
func (m *Module) OwnServers(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	list, err := m.offeredServers(r.Context(), a.Tenant, "")
	if err != nil {
		platform.Error(w, 500, "Could not load your servers")
		return
	}
	platform.JSON(w, 200, list)
}

// OwnServerContainers lists the tenant's own containers on one of its
// servers, asked of the server's agent as the tenant.
func (m *Module) OwnServerContainers(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !serverID.MatchString(id) {
		platform.Error(w, 404, errServerNotFound.Error())
		return
	}
	list, err := m.offeredServers(r.Context(), a.Tenant, id)
	if err != nil {
		platform.Error(w, 500, "Could not load your servers")
		return
	}
	if len(list) == 0 {
		platform.Error(w, 404, errServerNotFound.Error())
		return
	}
	if m.TenantContainers == nil {
		platform.JSON(w, 200, []any{})
		return
	}
	// The request's context acts for the tenant: the agents module prepares
	// and checks the task as the tenant's, and refuses a server that is not
	// offered to it.
	out, err := m.TenantContainers(tenant.With(r.Context(), a.Tenant), id)
	if err != nil {
		// The server is offered to the tenant (checked above), so the
		// agents module's "not found" means it has no connected agent.
		if err.Error() == errServerNotFound.Error() {
			platform.Error(w, 502, "This server's agent is not connected")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	if out == nil {
		out = []any{}
	}
	platform.JSON(w, 200, out)
}

// offeredServers lists the servers offered to tenant t, or only server id
// when it is set. It reads as Core's own role and always names the tenant:
// the servers are the platform's rows.
func (m *Module) offeredServers(ctx context.Context, t tenant.ID, id string) ([]TenantServer, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT e.id::text,e.name,n.mode,
  COALESCE(a.last_seen>now()-interval '2 minutes' AND NOT a.revoked,false),
  COALESCE(a.tenancy_policy>=$3 AND NOT a.revoked,false),COALESCE(a.for_tenant=$1,false)
 FROM tenant_nodes n JOIN environments e ON e.id=n.environment_id LEFT JOIN agents a ON a.id=n.environment_id
 WHERE $1<>1 AND (n.mode='shared' OR (n.mode='dedicated' AND n.tenant_id=$1)) AND ($2='' OR e.id::text=$2)
 ORDER BY lower(e.name),e.id`, int64(t), id, workload.Version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TenantServer{}
	only, limited := tenant.Servers(ctx)
	acc, _ := AccessOf(ctx)
	_, change, may := acc.decide("tenant/servers", "operator")
	for rows.Next() {
		var s TenantServer
		if err := rows.Scan(&s.ID, &s.Name, &s.Mode, &s.Online, &s.Ready, &s.Own); err != nil {
			return nil, err
		}
		if limited && !slices.Contains(only, s.ID) {
			continue
		}
		s.CanChange = may && acc.Support == nil && (change == nil || slices.Contains(change, s.ID))
		out = append(out, s)
	}
	return out, rows.Err()
}

// OwnLogs answers a search of the tenant's container logs.
func (m *Module) OwnLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := inTenant(w, r); !ok {
		return
	}
	if m.Logs == nil {
		platform.JSON(w, 200, map[string]any{"lines": []any{}, "partial": false})
		return
	}
	m.Logs(w, r)
}

// OwnMetrics answers a PromQL query over the tenant's container metrics.
func (m *Module) OwnMetrics(w http.ResponseWriter, r *http.Request) {
	if _, ok := inTenant(w, r); !ok {
		return
	}
	if m.Metrics == nil {
		platform.JSON(w, 200, map[string]any{"series": []any{}})
		return
	}
	m.Metrics(w, r)
}
