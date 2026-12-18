package firewall

// Network Paths' configured layer beyond proxy routes (docs/NETWORK-PATHS.md):
// the host firewall engines and the Proxmox firewall, DNS records from the
// connected DNS integration (and the names its CDN proxies), the mesh
// plugins' peers, routes and groups (plugin API 14), direct links between
// Servers seen by the traffic sampler, and when a port last had inbound
// traffic. Every source is optional; what a plugin reports is bounded and
// checked before it is used.
//
// The costly parts (the plugins and the traffic tables) are read by the
// background evaluation and stored (fw_path_layers), so a page view reads
// one row instead of calling plugins and scanning flows (review PX7 8).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
)

const schemaPathsLayers = `
CREATE TABLE fw_path_layers(id bigserial PRIMARY KEY, key text NOT NULL, data jsonb NOT NULL DEFAULT '{}', computed_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE fw_path_layers ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
CREATE UNIQUE INDEX fw_path_layers_tenant_key ON fw_path_layers(tenant_id,key);
CREATE INDEX sec_flows_env_dir_at ON sec_flows(environment_id,direction,at);
CREATE INDEX sec_flows_hourly_env_dir_at ON sec_flows_hourly(environment_id,direction,at);
INSERT INTO module_migrations VALUES('firewall',13);`

// MeshReport is one mesh plugin connection's evidence as its handler
// returned it.
type MeshReport struct {
	Source string
	Raw    json.RawMessage
}

// MeshRow is a mesh peer, route or group as Network Paths shows it.
type MeshRow struct {
	Source        string     `json:"source"`
	Kind          string     `json:"kind"`
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Detail        string     `json:"detail"`
	EnvironmentID string     `json:"environmentId,omitempty"`
	Rules         int        `json:"rules"`
	LastUsed      *time.Time `json:"lastUsed,omitempty"`
	Findings      []string   `json:"findings"`
}

// PluginRanges are the mesh ranges one mesh plugin connection reported.
// They count as mesh only once an administrator approved exactly this set
// (PathSettings.ApprovedMeshRanges); Refused are those never accepted.
type PluginRanges struct {
	Source   string         `json:"source"`
	Ranges   []string       `json:"ranges"`
	Refused  []RefusedRange `json:"refused"`
	Approved bool           `json:"approved"`
}

// RefusedRange is a reported range that may not count as mesh, and why.
type RefusedRange struct {
	Range  string `json:"range"`
	Reason string `json:"reason"`
}

// meshUnusedAfter is how long a mesh route may go unused before it is a
// finding.
const meshUnusedAfter = 30 * 24 * time.Hour

const (
	// meshLimit bounds the rows one report may add, meshRangeLimit the
	// ranges it may name, and meshRouteChecks the routes checked against
	// the traffic tables in one evaluation (others go by the plugin's own
	// last use).
	meshLimit       = 2000
	meshRangeLimit  = 32
	meshRouteChecks = 200
	// layerQueryTimeout bounds each traffic query.
	layerQueryTimeout = "10s"
	// engineStaleAfter is when a host firewall report is marked stale.
	engineStaleAfter = 24 * time.Hour
)

// meshSpace is where a mesh range may lie: private, shared (CGNAT) and
// unique local addresses, never public space.
var meshSpace = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fc00::/7"),
}

// meshRangeRefusal says why a range may not count as mesh, or "": it must
// lie inside private, CGNAT or ULA space and be no wider than /8 (IPv4) or
// /32 (IPv6), so a plugin cannot call the Internet its mesh.
func meshRangeRefusal(p netip.Prefix) string {
	p = p.Masked()
	if p.Addr().Is4() && p.Bits() < 8 || p.Addr().Is6() && p.Bits() < 32 {
		return "Wider than /8 (IPv4) or /32 (IPv6)"
	}
	for _, s := range meshSpace {
		if s.Bits() <= p.Bits() && s.Contains(p.Addr()) {
			return ""
		}
	}
	return "Not in private, shared (100.64.0.0/10) or unique local space"
}

type meshEvidence struct {
	Ranges []string `json:"ranges"`
	Peers  []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Address string `json:"address"`
		Rules   int    `json:"rules"`
	} `json:"peers"`
	Routes []struct {
		ID       string     `json:"id"`
		Network  string     `json:"network"`
		Peer     string     `json:"peer"`
		Rules    int        `json:"rules"`
		LastUsed *time.Time `json:"lastUsed"`
	} `json:"routes"`
	Groups []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Rules int    `json:"rules"`
	} `json:"groups"`
}

