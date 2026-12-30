package tenancy

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Nodes offered to tenants (phase TN5, docs/TENANCY.md "Dedicated
// nodes"). A server is the platform's alone until platform staff offer it:
// shared with every tenant (the default way to offer one), or dedicated to
// one tenant. tenant_nodes holds the offer; the agents module reads it
// before it queues any tenant task (agents.Module.TenantNode), so
// scheduling tenant work follows it. Rows are changed, never deleted.
// Dedicating a server to one tenant is the default way to offer it (stage
// 8): sharing it between tenants needs the explicit Share Between Tenants
// choice (NodeInput.Share).
const schemaV5 = `
CREATE TABLE tenant_nodes(
 environment_id uuid PRIMARY KEY,
 mode text NOT NULL CHECK(mode IN ('platform','shared','dedicated')),
 tenant_id bigint REFERENCES tenants(id) ON DELETE RESTRICT,
 version integer NOT NULL DEFAULT 1,
 changed_at timestamptz NOT NULL DEFAULT now(),
 changed_by text NOT NULL DEFAULT '',
 CHECK((mode='dedicated')=(tenant_id IS NOT NULL)),
 CHECK(tenant_id IS NULL OR tenant_id<>1));
CREATE INDEX tenant_nodes_tenant ON tenant_nodes(tenant_id) WHERE tenant_id IS NOT NULL;
INSERT INTO module_migrations VALUES('tenancy',5);`

// NodeContainer is a container on a server, as the agent lists it: its
// ID, name, state and labels, from which its tenant is read.
type NodeContainer struct {
	ID     string
	Name   string
	State  string
	Labels map[string]string
}

// Node is a server and how it is offered to tenants.
type Node struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Mode       string     `json:"mode"`
	TenantID   *int64     `json:"tenantId"`
	TenantName string     `json:"tenantName"`
	TenantSlug string     `json:"tenantSlug"`
	Online     bool       `json:"online"`
	Ready      bool       `json:"ready"`
	Version    int        `json:"version"`
	ChangedAt  *time.Time `json:"changedAt"`
	ChangedBy  string     `json:"changedBy"`
}

// NodeInput changes how a server is offered: mode platform, shared or
// dedicated (with tenantId), the version read (0 when never offered), and
// confirm, the server's name, when tenant workloads would lose the server
// or its dedication.
type NodeInput struct {
	Mode string `json:"mode"`
	// Share is the explicit Share Between Tenants choice, required to make
	// a server shared: dedicated to one tenant is the default.
	Share    bool   `json:"share"`
	TenantID *int64 `json:"tenantId"`
	Version  int    `json:"version"`
	Confirm  string `json:"confirm"`
}

// NodeResult is a saved offer, with the tenants whose containers stay on
// the server (by name; for platform staff only).
type NodeResult struct {
	Node      Node     `json:"node"`
	Remaining []string `json:"remaining"`
}

const nodeSelect = `SELECT e.id::text,e.name,COALESCE(n.mode,'platform'),n.tenant_id,COALESCE(t.name,''),COALESCE(t.slug,''),
 a.last_seen>now()-CASE WHEN a.mode='async' THEN make_interval(secs => a.checkin_seconds*2+60) ELSE interval '60 seconds' END,
 COALESCE(a.tenancy_policy,0)>=$1,COALESCE(n.version,0),n.changed_at,COALESCE(n.changed_by,'')
 FROM environments e JOIN agents a ON a.id=e.id LEFT JOIN tenant_nodes n ON n.environment_id=e.id LEFT JOIN tenants t ON t.id=n.tenant_id
 WHERE NOT a.revoked AND e.tenant_id=1`

func scanNode(row pgx.Row) (Node, error) {
	var n Node
	err := row.Scan(&n.ID, &n.Name, &n.Mode, &n.TenantID, &n.TenantName, &n.TenantSlug, &n.Online, &n.Ready, &n.Version, &n.ChangedAt, &n.ChangedBy)
	return n, err
}

// ListNodes lists the platform's servers that have an agent and how each is
// offered to tenants. Platform staff with tenants.manage.
func (m *Module) ListNodes(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	rows, err := m.DB.Query(r.Context(), nodeSelect+` ORDER BY lower(e.name),e.id`, workload.Version)
	if err != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load servers")
			return
		}
		out = append(out, n)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	platform.JSON(w, 200, out)
}

