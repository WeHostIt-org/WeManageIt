package firewall

// Network Paths' configured layer beyond proxy routes (docs/NETWORK-PATHS.md):
// the host firewall engines and the Proxmox firewall, DNS records from the
// connected DNS integration (and the names its CDN proxies), the mesh
// plugins' peers, routes and groups (plugin API 14), direct links between
// Servers seen by the traffic sampler, and when a port last had inbound
// traffic. Every source is optional; what a plugin reports is bounded and
// checked before it is used.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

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

// meshUnusedAfter is how long a mesh route may go unused before it is a
// finding.
const meshUnusedAfter = 30 * 24 * time.Hour

// meshLimit bounds what one report may add.
const meshLimit = 2000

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

// engineSummary describes a Server's host firewall engines.
func engineSummary(list []agentprotocol.FirewallEngine) string {
	parts := []string{}
	for _, e := range list {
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
	return "Host firewall: " + strings.Join(parts, ", ")
}

// firewallCell is the Firewall column: the scan, the host firewall engines
// and the Proxmox firewall.
func firewallCell(scan string, f *facts, pve string) string {
	parts := []string{scan}
	if e := engineSummary(f.engines); e != "" {
		parts = append(parts, e)
	}
	if pve != "" {
		parts = append(parts, pve)
	}
	return strings.Join(parts, "; ")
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

// lastTraffic sets each row's latest inbound traffic on its port, from
// the traffic sampler's flows of the last 30 days.
func (m *Module) lastTraffic(ctx context.Context, rows []PathRow) {
	if len(rows) == 0 {
		return
	}
	envs := map[string]bool{}
	for _, r := range rows {
		envs[r.EnvironmentID] = true
	}
	list := make([]string, 0, len(envs))
	for e := range envs {
		list = append(list, e)
	}
	since := m.now().Add(-30 * 24 * time.Hour)
	q, err := m.DB.Query(ctx, `SELECT environment_id::text,proto,port,max(at) FROM (
 SELECT environment_id,proto,port,at FROM sec_flows WHERE direction='in' AND at>$1 AND environment_id::text=ANY($2)
 UNION ALL SELECT environment_id,proto,port,at FROM sec_flows_hourly WHERE direction='in' AND at>$1 AND environment_id::text=ANY($2)) f
 GROUP BY environment_id,proto,port`, since, list)
	if err != nil {
		return
	}
	defer q.Close()
	seen := map[string]time.Time{}
	for q.Next() {
		var env, proto string
		var port int
		var at time.Time
		if q.Scan(&env, &proto, &port, &at) == nil {
			seen[serviceTarget(env, strings.ToLower(proto), port)] = at
		}
	}
	for i := range rows {
		if at, ok := seen[serviceTarget(rows[i].EnvironmentID, rows[i].Proto, rows[i].Port)]; ok {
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

// serverLinks lists direct links between Servers: outbound flows of the
// last 24 hours to another Server's own address.
func (m *Module) serverLinks(ctx context.Context, list []*facts, in pathInput) []EgressRow {
	owner, names := map[string]string{}, map[string]string{}
	envs := []string{}
	for _, f := range list {
		names[f.env] = f.name
		envs = append(envs, f.env)
		for _, a := range f.owned {
			owner[a.Address] = f.env
		}
	}
	out := []EgressRow{}
	if len(owner) == 0 {
		return out
	}
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,host(remote),proto,port FROM sec_flows
 WHERE direction='out' AND at>$1 AND environment_id::text=ANY($2) GROUP BY 1,2,3,4 LIMIT 5000`, m.now().Add(-24*time.Hour), envs)
	if err != nil {
		return out
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var env, remote, proto string
		var port int
		if rows.Scan(&env, &remote, &proto, &port) != nil {
			continue
		}
		to, ok := owner[remote]
		if !ok || to == env || seen[env+"/"+to+"/"+proto+"/"+fmt.Sprint(port)] {
			continue
		}
		seen[env+"/"+to+"/"+proto+"/"+fmt.Sprint(port)] = true
		path := "direct"
		if a, err := netip.ParseAddr(remote); err == nil && inRanges(a.Unmap(), in.mesh) {
			path = "mesh"
		} else if err == nil && agentprotocol.ScanRefusal(a) != "" {
			path = "private"
		}
		out = append(out, EgressRow{Kind: "server", EnvironmentID: env, Name: names[env], Path: path,
			Detail: fmt.Sprintf("%s reaches %s at %s on %s %d", names[env], names[to], remote, proto, port)})
	}
	return out
}

// readMesh turns the mesh plugins' reports into rows, mesh ranges and
// links, with the findings: a peer, route or group with no access rules,
// and a route nobody used for 30 days. ok says every source answered.
func (m *Module) readMesh(ctx context.Context, list []*facts) (rows []MeshRow, ranges []netip.Prefix, links []EgressRow, available, ok bool) {
	rows, links = []MeshRow{}, []EgressRow{}
	if m.Mesh == nil {
		return rows, nil, links, false, true
	}
	reports, err := m.Mesh(ctx)
	ok = err == nil
	available = len(reports) > 0
	owner, names := map[string]string{}, map[string]string{}
	for _, f := range list {
		names[f.env] = f.name
		for _, a := range f.owned {
			owner[a.Address] = f.env
		}
	}
	now := m.now()
	for _, rep := range reports {
		var ev meshEvidence
		if json.Unmarshal(rep.Raw, &ev) != nil {
			ok = false
			continue
		}
		source := clip(rep.Source, 120)
		for i, r := range ev.Ranges {
			if p, err := netip.ParsePrefix(strings.TrimSpace(r)); err == nil && i < 20 {
				ranges = append(ranges, p.Masked())
			}
		}
		n := 0
		add := func(r MeshRow) {
			if n < meshLimit {
				rows = append(rows, r)
				n++
			}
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
					links = append(links, EgressRow{Kind: "mesh", EnvironmentID: env, Name: names[env], Path: "mesh", Detail: names[env] + " is mesh peer " + r.Name + " at " + a.Unmap().String() + " (" + source + ")"})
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
			if rt.LastUsed == nil || now.Sub(*rt.LastUsed) > meshUnusedAfter {
				// The traffic sampler may have seen it used anyway.
				var used bool
				_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sec_flows_hourly WHERE at>$1 AND remote << $2::cidr) OR EXISTS(SELECT 1 FROM sec_flows WHERE at>$1 AND remote << $2::cidr)`,
					now.Add(-meshUnusedAfter), p.String()).Scan(&used)
				if !used {
					r.Findings = append(r.Findings, "mesh_route_unused")
				}
			}
			add(r)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		return rows[i].Name < rows[j].Name
	})
	return rows, ranges, links, available, ok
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