// serverLink is an outbound flow from one Server to another's own address.
type serverLink struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Remote string `json:"remote"`
	Proto  string `json:"proto"`
	Port   int    `json:"port"`
}

// pathLayers is what the background evaluation read from the plugins and
// the traffic tables, stored for page views.
type pathLayers struct {
	At            time.Time            `json:"at"`
	Mesh          []MeshRow            `json:"mesh"`
	MeshLinks     []EgressRow          `json:"meshLinks"`
	MeshAvailable bool                 `json:"meshAvailable"`
	MeshOK        bool                 `json:"meshOK"`
	Reported      []PluginRanges       `json:"reported"`
	Traffic       map[string]time.Time `json:"traffic"`
	Links         []serverLink         `json:"links"`
	TrafficOK     bool                 `json:"trafficOK"`
}

// engineSummary describes a Server's host firewall engines, with when the
// agent reported them and whether that report is stale.
func engineSummary(f *facts, now time.Time) string {
	parts := []string{}
	for _, e := range f.engines {
		if e.ID == "" {
			continue
		}
		s := clip(e.ID, 30) + " " + firstNonEmptyStr(clip(e.State, 30), "unknown")
		if e.Rules > 0 {
			s += fmt.Sprintf(" (%d rules)", e.Rules)
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return ""
	}
	out := "Host firewall: " + strings.Join(parts, ", ")
	if f.enginesAt != nil {
		out += ", reported " + f.enginesAt.UTC().Format("2006-01-02 15:04 UTC")
		if now.Sub(*f.enginesAt) > engineStaleAfter {
			out += " (stale)"
		}
	}
	return out
}

// firewallCell is the Firewall column: the scan, the host firewall engines
// and the Proxmox firewall.
func firewallCell(scan string, f *facts, pve string, now time.Time) string {
	parts := []string{scan}
	if e := engineSummary(f, now); e != "" {
		parts = append(parts, e)
	}
	if pve != "" {
		parts = append(parts, pve)
	}
	return strings.Join(parts, "; ")
}

// pveFirewall words a guest's Proxmox firewall as WeManageIt knows it: the
// firewall flag on its network cards only. The datacenter, node and guest
// switches are not read, so "on" here does not mean rules apply.
func pveFirewall(g GuestEgress) string {
	state := "on"
	if !g.Firewall {
		state = "off"
	}
	return fmt.Sprintf("Proxmox firewall flag on the network cards %s (%s guest %d; datacenter, node and guest switches not read)", state, g.Cluster, g.VMID)
}

// dnsConfigured names the DNS records pointing at a Server, and whether
// the CDN proxies them.
func dnsConfigured(f *facts) []string {
	out := []string{}
	for i, r := range f.records {
		if i == 5 {
			out = append(out, fmt.Sprintf("%d more DNS records", len(f.records)-5))
			break
		}
		s := "DNS " + r.Name + " points at " + r.Content
		if r.Proxied {
			s += " through the CDN"
		}
		out = append(out, s)
	}
	return out
}

// proxyTargetPublic reports a proxy route that sends to a public address
// although the proxy reaches the Server through a tunnel. A public
// address of the Server's own (publicOwned) counts as public.
func proxyTargetPublic(route IngressRoute, in pathInput, publicOwned []string) bool {
	if !route.Tunnel || route.Target == "" {
		return false
	}
	t := strings.TrimSpace(route.Target)
	a, err := netip.ParseAddr(t)
	if err != nil {
		ap, err2 := netip.ParseAddrPort(t)
		if err2 != nil {
			return false
		}
		a = ap.Addr()
	}
	a = a.Unmap()
	if a.IsUnspecified() || a.IsLoopback() || inRanges(a, in.private) || inRanges(a, in.mesh) {
		return false
	}
	return exposedBind(a.String()) || slices.Contains(publicOwned, a.String())
}

// bounded runs read queries in one transaction with a statement timeout,
// so a large traffic table never holds an evaluation for long.
func (m *Module) bounded(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+layerQueryTimeout+`'`); err != nil {
		return err
	}
	return fn(tx)
}