// nodeTenants are the tenants with containers on a server, from the
// containers' tenant label (workload.Label).
func nodeTenants(list []NodeContainer) map[int64]bool {
	out := map[int64]bool{}
	for _, c := range list {
		if v, ok := c.Labels[workload.Label]; ok {
			if t, err := strconv.ParseInt(v, 10, 64); err == nil && t > 1 {
				out[t] = true
			}
		}
	}
	return out
}

// errNodeCheck is a server whose containers could not be listed.
var errNodeCheck = errors.New("The server must be online so WeManageIt can check what runs on it; try again when it is")

// NodeRule decides whether a server may go from one offer to another,
// given the tenants that have containers on it. It returns the problem
// (409) or, when tenant containers would lose the server or its
// dedication, needsConfirm.
func NodeRule(fromMode string, fromTenant *int64, toMode string, toTenant *int64, present map[int64]bool) (problem string, needsConfirm bool) {
	switch toMode {
	case "dedicated":
		for t := range present {
			if toTenant == nil || t != *toTenant {
				return "Another tenant's containers run on this server, so it cannot be dedicated. Move or remove them first.", false
			}
		}
	case "shared", "platform":
		// Leaving dedication, or taking a shared server back, while tenant
		// containers run there: they keep running, but their tenant loses
		// the server (platform) or its sole use of it (shared).
		if fromMode == "dedicated" && fromTenant != nil && present[*fromTenant] {
			return "", true
		}
		if toMode == "platform" && len(present) > 0 {
			return "", true
		}
	}
	return "", false
}

