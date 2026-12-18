package proxmox

// Egress (Phase 6): how each guest reaches out, for Network Paths. A guest
// on a bridge with a physical port (or a bond or VLAN on one) has an
// uplink; a guest only on bridges without one is internal; a node whose
// network cannot be read leaves its guests unknown. Each node's network is
// read at most every 15 minutes.

import (
	"context"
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
}

type bridgeCache struct {
	mu   sync.Mutex
	at   map[string]time.Time
	upl  map[string]map[string]bool // cluster/node -> bridge -> has uplink
	fail map[string]bool
}

var bridges bridgeCache

// uplinks reads which of a node's bridges have a physical way out.
func uplinks(ctx context.Context, c *Client, node string) (map[string]bool, error) {
	var ifaces []struct {
		Iface  string `json:"iface"`
		Type   string `json:"type"`
		Ports  string `json:"bridge_ports"`
		Slaves string `json:"slaves"`
		Raw    string `json:"vlan-raw-device"`
	}
	if err := c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/network", &ifaces); err != nil {
		return nil, err
	}
	physical := map[string]bool{}
	for _, i := range ifaces {
		if i.Type == "eth" || i.Type == "bond" {
			physical[i.Iface] = true
		}
	}
	for _, i := range ifaces {
		if i.Type == "vlan" && physical[i.Raw] || i.Type == "vlan" && physical[strings.Split(i.Iface, ".")[0]] {
			physical[i.Iface] = true
		}
	}
	out := map[string]bool{}
	for _, i := range ifaces {
		if i.Type != "bridge" && i.Type != "OVSBridge" {
			continue
		}
		up := false
		for _, p := range strings.Fields(i.Ports) {
			if physical[p] {
				up = true
			}
		}
		out[i.Iface] = up
	}
	return out, nil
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
		var c *Client
		for _, n := range inv.Nodes {
			key := cl.id + "/" + n.Name
			bridges.mu.Lock()
			if bridges.at == nil {
				bridges.at, bridges.upl, bridges.fail = map[string]time.Time{}, map[string]map[string]bool{}, map[string]bool{}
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
			bridges.mu.Lock()
			bridges.at[key], bridges.upl[key], bridges.fail[key] = time.Now(), up, err != nil
			bridges.mu.Unlock()
		}
		for _, g := range inv.Guests {
			if g.Template {
				continue
			}
			p := GuestPath{Cluster: cl.name, VMID: g.VMID, Name: guestName(g), Node: g.Node, Bridges: g.Bridges, Egress: "unknown", Firewall: g.NICFirewall}
			if s, ok := servers[strconv.Itoa(g.VMID)]; ok {
				p.EnvironmentID = s.ID
			}
			bridges.mu.Lock()
			up, ok := bridges.upl[cl.id+"/"+g.Node]
			failed := bridges.fail[cl.id+"/"+g.Node]
			bridges.mu.Unlock()
			if ok && !failed && len(g.Bridges) > 0 {
				p.Egress = "internal"
				for _, b := range g.Bridges {
					if up[b] {
						p.Egress = "uplink"
					}
				}
			}
			out = append(out, p)
		}
	}
	return out, nil
}