// readPathTraffic reads, in one aggregated query each, the latest inbound
// traffic per port over 30 days and the outbound flows of the last day to
// another Server's own address.
func (m *Module) readPathTraffic(ctx context.Context, list []*facts) (traffic map[string]time.Time, links []serverLink, ok bool) {
	traffic, links = map[string]time.Time{}, []serverLink{}
	envs := make([]string, 0, len(list))
	owner := map[string]string{}
	for _, f := range list {
		envs = append(envs, f.env)
		for _, a := range f.owned {
			owner[a.Address] = f.env
		}
	}
	if len(envs) == 0 {
		return traffic, links, true
	}
	now := m.now()
	err := m.bounded(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT environment_id::text,proto,port,max(at) FROM (
 SELECT environment_id,proto,port,at FROM sec_flows WHERE environment_id=ANY($2::uuid[]) AND direction='in' AND at>$1
 UNION ALL SELECT environment_id,proto,port,at FROM sec_flows_hourly WHERE environment_id=ANY($2::uuid[]) AND direction='in' AND at>$1) f
 GROUP BY 1,2,3`, now.Add(-30*24*time.Hour), envs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var env, proto string
			var port int
			var at time.Time
			if rows.Scan(&env, &proto, &port, &at) == nil {
				traffic[serviceTarget(env, strings.ToLower(proto), port)] = at
			}
		}
		rows.Close()
		if rows.Err() != nil || len(owner) == 0 {
			return rows.Err()
		}
		rows, err = tx.Query(ctx, `SELECT environment_id::text,host(remote),proto,port FROM sec_flows
 WHERE environment_id=ANY($2::uuid[]) AND direction='out' AND at>$1 GROUP BY 1,2,3,4 LIMIT 5000`, now.Add(-24*time.Hour), envs)
		if err != nil {
			return err
		}
		defer rows.Close()
		seen := map[string]bool{}
		for rows.Next() {
			var l serverLink
			if rows.Scan(&l.From, &l.Remote, &l.Proto, &l.Port) != nil {
				continue
			}
			to, found := owner[l.Remote]
			key := fmt.Sprintf("%s/%s/%s/%d", l.From, to, l.Proto, l.Port)
			if !found || to == l.From || seen[key] {
				continue
			}
			seen[key], l.To = true, to
			links = append(links, l)
		}
		return rows.Err()
	})
	return traffic, links, err == nil
}

// applyTraffic sets each row's latest inbound traffic on its port.
func applyTraffic(rows []PathRow, traffic map[string]time.Time) {
	for i := range rows {
		if at, ok := traffic[serviceTarget(rows[i].EnvironmentID, rows[i].Proto, rows[i].Port)]; ok {
			at := at
			rows[i].LastTraffic = &at
		}
	}
}

// cdnEgress lists the names the CDN proxies to a Server.
func cdnEgress(list []*facts) []EgressRow {
	out := []EgressRow{}
	for _, f := range list {
		for _, r := range f.records {
			if r.Proxied {
				out = append(out, EgressRow{Kind: "cdn", EnvironmentID: f.env, Name: r.Name, Path: "cdn", Detail: "The CDN proxies " + r.Name + " to " + f.name + " (" + r.Content + ")"})
			}
		}
	}
	return out
}

// serverLinks words the stored links between Servers the person may see.
func serverLinks(links []serverLink, list []*facts, in pathInput) []EgressRow {
	names := map[string]string{}
	for _, f := range list {
		names[f.env] = f.name
	}
	out := []EgressRow{}
	for _, l := range links {
		from, ok1 := names[l.From]
		to, ok2 := names[l.To]
		if !ok1 || !ok2 {
			continue
		}
		path := "direct"
		if a, err := netip.ParseAddr(l.Remote); err == nil && inRanges(a.Unmap(), in.mesh) {
			path = "mesh"
		} else if err == nil && agentprotocol.ScanRefusal(a) != "" {
			path = "private"
		}
		out = append(out, EgressRow{Kind: "server", EnvironmentID: l.From, Name: from, Path: path,
			Detail: fmt.Sprintf("%s reaches %s at %s on %s %d", from, to, l.Remote, l.Proto, l.Port)})
	}
	return out
}

// readMesh turns the mesh plugins' reports into rows, reported ranges and
// links, with the findings: a peer, route or group with no access rules,
// and a route nobody used for 30 days. Routes are capped before the
// traffic tables are asked about them, in one query. MeshOK says every
// source answered and every check could be made.
func (m *Module) readMesh(ctx context.Context, list []*facts) (l pathLayers) {
	l.Mesh, l.MeshLinks, l.Reported, l.MeshOK = []MeshRow{}, []EgressRow{}, []PluginRanges{}, true
	if m.Mesh == nil {
		return l
	}
	reports, err := m.Mesh(ctx)
	l.MeshOK = err == nil
	l.MeshAvailable = len(reports) > 0
	owner, names := map[string]string{}, map[string]string{}
	for _, f := range list {
		names[f.env] = f.name
		for _, a := range f.owned {
			owner[a.Address] = f.env
		}
	}
	now := m.now()
	type unused struct {
		row    int
		prefix string
	}
	var check []unused
	for _, rep := range reports {
		var ev meshEvidence
		if json.Unmarshal(rep.Raw, &ev) != nil {
			l.MeshOK = false
			continue
		}
		source := clip(rep.Source, 120)
		pr := PluginRanges{Source: source, Ranges: []string{}, Refused: []RefusedRange{}}
		for _, raw := range ev.Ranges {
			if len(pr.Refused) >= meshRangeLimit {
				break
			}
			raw = clip(strings.TrimSpace(raw), 60)
			p, err := netip.ParsePrefix(raw)
			switch {
			case err != nil:
				pr.Refused = append(pr.Refused, RefusedRange{Range: raw, Reason: "Not a range"})
			case meshRangeRefusal(p) != "":
				pr.Refused = append(pr.Refused, RefusedRange{Range: p.Masked().String(), Reason: meshRangeRefusal(p)})
			case slices.Contains(pr.Ranges, p.Masked().String()):
			case len(pr.Ranges) >= meshRangeLimit:
				pr.Refused = append(pr.Refused, RefusedRange{Range: p.Masked().String(), Reason: fmt.Sprintf("More than %d ranges in one report", meshRangeLimit)})
			default:
				pr.Ranges = append(pr.Ranges, p.Masked().String())
			}
		}
		sort.Strings(pr.Ranges)
		if len(pr.Ranges) > 0 || len(pr.Refused) > 0 {
			l.Reported = append(l.Reported, pr)
		}
		n := 0
		add := func(r MeshRow) int {
			if n >= meshLimit {
				return -1
			}
			l.Mesh = append(l.Mesh, r)
			n++
			return len(l.Mesh) - 1
		}
		for _, p := range ev.Peers {
			r := MeshRow{Source: source, Kind: "peer", ID: clip(p.ID, 120), Name: clip(firstNonEmptyStr(p.Name, p.ID), 120), Rules: max(p.Rules, 0), Findings: []string{}}
			if r.ID == "" {
				continue
			}
			if a, err := netip.ParseAddr(strings.TrimSpace(p.Address)); err == nil {
				r.Detail = "Mesh address " + a.Unmap().String()
				if env, found := owner[a.Unmap().String()]; found {
					r.EnvironmentID = env
					l.MeshLinks = append(l.MeshLinks, EgressRow{Kind: "mesh", EnvironmentID: env, Name: names[env], Path: "mesh", Detail: names[env] + " is mesh peer " + r.Name + " at " + a.Unmap().String() + " (" + source + ")"})
				}
			}
			if r.Rules == 0 {
				r.Findings = append(r.Findings, "mesh_no_rules")
			}
			add(r)
		}
		for _, g := range ev.Groups {
			r := MeshRow{Source: source, Kind: "group", ID: clip(g.ID, 120), Name: clip(firstNonEmptyStr(g.Name, g.ID), 120), Rules: max(g.Rules, 0), Findings: []string{}}
			if r.ID == "" {
				continue
			}
			if r.Rules == 0 {
				r.Findings = append(r.Findings, "mesh_no_rules")
			}
			add(r)
		}
		for _, rt := range ev.Routes {
			r := MeshRow{Source: source, Kind: "route", ID: clip(rt.ID, 120), Rules: max(rt.Rules, 0), LastUsed: rt.LastUsed, Findings: []string{}}
			p, err := netip.ParsePrefix(strings.TrimSpace(rt.Network))
			if r.ID == "" || err != nil {
				continue
			}
			p = p.Masked()
			r.Name = p.String()
			r.Detail = "Route to " + p.String()
			if rt.Peer != "" {
				r.Detail += " through " + clip(rt.Peer, 120)
			}
			if r.Rules == 0 {
				r.Findings = append(r.Findings, "mesh_no_rules")
			}
			stale := rt.LastUsed == nil || now.Sub(*rt.LastUsed) > meshUnusedAfter
			if i := add(r); stale && i >= 0 {
				if len(check) < meshRouteChecks {
					check = append(check, unused{i, p.String()})
				} else {
					// Past the cap the plugin's own account decides.
					l.Mesh[i].Findings = append(l.Mesh[i].Findings, "mesh_route_unused")
				}
			}
		}
	}
	if len(check) > 0 && m.DB != nil {
		// The traffic sampler may have seen a route used anyway: one query
		// for every route checked.
		prefixes := make([]string, len(check))
		for i, c := range check {
			prefixes[i] = c.prefix
		}
		used := map[string]bool{}
		err := m.bounded(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT p::text FROM unnest($2::cidr[]) p
 WHERE EXISTS(SELECT 1 FROM sec_flows_hourly WHERE at>$1 AND remote << p) OR EXISTS(SELECT 1 FROM sec_flows WHERE at>$1 AND remote << p)`, now.Add(-meshUnusedAfter), prefixes)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var p string
				if rows.Scan(&p) == nil {
					used[p] = true
				}
			}
			return rows.Err()
		})
		if err != nil {
			// Unknown use is not "unused": those findings stay as they were.
			l.MeshOK = false
			check = nil
		}
		for _, c := range check {
			if !used[c.prefix] {
				l.Mesh[c.row].Findings = append(l.Mesh[c.row].Findings, "mesh_route_unused")
			}
		}
	} else {
		for _, c := range check {
			l.Mesh[c.row].Findings = append(l.Mesh[c.row].Findings, "mesh_route_unused")
		}
	}
	sort.SliceStable(l.Mesh, func(i, j int) bool {
		if l.Mesh[i].Kind != l.Mesh[j].Kind {
			return l.Mesh[i].Kind < l.Mesh[j].Kind
		}
		return l.Mesh[i].Name < l.Mesh[j].Name
	})
	return l
}

