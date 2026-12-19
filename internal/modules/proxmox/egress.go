package proxmox

// Egress (Phase 6): how each guest reaches out, for Network Paths. A guest
// on a bridge with a physical port (or a bond or VLAN on one) has an
// uplink; a guest only on bridges without one is internal; a node whose
// network cannot be read leaves its guests unknown. Each node's network is
// read at most every 15 minutes.

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// guestBridges reads the bridges of a guest's network cards and whether
// every card has the firewall on.
func guestBridges(config map[string]any) ([]string, bool) {
	keys := []string{}
	for k := range config {
		if strings.HasPrefix(k, "net") {
			if _, err := strconv.Atoi(strings.TrimPrefix(k, "net")); err == nil {
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	bridges, all := []string{}, len(keys) > 0
	for _, k := range keys {
		v, _ := config[k].(string)
		fw := false
		for _, part := range strings.Split(v, ",") {
			if b, ok := strings.CutPrefix(part, "bridge="); ok && len(b) <= 64 && !contains2(bridges, b) {
				bridges = append(bridges, b)
			}
			if part == "firewall=1" {
				fw = true
			}
		}
		all = all && fw
	}
	return bridges, all
}

func contains2(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// GuestPath is a guest's way out.
type GuestPath struct {
	Cluster       string
	VMID          int
	Name, Node    string
	EnvironmentID string
	Bridges       []string
	Egress        string
	Firewall      bool
	// Expected is the outbound path the guest's profile asks for, and
	// Profile that profile's name; both empty without one.
	Expected, Profile string
}

type bridgeCache struct {
	mu   sync.Mutex
	at   map[string]time.Time
	upl  map[string]map[string]string // cluster/node -> bridge -> uplink, internal or unknown
	fail map[string]bool
}

var bridges bridgeCache

// netIface is one entry of a node's network.
type netIface struct {
	Iface    string `json:"iface"`
	Type     string `json:"type"`
	Ports    string `json:"bridge_ports"`
	OVSPorts string `json:"ovs_ports"`
	OVSBonds string `json:"ovs_bonds"`
	Slaves   string `json:"slaves"`
	Raw      string `json:"vlan-raw-device"`
	Address  string `json:"address"`
	CIDR     string `json:"cidr"`
	Comments string `json:"comments"`
	Options  []any  `json:"options"`
}

// bridgeEgress says, for each bridge of a node, how a guest on it reaches
// out: "uplink" when a physical port (an Ethernet port, or a Linux or OVS
// bond or VLAN on one) is in the bridge, or when the bridge masquerades
// (its settings name MASQUERADE or SNAT); "unknown" for a bridge without
// ports that has an address of its own (the node may route it); otherwise
// "internal". Answers are hostile: names and lists are bounded.
func bridgeEgress(ifaces []netIface) map[string]string {
	if len(ifaces) > 1000 {
		ifaces = ifaces[:1000]
	}
	physical := map[string]bool{}
	for _, i := range ifaces {
		if i.Type == "eth" {
			physical[i.Iface] = true
		}
	}
	slaves := func(i netIface) []string { return strings.Fields(i.Slaves + " " + i.OVSBonds) }
	// Bonds and VLANs on physical ports, twice for a VLAN on a bond.
	for range 2 {
		for _, i := range ifaces {
			switch i.Type {
			case "bond", "OVSBond":
				for _, s := range slaves(i) {
					if physical[s] {
						physical[i.Iface] = true
					}
				}
			case "vlan":
				if physical[i.Raw] || physical[strings.Split(i.Iface, ".")[0]] {
					physical[i.Iface] = true
				}
			}
		}
	}
	out := map[string]string{}
	for _, i := range ifaces {
		if i.Type != "bridge" && i.Type != "OVSBridge" || len(i.Iface) > 64 {
			continue
		}
		state := "internal"
		ports := strings.Fields(i.Ports + " " + i.OVSPorts)
		for _, p := range ports {
			if physical[p] || physical[strings.Split(p, ".")[0]] {
				state = "uplink"
			}
		}
		if state == "internal" {
			text := strings.ToUpper(i.Comments + " " + fmt.Sprint(i.Options...))
			switch {
			case strings.Contains(text, "MASQUERADE") || strings.Contains(text, "SNAT"):
				state = "uplink"
			case len(ports) == 0 && (i.Address != "" || i.CIDR != ""):
				state = "unknown"
			}
		}
		out[i.Iface] = state
	}
	return out
}

// uplinks reads how each of a node's bridges reaches out.
func uplinks(ctx context.Context, c *Client, node string) (map[string]string, error) {
	var ifaces []netIface
	if err := c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/network", &ifaces); err != nil {
		return nil, err
	}
	return bridgeEgress(ifaces), nil
}

// sdnEgress reads the cluster's SDN VNets and how each reaches out: a
// VNet of a simple zone through a subnet with SNAT is "uplink", one
// without is "internal"; a VLAN or QinQ VNet takes its zone bridge's way
// out on each node ("bridge:<name>"); VXLAN and EVPN VNets are "unknown"
// (their exit is outside what one node shows). No SDN, or SDN that cannot
// be read, gives nothing.
func sdnEgress(ctx context.Context, c *Client) map[string]string {
	out := map[string]string{}
	var zones []struct {
		Zone   string `json:"zone"`
		Type   string `json:"type"`
		Bridge string `json:"bridge"`
	}
	var vnets []struct {
		VNet string `json:"vnet"`
		Zone string `json:"zone"`
	}
	if c.Get(ctx, "/cluster/sdn/zones", &zones) != nil || c.Get(ctx, "/cluster/sdn/vnets", &vnets) != nil {
		return out
	}
	byZone := map[string]int{}
	for i, z := range zones {
		byZone[z.Zone] = i
	}
	for i, v := range vnets {
		if i >= 500 || len(v.VNet) > 64 {
			break
		}
		zi, ok := byZone[v.Zone]
		if !ok {
			continue
		}
		switch z := zones[zi]; z.Type {
		case "simple":
			state := "internal"
			var subnets []struct {
				SNAT any `json:"snat"`
			}
			if c.Get(ctx, "/cluster/sdn/vnets/"+url.PathEscape(v.VNet)+"/subnets", &subnets) != nil {
				state = "unknown"
			}
			for _, s := range subnets {
				if fmt.Sprint(s.SNAT) == "1" || s.SNAT == true {
					state = "uplink"
				}
			}
			out[v.VNet] = state
		case "vlan", "qinq":
			out[v.VNet] = "bridge:" + z.Bridge
		default:
			out[v.VNet] = "unknown"
		}
	}
	return out
}

// GuestPaths lists every cluster's guests and their way out.
func (m *Module) GuestPaths(ctx context.Context) ([]GuestPath, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM proxmox_integrations WHERE inventory IS NOT NULL ORDER BY name`)
	if err != nil {
		return nil, err
	}
	type cl struct{ id, name string }
	list := []cl{}
	for rows.Next() {
		var c cl
		if rows.Scan(&c.id, &c.name) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	out := []GuestPath{}
	for _, cl := range list {
		inv, err := m.Inventory(ctx, cl.id)
		if err != nil {
			continue
		}
		servers := m.servers(ctx, cl.id)
		expected := map[int][2]string{}
		if rows, err := m.DB.Query(ctx, `SELECT g.vmid,p.egress,p.name FROM proxmox_guest_profiles g JOIN proxmox_profiles p ON p.id=g.profile_id
 WHERE g.integration_id::text=$1 AND p.egress<>''`, cl.id); err == nil {
			for rows.Next() {
				var vmid int
				var egress, name string
				if rows.Scan(&vmid, &egress, &name) == nil {
					expected[vmid] = [2]string{egress, name}
				}
			}
			rows.Close()
		}
		var c *Client
		sdn := map[string]string{}
		for _, n := range inv.Nodes {
			key := cl.id + "/" + n.Name
			bridges.mu.Lock()
			if bridges.at == nil {
				bridges.at, bridges.upl, bridges.fail = map[string]time.Time{}, map[string]map[string]string{}, map[string]bool{}
			}
			fresh := time.Since(bridges.at[key]) < 15*time.Minute
			bridges.mu.Unlock()
			if fresh || n.Status != "online" {
				continue
			}
			if c == nil {
				if c, _, err = m.Connect(ctx, cl.id); err != nil {
					c = nil
					break
				}
			}
			up, err := uplinks(ctx, c, n.Name)
			if len(sdn) == 0 {
				sdn = sdnEgress(ctx, c)
			}
			for k, v := range sdn {
				if _, ok := up[k]; !ok && err == nil {
					up[k] = v
				}
			}
			bridges.mu.Lock()
			bridges.at[key], bridges.upl[key], bridges.fail[key] = time.Now(), up, err != nil
			bridges.mu.Unlock()
		}
		for _, g := range inv.Guests {
			if g.Template {
				continue
			}
			p := GuestPath{Cluster: cl.name, VMID: g.VMID, Name: guestName(g), Node: g.Node, Bridges: g.Bridges, Egress: "unknown", Firewall: g.NICFirewall,
				Expected: expected[g.VMID][0], Profile: expected[g.VMID][1]}
			if s, ok := servers[strconv.Itoa(g.VMID)]; ok {
				p.EnvironmentID = s.ID
			}
			bridges.mu.Lock()
			up, ok := bridges.upl[cl.id+"/"+g.Node]
			failed := bridges.fail[cl.id+"/"+g.Node]
			bridges.mu.Unlock()
			if ok && !failed && len(g.Bridges) > 0 {
				p.Egress = guestEgress(up, g.Bridges)
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// guestEgress is a guest's way out from its bridges: an uplink on any of
// them wins; a bridge the node does not show (or one it cannot judge)
// makes the guest unknown rather than internal.
func guestEgress(up map[string]string, list []string) string {
	out := "internal"
	for _, b := range list {
		state, ok := up[b]
		if t, isBridge := strings.CutPrefix(state, "bridge:"); isBridge {
			state, ok = up[t]
			if strings.HasPrefix(state, "bridge:") {
				state = "unknown"
			}
		}
		switch {
		case ok && state == "uplink":
			return "uplink"
		case !ok || state == "unknown":
			out = "unknown"
		}
	}
	return out
}
