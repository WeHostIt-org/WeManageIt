package proxmox

// Network (Phase 4): node bridges, bonds and VLANs through Proxmox's
// pending changes with apply and revert, a warning before a change could
// cut the node's management path, SDN zones, VNets and subnets (a Simple
// zone with SNAT and DHCP gives internal-only guests outbound access), and
// a read-only check of outbound NAT through the node's agent. WeManageIt
// sends only the fields that change, so adopting a bridge made by hand
// changes nothing.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

func (m *Module) registerNetwork(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/network", m.nodeNetwork)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/network", m.changeInterface)
	mux.HandleFunc("PUT /api/proxmox/{id}/nodes/{node}/network/{iface}", m.changeInterface)
	mux.HandleFunc("DELETE /api/proxmox/{id}/nodes/{node}/network/{iface}", m.removeInterface)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/network/apply", m.applyNetwork)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/network/revert", m.revertNetwork)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/nat", m.natStatus)
	mux.HandleFunc("GET /api/proxmox/{id}/sdn", m.sdnState)
	mux.HandleFunc("POST /api/proxmox/{id}/sdn/simple", m.sdnSimple)
	mux.HandleFunc("POST /api/proxmox/{id}/sdn/apply", m.sdnApply)
}

// Interface is a node's network interface.
type Interface struct {
	Iface       string   `json:"iface"`
	Type        string   `json:"type"`
	Method      string   `json:"method"`
	CIDR        string   `json:"cidr,omitempty"`
	Gateway     string   `json:"gateway,omitempty"`
	CIDR6       string   `json:"cidr6,omitempty"`
	Gateway6    string   `json:"gateway6,omitempty"`
	Ports       []string `json:"ports"`
	BondMode    string   `json:"bondMode,omitempty"`
	VLANID      int      `json:"vlanId,omitempty"`
	VLANDevice  string   `json:"vlanDevice,omitempty"`
	VLANAware   bool     `json:"vlanAware,omitempty"`
	Autostart   bool     `json:"autostart"`
	Active      bool     `json:"active"`
	Comments    string   `json:"comments,omitempty"`
	Management  bool     `json:"management"`
	MTU         int      `json:"mtu,omitempty"`
	PendingNote string   `json:"pending,omitempty"`
}

// NodeNetwork is a node's interfaces and whether changes wait to apply.
type NodeNetwork struct {
	Interfaces   []Interface `json:"interfaces"`
	Pending      bool        `json:"pending"`
	ManagementIP string      `json:"managementIp"`
}