// approvedMesh marks each reported set approved when an administrator
// approved exactly it, and returns the ranges that count as mesh. A
// changed set counts again only once approved again.
func approvedMesh(reported []PluginRanges, approved map[string][]string) []netip.Prefix {
	out := []netip.Prefix{}
	for i := range reported {
		want := append([]string(nil), approved[reported[i].Source]...)
		sort.Strings(want)
		reported[i].Approved = len(reported[i].Ranges) > 0 && slices.Equal(want, reported[i].Ranges)
		if !reported[i].Approved {
			continue
		}
		for _, r := range reported[i].Ranges {
			if p, err := netip.ParsePrefix(r); err == nil && meshRangeRefusal(p) == "" {
				out = append(out, p.Masked())
			}
		}
	}
	return out
}

// computeLayers reads the plugins and the traffic tables.
func (m *Module) computeLayers(ctx context.Context, list []*facts) pathLayers {
	l := m.readMesh(ctx, list)
	l.At = m.now().UTC()
	l.Traffic, l.Links, l.TrafficOK = m.readPathTraffic(ctx, list)
	return l
}

// storeLayers keeps what an evaluation read for page views.
func (m *Module) storeLayers(ctx context.Context, l pathLayers) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO fw_path_layers(key,data,computed_at) VALUES('layers',$1,$2)
 ON CONFLICT(tenant_id,key) DO UPDATE SET data=EXCLUDED.data,computed_at=EXCLUDED.computed_at`, raw, l.At)
	return err
}

// storedLayers is what the last evaluation read; ok is false before the
// first one.
func (m *Module) storedLayers(ctx context.Context) (pathLayers, bool) {
	l := pathLayers{Mesh: []MeshRow{}, MeshLinks: []EgressRow{}, Reported: []PluginRanges{}, Traffic: map[string]time.Time{}, Links: []serverLink{}}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT data FROM fw_path_layers WHERE key='layers' LIMIT 1`).Scan(&raw) != nil || json.Unmarshal(raw, &l) != nil {
		return l, false
	}
	if l.Mesh == nil {
		l.Mesh = []MeshRow{}
	}
	if l.Reported == nil {
		l.Reported = []PluginRanges{}
	}
	return l, true
}

// egressMismatch is a Proxmox guest whose outbound path differs from the
// one its profile asks for. An unknown path is not one.
func egressMismatch(g GuestEgress) bool {
	return g.Expected != "" && g.Egress != "unknown" && g.Egress != "" && g.Egress != g.Expected
}

// lastTrafficCell is a CSV cell for LastTraffic.
func lastTrafficCell(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
