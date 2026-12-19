package tenancy

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Shares of a shared server (stage 8, docs/TENANTS.md "Servers for
// tenants"). On a server shared between tenants, platform staff may give
// each tenant a share: at most so many containers, so much container
// memory, CPU and disk there. A tenant's cap on that server is the lower of
// its plan's per-server cap and its share. A share is a fixed ceiling:
// what one tenant leaves unused is never lent to another, so a tenant's
// room on the server does not depend on what the others run. A dedicated
// server has no shares (its tenant has it alone); rows stay when a server
// changes offer and apply again if it is shared again. Rows are changed,
// never deleted: clearing every value removes the share's effect.
const sharesTable = `CREATE TABLE IF NOT EXISTS tenant_node_shares(
 environment_id uuid NOT NULL,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 containers bigint CHECK(containers IS NULL OR containers BETWEEN 0 AND 10000),
 memory_bytes bigint CHECK(memory_bytes IS NULL OR memory_bytes BETWEEN 0 AND 17592186044416),
 milli_cpus bigint CHECK(milli_cpus IS NULL OR milli_cpus BETWEEN 0 AND 1024000),
 disk_bytes bigint CHECK(disk_bytes IS NULL OR disk_bytes BETWEEN 0 AND 1125899906842624),
 version integer NOT NULL DEFAULT 1,
 changed_at timestamptz NOT NULL DEFAULT now(),
 changed_by text NOT NULL DEFAULT '',
 PRIMARY KEY(environment_id,tenant_id))`

// Share is one tenant's share of a shared server; nil is no share of that
// kind (the plan's cap alone applies).
type Share struct {
	TenantID   int64      `json:"tenantId"`
	TenantName string     `json:"tenantName"`
	Containers *int64     `json:"containers"`
	Memory     *int64     `json:"memory"`
	MilliCPUs  *int64     `json:"milliCpus"`
	Disk       *int64     `json:"disk"`
	Version    int        `json:"version"`
	ChangedAt  *time.Time `json:"changedAt"`
	ChangedBy  string     `json:"changedBy"`
}

// NodeShares are the shares of one server.
type NodeShares struct {
	Server string  `json:"server"`
	Mode   string  `json:"mode"`
	Shares []Share `json:"shares"`
}

// ShareInput sets a tenant's share: containers, memory (bytes), milliCpus
// (thousandths of a CPU) and disk (bytes), each empty for none, and the
// version read (0 for a new share).
type ShareInput struct {
	Containers *int64 `json:"containers"`
	Memory     *int64 `json:"memory"`
	MilliCPUs  *int64 `json:"milliCpus"`
	Disk       *int64 `json:"disk"`
	Version    int    `json:"version"`
}

// shareBounds are the largest values a share takes (the table's CHECKs).
var shareBounds = []struct {
	name string
	max  int64
	get  func(ShareInput) *int64
}{
	{"containers", 10000, func(s ShareInput) *int64 { return s.Containers }},
	{"memory", 16 << 40, func(s ShareInput) *int64 { return s.Memory }},
	{"milliCpus", 1024000, func(s ShareInput) *int64 { return s.MilliCPUs }},
	{"disk", 1 << 50, func(s ShareInput) *int64 { return s.Disk }},
}

const shareSelect = `SELECT s.tenant_id,t.name,s.containers,s.memory_bytes,s.milli_cpus,s.disk_bytes,s.version,s.changed_at,s.changed_by
 FROM tenant_node_shares s JOIN tenants t ON t.id=s.tenant_id WHERE s.environment_id::text=$1`

func scanShare(row pgx.Row) (Share, error) {
	var s Share
	err := row.Scan(&s.TenantID, &s.TenantName, &s.Containers, &s.Memory, &s.MilliCPUs, &s.Disk, &s.Version, &s.ChangedAt, &s.ChangedBy)
	return s, err
}

// ListShares lists a server's shares. Platform staff with tenants.manage.
func (m *Module) ListShares(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	n, err := scanNode(m.DB.QueryRow(ctx, nodeSelect+` AND e.id::text=$2`, workload.Version, id))
	if err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	rows, err := m.DB.Query(ctx, shareSelect+` ORDER BY lower(t.name),s.tenant_id LIMIT 1000`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the server's shares")
		return
	}
	defer rows.Close()
	out := NodeShares{Server: n.Name, Mode: n.Mode, Shares: []Share{}}
	for rows.Next() {
		s, err := scanShare(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load the server's shares")
			return
		}
		out.Shares = append(out.Shares, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the server's shares")
		return
	}
	platform.JSON(w, 200, out)
}

// PutShare sets a tenant's share of a shared server. Platform staff with
// tenants.manage and a recent sign-in. Audited in the platform's trail and
// the tenant's (tenancy.node.share).
func (m *Module) PutShare(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	t, err := strconv.ParseInt(r.PathValue("tenant"), 10, 64)
	if err != nil || t <= 1 {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	var in ShareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	for _, b := range shareBounds {
		if v := b.get(in); v != nil && (*v < 0 || *v > b.max) {
			platform.Error(w, 400, b.name+" is 0 to "+strconv.FormatInt(b.max, 10)+", or empty for no share")
			return
		}
	}
	ctx := r.Context()
	n, err := scanNode(m.DB.QueryRow(ctx, nodeSelect+` AND e.id::text=$2`, workload.Version, id))
	if err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if n.Mode != "shared" {
		platform.Error(w, 409, "Shares apply to a server shared between tenants; a dedicated server is its tenant's alone")
		return
	}
	var name string
	if err := m.DB.QueryRow(ctx, `SELECT name FROM tenants WHERE id=$1 AND id<>1`, t).Scan(&name); err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	by := platform.CurrentUser(r).Username
	var tag interface{ RowsAffected() int64 }
	if in.Version == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO tenant_node_shares(environment_id,tenant_id,containers,memory_bytes,milli_cpus,disk_bytes,changed_by) VALUES($1::uuid,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`,
			id, t, in.Containers, in.Memory, in.MilliCPUs, in.Disk, by)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE tenant_node_shares SET containers=$3,memory_bytes=$4,milli_cpus=$5,disk_bytes=$6,changed_by=$7,changed_at=now(),version=version+1
 WHERE environment_id=$1::uuid AND tenant_id=$2 AND version=$8`, id, t, in.Containers, in.Memory, in.MilliCPUs, in.Disk, by, in.Version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the share")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "This share changed since you opened it; reload and try again")
		return
	}
	details := map[string]any{"server": n.Name, "containers": in.Containers, "memory": in.Memory, "milliCpus": in.MilliCPUs, "disk": in.Disk}
	err = entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.node.share", id, "success", withTenant(details, t)))
	if err == nil {
		err = entry(ctx, tx, tenant.ID(t), platform.Entry(r, "tenancy.node.share", id, "success", details))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the share")
		return
	}
	s, err := scanShare(m.DB.QueryRow(ctx, shareSelect+` AND s.tenant_id=$2`, id, t))
	if err != nil {
		platform.Error(w, 500, "Could not load the share")
		return
	}
	platform.JSON(w, 200, s)
}

func withTenant(d map[string]any, t int64) map[string]any {
	out := map[string]any{"tenant": t}
	for k, v := range d {
		out[k] = v
	}
	return out
}

// shareOf narrows caps to tenant t's share of server, when the server is
// shared and the tenant has one: each kind is the lower of the two.
func (m *Module) shareOf(ctx context.Context, t tenant.ID, server string, caps serverCaps) (serverCaps, error) {
	var s [4]*int64
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT s.containers,s.memory_bytes,s.milli_cpus,s.disk_bytes FROM tenant_node_shares s
 JOIN tenant_nodes n ON n.environment_id=s.environment_id AND n.mode='shared' WHERE s.environment_id::text=$1 AND s.tenant_id=$2`, server, int64(t)).Scan(&s[0], &s[1], &s[2], &s[3])
	if errors.Is(err, pgx.ErrNoRows) {
		return caps, nil
	}
	if err != nil {
		return caps, err
	}
	return serverCaps{containers: lower(caps.containers, s[0]), memory: lower(caps.memory, s[1]), cpus: lower(caps.cpus, s[2]), disk: lower(caps.disk, s[3])}, nil
}

// lower is the lower of two caps; nil is no cap.
func lower(a, b *int64) *int64 {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case *b < *a:
		return b
	}
	return a
}