// PutNode changes how a server is offered to tenants. Platform staff with
// tenants.manage and a recent sign-in. Audited in the platform's trail and,
// for a dedication or its release, in the tenant's.
func (m *Module) PutNode(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	var in NodeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Mode == "shared" && !in.Share {
		platform.Error(w, 400, "A server is dedicated to one tenant unless you choose Share Between Tenants")
		return
	}
	switch in.Mode {
	case "platform", "shared":
		if in.TenantID != nil {
			platform.Error(w, 400, "Only a dedicated server names a tenant")
			return
		}
	case "dedicated":
		if in.TenantID == nil || *in.TenantID <= 1 {
			platform.Error(w, 400, "Choose the tenant to dedicate this server to")
			return
		}
	default:
		platform.Error(w, 400, "Mode must be platform, shared or dedicated")
		return
	}
	ctx := r.Context()
	cur, err := scanNode(m.DB.QueryRow(ctx, nodeSelect+` AND e.id::text=$2`, workload.Version, id))
	if err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if in.Version != cur.Version {
		platform.Error(w, 409, "This server's offer changed since you opened it; reload and try again")
		return
	}
	if in.TenantID != nil {
		var status string
		if err := m.DB.QueryRow(ctx, `SELECT status FROM tenants WHERE id=$1 AND id<>1`, *in.TenantID).Scan(&status); err != nil {
			platform.Error(w, 400, "That tenant does not exist")
			return
		}
		if status == "archived" {
			platform.Error(w, 400, "That tenant is archived")
			return
		}
	}
	// A server that enrolled with a tenant's key is that tenant's.
	var bound *int64
	if err := m.DB.QueryRow(ctx, `SELECT for_tenant FROM agents WHERE id::text=$1`, id).Scan(&bound); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if bound != nil && in.Mode != "platform" && !sameTenant(bound, in.TenantID) {
		platform.Error(w, 409, "This server was enrolled for one tenant and its identity belongs to it. To use it elsewhere, revoke it and enroll it again.")
		return
	}
	// What runs on the server decides what may change: ask its agent.
	present := map[int64]bool{}
	if in.Mode != cur.Mode || !sameTenant(in.TenantID, cur.TenantID) {
		if m.NodeContainers == nil {
			platform.Error(w, 503, errNodeCheck.Error())
			return
		}
		list, err := m.NodeContainers(ctx, id)
		if err != nil {
			platform.Error(w, 409, errNodeCheck.Error())
			return
		}
		present = nodeTenants(list)
	}
	problem, confirm := NodeRule(cur.Mode, cur.TenantID, in.Mode, in.TenantID, present)
	if problem != "" {
		platform.Error(w, 409, problem)
		return
	}
	if confirm && strings.TrimSpace(in.Confirm) != cur.Name {
		platform.JSON(w, 409, map[string]any{"error": "Tenant containers run on this server. They keep running, but their tenant loses the server or its sole use of it. Type the server's name to confirm.", "confirm": true, "request_id": w.Header().Get(platform.RequestIDHeader)})
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	by := platform.CurrentUser(r).Username
	if in.TenantID != nil && !sameTenant(in.TenantID, cur.TenantID) {
		if hit, err := serverRoom(ctx, tx, *in.TenantID); err != nil {
			platform.Error(w, 500, "Could not save the server's offer")
			return
		} else if hit != "" {
			platform.Error(w, 409, hit)
			return
		}
	}
	var tag interface{ RowsAffected() int64 }
	if cur.Version == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO tenant_nodes(environment_id,mode,tenant_id,changed_by) VALUES($1::uuid,$2,$3,$4) ON CONFLICT DO NOTHING`, id, in.Mode, in.TenantID, by)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE tenant_nodes SET mode=$2,tenant_id=$3,changed_by=$4,changed_at=now(),version=version+1 WHERE environment_id=$1::uuid AND version=$5`, id, in.Mode, in.TenantID, by, cur.Version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the server's offer")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "This server's offer changed since you opened it; reload and try again")
		return
	}
	details := map[string]any{"server": cur.Name, "before": cur.Mode, "after": in.Mode, "tenantsWithContainers": len(present)}
	if cur.TenantID != nil {
		details["beforeTenant"] = *cur.TenantID
	}
	if in.TenantID != nil {
		details["afterTenant"] = *in.TenantID
	}
	// The platform's trail has the whole change; each tenant that gains or
	// loses the server's dedication sees it in its Activity, with the
	// server's name and its own before and after only.
	err = entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.node.update", id, "success", details))
	affected := map[int64]bool{}
	for _, t := range []*int64{cur.TenantID, in.TenantID} {
		if t != nil {
			affected[*t] = true
		}
	}
	for t := range affected {
		if err == nil {
			err = entry(ctx, tx, tenant.ID(t), platform.Entry(r, "tenancy.node.update", id, "success", map[string]any{"server": cur.Name, "before": modeFor(cur.Mode, cur.TenantID, t), "after": modeFor(in.Mode, in.TenantID, t)}))
		}
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the server's offer")
		return
	}
	saved, err := scanNode(m.DB.QueryRow(ctx, nodeSelect+` AND e.id::text=$2`, workload.Version, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the server")
		return
	}
	out := NodeResult{Node: saved, Remaining: []string{}}
	if len(present) > 0 {
		ids := make([]int64, 0, len(present))
		for t := range present {
			ids = append(ids, t)
		}
		rows, err := m.DB.Query(ctx, `SELECT name FROM tenants WHERE id=ANY($1) ORDER BY lower(name)`, ids)
		if err == nil {
			for rows.Next() {
				var name string
				if rows.Scan(&name) == nil {
					out.Remaining = append(out.Remaining, name)
				}
			}
			rows.Close()
		}
	}
	platform.JSON(w, 200, out)
}

func sameTenant(a, b *int64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// modeFor is how a server is offered as tenant t sees it: dedicated to it,
// shared, or not offered (a dedication to another tenant reads as not
// offered, so no tenant learns of another).
func modeFor(mode string, owner *int64, t int64) string {
	if mode == "dedicated" && (owner == nil || *owner != t) {
		return "platform"
	}
	return mode
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// TenantNodes are the servers tenant t may run work on: shared ones and
// those dedicated to it.
func (m *Module) TenantNodes(ctx context.Context, t tenant.ID) ([]string, error) {
	rows, err := m.DB.Query(tenant.With(ctx, tenant.Platform), `SELECT environment_id::text FROM tenant_nodes WHERE mode='shared' OR (mode='dedicated' AND tenant_id=$1) ORDER BY 1`, int64(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
