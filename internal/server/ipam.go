package server

import (
	"context"
	"net/netip"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/ipam"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// ipamSources wires the network inventory (docs/NETWORK-INVENTORY.md) to
// who may read what, the agents it asks, cloud servers, plugins and
// Approvals.
type ipamSources struct {
	db        *pgxpool.Pool
	auth      *auth.Module
	agents    *agents.Module
	plugins   *plugins.Module
	approvals *approvals.Module
	has       func(string) bool
}

func (s ipamSources) wire(m *ipam.Module) {
	m.GrantsFor = func(ctx context.Context, u platform.User) ipam.Grants {
		// Inside a tenant its own role decides: who works there writes,
		// everyone else in it reads. Row-level security keeps both to the
		// tenant.
		if tenant.Of(ctx) != tenant.Platform {
			return ipam.Grants{All: u.Role != "viewer", Reads: true}
		}
		a := s.auth.AccessFor(ctx, u)
		return ipam.Grants{All: a.Admin || a.Rights["inventory.manage"], Reads: a.Admin || !a.Resources || a.Transparent, Permit: a.Permit}
	}
	m.TenantAudit = func(ctx context.Context, to tenant.ID, e platform.AuditEntry) error {
		return tenancy.RecordBoth(tenant.AsPlatform(ctx), s.db, to, e)
	}
	m.StepUp = s.auth.Recent
	m.Used = s.used
	m.Servers = func(ctx context.Context) ([]ipam.Server, error) {
		rows, err := s.db.Query(ctx, `SELECT e.id::text,e.name,COALESCE(t.manufacturer,''),COALESCE(t.model,''),COALESCE(t.serial,''),COALESCE(t.asset_tag,'') FROM agents a JOIN environments e ON e.id=a.id
 LEFT JOIN inventory_assets i ON i.key='server:'||e.id::text LEFT JOIN inventory_attributes t ON t.asset_id=i.id WHERE NOT a.revoked ORDER BY e.name,e.id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []ipam.Server{}
		for rows.Next() {
			var x ipam.Server
			if err := rows.Scan(&x.ID, &x.Name, &x.Manufacturer, &x.Model, &x.Serial, &x.AssetTag); err != nil {
				return nil, err
			}
			x.Agent = x.ID
			out = append(out, x)
		}
		return out, rows.Err()
	}
	m.Facts = s.agents.NetworkFacts
	if s.has("cloud") {
		m.Cloud = func(ctx context.Context) ([]ipam.CloudAddress, error) {
			rows, err := s.db.Query(ctx, `SELECT s.name,p.name,s.ipv4,s.ipv6 FROM cloud_servers s JOIN cloud_providers p ON p.id=s.provider_id WHERE s.state='present' ORDER BY s.name,s.id`)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			out := []ipam.CloudAddress{}
			for rows.Next() {
				var name, provider, four, six string
				if err := rows.Scan(&name, &provider, &four, &six); err != nil {
					return nil, err
				}
				for _, a := range []string{four, six} {
					// A provider may write its IPv6 network; its first address
					// is the server's.
					if p, err := netip.ParsePrefix(a); err == nil {
						a = p.Addr().String()
						if p.Addr() == p.Masked().Addr() && p.Bits() < p.Addr().BitLen() {
							a = p.Addr().Next().String()
						}
					}
					if a != "" {
						out = append(out, ipam.CloudAddress{Address: a, Server: name, Provider: provider})
					}
				}
			}
			return out, rows.Err()
		}
	}
	if s.has("plugins") {
		m.Providers = func(ctx context.Context) ([]ipam.Provider, error) {
			list, err := s.plugins.NetworkProviders(ctx)
			out := []ipam.Provider{}
			for _, p := range list {
				out = append(out, ipam.Provider{ID: p.ID, Name: p.Name, Leases: p.Leases, DNS: p.DNS})
			}
			return out, err
		}
		m.Leases = func(ctx context.Context, provider string) ([]ipam.Lease, error) {
			list, err := s.plugins.NetworkLeases(ctx, provider)
			out := []ipam.Lease{}
			for _, x := range list {
				out = append(out, ipam.Lease(x))
			}
			return out, err
		}
		m.Records = func(ctx context.Context, provider string) ([]ipam.Zone, error) {
			list, err := s.plugins.NetworkRecords(ctx, provider)
			out := []ipam.Zone{}
			for _, z := range list {
				x := ipam.Zone{ID: z.ID, Name: z.Name, Records: []ipam.Record{}}
				for _, r := range z.Records {
					x.Records = append(x.Records, ipam.Record(r))
				}
				out = append(out, x)
			}
			return out, err
		}
		m.Apply = func(ctx context.Context, provider, key string, changes []ipam.RecordChange) ([]ipam.RecordResult, error) {
			in := []plugins.NetworkChange{}
			for _, c := range changes {
				in = append(in, plugins.NetworkChange(c))
			}
			list, err := s.plugins.NetworkApply(ctx, provider, key, in)
			out := []ipam.RecordResult{}
			for _, r := range list {
				out = append(out, ipam.RecordResult(r))
			}
			return out, err
		}
	}
	if s.has("approvals") {
		m.OpenApproval = s.approvals.Open
	}
	s.approvals.RegisterKind(ipam.ApprovalKind, approvals.Kind{StepUp: true, Resolved: m.ApprovalResolved})
}

// used lists the Servers that connect from these networks and the firewall
// rules that name them, for the review before a network is deleted.
func (s ipamSources) used(ctx context.Context, nets []netip.Prefix) ([]ipam.Dependant, error) {
	out := []ipam.Dependant{}
	texts, quoted := []string{}, []string{}
	for _, n := range nets {
		texts = append(texts, n.String())
		quoted = append(quoted, `%"`+n.String()+`"%`)
		if n.IsSingleIP() {
			quoted = append(quoted, `%"`+n.Addr().String()+`"%`)
		}
	}
	add := func(kind, sql string, arg any) error {
		rows, err := s.db.Query(ctx, sql, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d := ipam.Dependant{Kind: kind, Effect: "kept"}
			if err := rows.Scan(&d.ID, &d.Name); err != nil {
				return err
			}
			d.Name = strings.TrimSpace(d.Name)
			out = append(out, d)
		}
		return rows.Err()
	}
	if err := add("server", `SELECT e.id::text,e.name FROM agents a JOIN environments e ON e.id=a.id WHERE NOT a.revoked AND a.peer_address <<= ANY($1::text[]::inet[]) ORDER BY e.name LIMIT 200`, texts); err != nil {
		return nil, err
	}
	if s.has("firewall") {
		if err := add("firewall-rule", `SELECT e.id::text,e.name||': '||count(*)||' firewall rules' FROM fw_hosts f JOIN environments e ON e.id=f.environment_id CROSS JOIN LATERAL jsonb_array_elements(f.rules) r
 WHERE r::text LIKE ANY($1) GROUP BY e.id,e.name ORDER BY e.name LIMIT 200`, quoted); err != nil {
			return nil, err
		}
	}
	return out, nil
}