var (
	ifaceName  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,20}$`)
	ifaceTypes = []string{"bridge", "bond", "vlan"}
	bondModes  = []string{"balance-rr", "active-backup", "balance-xor", "broadcast", "802.3ad", "balance-tlb", "balance-alb"}
)

func (m *Module) readNetwork(ctx context.Context, c *Client, node string) (NodeNetwork, error) {
	out := NodeNetwork{Interfaces: []Interface{}}
	var raw []map[string]any
	if err := c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/network", &raw); err != nil {
		return out, err
	}
	// The node's management address is the one the cluster knows it by.
	var status []struct {
		Type string `json:"type"`
		Name string `json:"name"`
		IP   string `json:"ip"`
	}
	if c.Get(ctx, "/cluster/status", &status) == nil {
		for _, s := range status {
			if s.Type == "node" && s.Name == node {
				if _, err := netip.ParseAddr(s.IP); err == nil {
					out.ManagementIP = s.IP
				}
			}
		}
	}
	str := func(v map[string]any, k string) string { s, _ := v[k].(string); return clean(s, 200) }
	num := func(v map[string]any, k string) int { n, _ := strconv.Atoi(fmt.Sprint(v[k])); return n }
	for _, v := range raw {
		it := Interface{Iface: str(v, "iface"), Type: str(v, "type"), Method: str(v, "method"), CIDR: str(v, "cidr"), Gateway: str(v, "gateway"),
			CIDR6: str(v, "cidr6"), Gateway6: str(v, "gateway6"), BondMode: str(v, "bond_mode"), VLANID: num(v, "vlan-id"), VLANDevice: str(v, "vlan-raw-device"),
			VLANAware: num(v, "bridge_vlan_aware") == 1, Autostart: num(v, "autostart") == 1, Active: num(v, "active") == 1, Comments: str(v, "comments"),
			MTU: num(v, "mtu"), Ports: []string{}}
		if !ifaceName.MatchString(it.Iface) {
			continue
		}
		for _, p := range strings.Fields(str(v, "bridge_ports") + " " + str(v, "slaves")) {
			if ifaceName.MatchString(p) {
				it.Ports = append(it.Ports, p)
			}
		}
		// Proxmox marks what waits in interfaces.new with pending fields.
		if p, ok := v["pending"].(map[string]any); ok && len(p) > 0 {
			keys := []string{}
			for k := range p {
				keys = append(keys, clean(k, 40))
			}
			slices.Sort(keys)
			it.PendingNote = strings.Join(keys, ", ")
			out.Pending = true
		}
		if out.ManagementIP != "" && it.CIDR != "" {
			if pfx, err := netip.ParsePrefix(it.CIDR); err == nil && pfx.Addr().String() == out.ManagementIP {
				it.Management = true
			}
		}
		out.Interfaces = append(out.Interfaces, it)
	}
	// What carries the management interface is part of the path too.
	for changed := true; changed; {
		changed = false
		for i := range out.Interfaces {
			if !out.Interfaces[i].Management {
				continue
			}
			for _, p := range append(slices.Clone(out.Interfaces[i].Ports), out.Interfaces[i].VLANDevice) {
				for j := range out.Interfaces {
					if out.Interfaces[j].Iface == p && !out.Interfaces[j].Management {
						out.Interfaces[j].Management, changed = true, true
					}
				}
			}
		}
	}
	slices.SortFunc(out.Interfaces, func(a, b Interface) int { return strings.Compare(a.Iface, b.Iface) })
	return out, nil
}

func (m *Module) nodeNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	n, err := m.readNetwork(r.Context(), c, r.PathValue("node"))
	if err != nil {
		platform.Error(w, 502, "Could not read the network: "+err.Error())
		return
	}
	platform.JSON(w, 200, n)
}

// InterfaceInput creates or changes a bridge, bond or VLAN. Only set
// fields are sent. RiskConfirm is the node's name, needed when the change
// touches the management path.
type InterfaceInput struct {
	Iface       string   `json:"iface"`
	Type        string   `json:"type"`
	CIDR        string   `json:"cidr"`
	Gateway     string   `json:"gateway"`
	Ports       []string `json:"ports"`
	BondMode    string   `json:"bondMode"`
	VLANID      int      `json:"vlanId"`
	VLANDevice  string   `json:"vlanDevice"`
	VLANAware   *bool    `json:"vlanAware"`
	Autostart   *bool    `json:"autostart"`
	MTU         int      `json:"mtu"`
	Comments    *string  `json:"comments"`
	RiskConfirm string   `json:"riskConfirm"`
}

// interfaceForm checks an interface change and builds Proxmox's form.
func interfaceForm(in InterfaceInput, create bool) (url.Values, error) {
	f := url.Values{}
	if create {
		if !ifaceName.MatchString(in.Iface) || !slices.Contains(ifaceTypes, in.Type) {
			return nil, errors.New("Name a bridge, bond or VLAN interface")
		}
		f.Set("iface", in.Iface)
		f.Set("type", in.Type)
	}
	if in.CIDR != "" {
		if _, err := netip.ParsePrefix(in.CIDR); err != nil {
			return nil, errors.New("Give the address as address/prefix, such as 10.0.0.2/24")
		}
		f.Set("cidr", in.CIDR)
	}
	if in.Gateway != "" {
		if _, err := netip.ParseAddr(in.Gateway); err != nil {
			return nil, errors.New("Give the gateway as an address")
		}
		f.Set("gateway", in.Gateway)
	}
	for _, p := range in.Ports {
		if !ifaceName.MatchString(p) {
			return nil, errors.New("Name the ports as interfaces")
		}
	}
	if len(in.Ports) > 0 {
		switch in.Type {
		case "bond":
			f.Set("slaves", strings.Join(in.Ports, " "))
		default:
			f.Set("bridge_ports", strings.Join(in.Ports, " "))
		}
	}
	if in.BondMode != "" {
		if !slices.Contains(bondModes, in.BondMode) {
			return nil, errors.New("Choose a bond mode")
		}
		f.Set("bond_mode", in.BondMode)
	}
	if in.VLANID != 0 {
		if in.VLANID < 1 || in.VLANID > 4094 {
			return nil, errors.New("Give a VLAN tag from 1 to 4094")
		}
		f.Set("vlan-id", strconv.Itoa(in.VLANID))
	}
	if in.VLANDevice != "" {
		if !ifaceName.MatchString(in.VLANDevice) {
			return nil, errors.New("Name the VLAN's device")
		}
		f.Set("vlan-raw-device", in.VLANDevice)
	}
	if in.MTU != 0 {
		if in.MTU < 1280 || in.MTU > 65520 {
			return nil, errors.New("Give an MTU from 1280 to 65520")
		}
		f.Set("mtu", strconv.Itoa(in.MTU))
	}
	b := func(v bool) string { return map[bool]string{true: "1", false: "0"}[v] }
	if in.VLANAware != nil {
		f.Set("bridge_vlan_aware", b(*in.VLANAware))
	}
	if in.Autostart != nil {
		f.Set("autostart", b(*in.Autostart))
	}
	if in.Comments != nil {
		if strings.ContainsAny(*in.Comments, "\r\n") || len(*in.Comments) > 200 {
			return nil, errors.New("Keep the comment to one line")
		}
		f.Set("comments", *in.Comments)
	}
	if !create && len(f) == 0 {
		return nil, errors.New("Nothing to change")
	}
	return f, nil
}

// pathRisk says whether a change to iface touches the management path,
// and refuses it unless the node's name was typed for it.
func pathRisk(n NodeNetwork, iface, node, confirm string) error {
	for _, it := range n.Interfaces {
		if it.Iface == iface && it.Management && strings.TrimSpace(confirm) != node {
			return fmt.Errorf("%s carries %s's management address %s: a mistake cuts WeManageIt and you off the node. Type %s to change it anyway", iface, node, n.ManagementIP, node)
		}
	}
	return nil
}

func (m *Module) changeInterface(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	var in InterfaceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	create := r.Method == "POST"
	if !create {
		in.Iface = r.PathValue("iface")
		if !ifaceName.MatchString(in.Iface) {
			platform.Error(w, 400, "Choose an interface")
			return
		}
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	n, err := m.readNetwork(ctx, c, node)
	if err != nil {
		platform.Error(w, 502, "Could not read the network: "+err.Error())
		return
	}
	exists := slices.ContainsFunc(n.Interfaces, func(it Interface) bool { return it.Iface == in.Iface })
	if create == exists {
		platform.Error(w, 409, map[bool]string{true: in.Iface + " exists already", false: "No interface " + in.Iface}[create])
		return
	}
	if !create {
		i := slices.IndexFunc(n.Interfaces, func(it Interface) bool { return it.Iface == in.Iface })
		in.Type = n.Interfaces[i].Type
		if !slices.Contains(ifaceTypes, in.Type) {
			platform.Error(w, 409, "Physical interfaces are changed in Proxmox")
			return
		}
	}
	form, err := interfaceForm(in, create)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// A new interface over a port of the management path changes it too.
	for _, p := range append(slices.Clone(in.Ports), in.Iface, in.VLANDevice) {
		if err := pathRisk(n, p, node, in.RiskConfirm); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	if !create {
		// Proxmox's PUT replaces the interface: send what it has with the
		// change, so what was made by hand stays as it is.
		form.Set("type", in.Type)
		i := slices.IndexFunc(n.Interfaces, func(it Interface) bool { return it.Iface == in.Iface })
		keepInterface(form, n.Interfaces[i])
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.network.change", "Change "+in.Iface+" on "+node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	path := "/nodes/" + url.PathEscape(node) + "/network"
	if create {
		err = c.Post(ctx, path, form, nil)
	} else {
		err = c.Put(ctx, path+"/"+url.PathEscape(in.Iface), form, nil)
	}
	m.networkAudit(r, "proxmox.network.change", cluster+"/"+node+"/"+in.Iface, err, map[string]any{"create": create, "fields": keysOf(form)})
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]string{"status": "pending", "message": "The change waits in Proxmox's pending network configuration until it is applied."})
}

// keepInterface fills a replacing PUT with what the interface already has.
func keepInterface(f url.Values, it Interface) {
	set := func(k, v string) {
		if _, ok := f[k]; !ok && v != "" {
			f.Set(k, v)
		}
	}
	set("cidr", it.CIDR)
	set("gateway", it.Gateway)
	set("cidr6", it.CIDR6)
	set("gateway6", it.Gateway6)
	if it.Type == "bond" {
		set("slaves", strings.Join(it.Ports, " "))
	} else {
		set("bridge_ports", strings.Join(it.Ports, " "))
	}
	set("bond_mode", it.BondMode)
	set("vlan-raw-device", it.VLANDevice)
	if it.VLANID != 0 {
		set("vlan-id", strconv.Itoa(it.VLANID))
	}
	if it.MTU != 0 {
		set("mtu", strconv.Itoa(it.MTU))
	}
	if it.VLANAware {
		set("bridge_vlan_aware", "1")
	}
	if it.Autostart {
		set("autostart", "1")
	}
	set("comments", it.Comments)
}

func keysOf(f url.Values) []string {
	out := []string{}
	for k := range f {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (m *Module) networkAudit(r *http.Request, action, resource string, err error, details map[string]any) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
		if details == nil {
			details = map[string]any{}
		}
		details["error"] = clean(err.Error(), 300)
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, action, resource, outcome, details))
}

// NetworkConfirm confirms a removal or an apply: Confirm is the
// interface's or node's name, RiskConfirm the node's name when the
// management path is touched.
type NetworkConfirm struct {
	Confirm     string `json:"confirm"`
	RiskConfirm string `json:"riskConfirm"`
}

func (m *Module) removeInterface(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	var in NetworkConfirm
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, node, iface := r.Context(), r.PathValue("id"), r.PathValue("node"), r.PathValue("iface")
	if !ifaceName.MatchString(iface) || strings.TrimSpace(in.Confirm) != iface {
		platform.Error(w, 400, "Type "+iface+" to confirm")
		return
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	n, err := m.readNetwork(ctx, c, node)
	if err != nil {
		platform.Error(w, 502, "Could not read the network: "+err.Error())
		return
	}
	i := slices.IndexFunc(n.Interfaces, func(it Interface) bool { return it.Iface == iface })
	if i < 0 || !slices.Contains(ifaceTypes, n.Interfaces[i].Type) {
		platform.Error(w, 404, "No bridge, bond or VLAN "+iface)
		return
	}
	// The management path is never removed from here: there is no way
	// back without the node's console.
	if n.Interfaces[i].Management {
		platform.Error(w, 409, iface+" carries the management path to "+node+"; it cannot be removed from WeManageIt")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.network.change", "Remove "+iface+" on "+node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	err = c.Delete(ctx, "/nodes/"+url.PathEscape(node)+"/network/"+url.PathEscape(iface), nil)
	m.networkAudit(r, "proxmox.network.remove", cluster+"/"+node+"/"+iface, err, nil)
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]string{"status": "pending"})
}

func (m *Module) applyNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	var in NetworkConfirm
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	if strings.TrimSpace(in.Confirm) != node {
		platform.Error(w, 400, "Type "+node+" to confirm")
		return
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	n, err := m.readNetwork(ctx, c, node)
	if err != nil {
		platform.Error(w, 502, "Could not read the network: "+err.Error())
		return
	}
	if !n.Pending {
		platform.Error(w, 409, "No changes wait on "+node)
		return
	}
	for _, it := range n.Interfaces {
		if it.PendingNote != "" && it.Management && strings.TrimSpace(in.RiskConfirm) != node {
			platform.Error(w, 409, fmt.Sprintf("The pending changes touch %s, which carries the management address. Type %s again to apply them anyway", it.Iface, node))
			return
		}
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.network.apply", "Apply network changes on "+node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	var upid any
	err = c.Put(ctx, "/nodes/"+url.PathEscape(node)+"/network", url.Values{}, &upid)
	m.networkAudit(r, "proxmox.network.apply", cluster+"/"+node, err, nil)
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	m.repoll(cluster)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) revertNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	err = c.Delete(ctx, "/nodes/"+url.PathEscape(node)+"/network", nil)
	m.networkAudit(r, "proxmox.network.revert", cluster+"/"+node, err, nil)
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// NATStatus says whether a node forwards and masquerades, read through
// its agent.
type NATStatus struct {
	Forwarding  bool   `json:"forwarding"`
	Masquerade  bool   `json:"masquerade"`
	Source      string `json:"source"`
	Unavailable string `json:"unavailable,omitempty"`
}

// natScript only reads: the forwarding switch and NAT rules.
const natScript = `f=$(cat /proc/sys/net/ipv4/ip_forward 2>/dev/null)
echo "forward=$f"
if command -v nft >/dev/null 2>&1 && nft list ruleset 2>/dev/null | grep -q masquerade; then echo masquerade=nft; fi
if command -v iptables-save >/dev/null 2>&1 && iptables-save -t nat 2>/dev/null | grep -q MASQUERADE; then echo masquerade=iptables; fi
`

func parseNAT(out string) NATStatus {
	s := NATStatus{}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "forward=1":
			s.Forwarding = true
		case strings.HasPrefix(l, "masquerade=") && !s.Masquerade:
			s.Masquerade, s.Source = true, strings.TrimPrefix(l, "masquerade=")
		}
	}
	return s
}

func (m *Module) natStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	node := r.PathValue("node")
	s, err := m.provisionSettings(r.Context())
	server := ""
	if err == nil {
		server = s.NodeServers[node]
	}
	if server == "" || m.HostRun == nil {
		platform.JSON(w, 200, NATStatus{Unavailable: "Set the Server whose agent runs on " + node + " under Provisioning settings to check outbound NAT"})
		return
	}
	exit, out, err := m.HostRun(r.Context(), server, natScript, 30)
	if err != nil || exit != 0 {
		platform.JSON(w, 200, NATStatus{Unavailable: "The agent could not read it: " + clean(errString(err)+" "+out, 200)})
		return
	}
	platform.JSON(w, 200, parseNAT(out))
}

// SDN is the cluster's software-defined network.
type SDN struct {
	Zones   []map[string]any `json:"zones"`
	VNets   []map[string]any `json:"vnets"`
	Subnets []map[string]any `json:"subnets"`
	Pending bool             `json:"pending"`
}

// sdnFields are the fields shown; anything else Proxmox answers is left out.
var sdnFields = []string{"zone", "type", "dhcp", "ipam", "vnet", "tag", "alias", "subnet", "cidr", "gateway", "snat", "dhcp-range", "pending", "state", "nodes", "bridge"}

func pickSDN(v map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range sdnFields {
		if x, ok := v[k]; ok {
			switch t := x.(type) {
			case string:
				out[k] = clean(t, 300)
			case float64, bool:
				out[k] = t
			case []any:
				items := []string{}
				for _, i := range t {
					items = append(items, clean(fmt.Sprint(i), 100))
				}
				out[k] = items
			case map[string]any:
				out[k] = true
			}
		}
	}
	return out
}

func (m *Module) sdnState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := SDN{Zones: []map[string]any{}, VNets: []map[string]any{}, Subnets: []map[string]any{}}
	var zones, vnets []map[string]any
	if err := c.Get(ctx, "/cluster/sdn/zones?pending=1", &zones); err != nil {
		platform.Error(w, 502, "Could not read SDN: "+err.Error())
		return
	}
	_ = c.Get(ctx, "/cluster/sdn/vnets?pending=1", &vnets)
	for _, z := range zones {
		p := pickSDN(z)
		if p["pending"] != nil || p["state"] != nil {
			out.Pending = true
		}
		out.Zones = append(out.Zones, p)
	}
	for _, v := range vnets {
		p := pickSDN(v)
		if p["pending"] != nil || p["state"] != nil {
			out.Pending = true
		}
		out.VNets = append(out.VNets, p)
		name, _ := v["vnet"].(string)
		if !ifaceName.MatchString(name) {
			continue
		}
		var subnets []map[string]any
		if c.Get(ctx, "/cluster/sdn/vnets/"+url.PathEscape(name)+"/subnets?pending=1", &subnets) == nil {
			for _, s := range subnets {
				ps := pickSDN(s)
				ps["vnet"] = name
				out.Subnets = append(out.Subnets, ps)
			}
		}
	}
	platform.JSON(w, 200, out)
}

// SimpleNetwork makes a Simple zone with one VNet and a subnet with SNAT
// and DHCP: internal-only guests with outbound access.
type SimpleNetwork struct {
	Zone      string `json:"zone"`
	VNet      string `json:"vnet"`
	CIDR      string `json:"cidr"`
	Gateway   string `json:"gateway"`
	DHCPStart string `json:"dhcpStart"`
	DHCPEnd   string `json:"dhcpEnd"`
	SNAT      bool   `json:"snat"`
}

var sdnName = regexp.MustCompile(`^[a-z][a-z0-9]{0,7}$`)

func simpleForms(in SimpleNetwork) (zone, vnet, subnet url.Values, err error) {
	pfx, perr := netip.ParsePrefix(in.CIDR)
	gw, gerr := netip.ParseAddr(in.Gateway)
	switch {
	case !sdnName.MatchString(in.Zone) || !sdnName.MatchString(in.VNet):
		return nil, nil, nil, errors.New("Name the zone and VNet with up to 8 lowercase letters and digits, starting with a letter")
	case perr != nil || pfx != pfx.Masked() || !pfx.Addr().Is4():
		return nil, nil, nil, errors.New("Give the subnet as an IPv4 network, such as 10.0.50.0/24")
	case gerr != nil || !pfx.Contains(gw):
		return nil, nil, nil, errors.New("Give a gateway inside the subnet")
	}
	zone = url.Values{"zone": {in.Zone}, "type": {"simple"}, "ipam": {"pve"}}
	vnet = url.Values{"vnet": {in.VNet}, "zone": {in.Zone}}
	subnet = url.Values{"subnet": {pfx.String()}, "type": {"subnet"}, "gateway": {gw.String()}}
	if in.SNAT {
		subnet.Set("snat", "1")
	}
	if in.DHCPStart != "" || in.DHCPEnd != "" {
		a, aerr := netip.ParseAddr(in.DHCPStart)
		b, berr := netip.ParseAddr(in.DHCPEnd)
		if aerr != nil || berr != nil || !pfx.Contains(a) || !pfx.Contains(b) || b.Less(a) || (gw.Compare(a) >= 0 && gw.Compare(b) <= 0) {
			return nil, nil, nil, errors.New("Give a DHCP range inside the subnet that leaves out the gateway")
		}
		zone.Set("dhcp", "dnsmasq")
		subnet.Set("dhcp-range", "start-address="+a.String()+",end-address="+b.String())
	}
	return zone, vnet, subnet, nil
}

func (m *Module) sdnSimple(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SimpleNetwork
	if !platform.Decode(w, r, &in) {
		return
	}
	zone, vnet, subnet, err := simpleForms(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.network.sdn", "Add SDN zone "+in.Zone); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	err = c.Post(ctx, "/cluster/sdn/zones", zone, nil)
	if err == nil {
		err = c.Post(ctx, "/cluster/sdn/vnets", vnet, nil)
	}
	if err == nil {
		err = c.Post(ctx, "/cluster/sdn/vnets/"+url.PathEscape(in.VNet)+"/subnets", subnet, nil)
	}
	m.networkAudit(r, "proxmox.network.sdn", cluster+"/"+in.Zone, err, map[string]any{"vnet": in.VNet, "cidr": in.CIDR, "snat": in.SNAT})
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error()+". What was made before stays pending; remove it in Proxmox or apply it.")
		return
	}
	platform.JSON(w, 200, map[string]string{"status": "pending", "message": "Apply SDN to bring the zone up on the nodes."})
}

func (m *Module) sdnApply(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in NetworkConfirm
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&name) != nil {
		platform.Error(w, 404, "Integration not found")
		return
	}
	if strings.TrimSpace(in.Confirm) != name {
		platform.Error(w, 400, "Type "+name+" to confirm")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.network.sdn", "Apply SDN on "+name); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var upid any
	err = c.Put(ctx, "/cluster/sdn", url.Values{}, &upid)
	m.networkAudit(r, "proxmox.network.sdn-apply", cluster, err, nil)
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
