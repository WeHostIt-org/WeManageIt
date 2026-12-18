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
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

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
// Interfaces are the pending configuration when changes wait (Proxmox
// answers with interfaces.new), and Changes is Proxmox's diff of the
// running configuration against it. ManagementUnknown says no interface
// could be marked as the management path, so every change asks for the
// risk confirmation.
type NodeNetwork struct {
	Interfaces        []Interface `json:"interfaces"`
	Pending           bool        `json:"pending"`
	Changes           string      `json:"changes,omitempty"`
	ManagementIP      string      `json:"managementIp"`
	ManagementUnknown bool        `json:"managementUnknown"`
	// management are the names on the management path in the running or
	// the pending configuration; changed are those the diff touches.
	management map[string]bool
	changed    map[string]bool
}

var (
	ifaceName  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,20}$`)
	ifaceTypes = []string{"bridge", "bond", "vlan"}
	bondModes  = []string{"balance-rr", "active-backup", "balance-xor", "broadcast", "802.3ad", "balance-tlb", "balance-alb"}
)

// managementAddresses are the addresses the node is reached on: the one
// the cluster knows it by, and the host of WeManageIt's own connection
// when that is this node.
func managementAddresses(ctx context.Context, c *Client, node string) (string, []netip.Addr) {
	addrs := []netip.Addr{}
	known := ""
	var status []struct {
		Type string `json:"type"`
		Name string `json:"name"`
		IP   string `json:"ip"`
	}
	if c.Get(ctx, "/cluster/status", &status) == nil {
		for _, s := range status {
			if a, err := netip.ParseAddr(s.IP); err == nil && s.Type == "node" && s.Name == node {
				known = a.Unmap().String()
				addrs = append(addrs, a.Unmap())
			}
		}
	}
	if u, err := url.Parse(c.base); err == nil {
		host := u.Hostname()
		if a, err := netip.ParseAddr(host); err == nil {
			addrs = append(addrs, a.Unmap())
		} else if host != "" {
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if list, err := net.DefaultResolver.LookupNetIP(rctx, "ip", host); err == nil {
				for _, a := range list {
					addrs = append(addrs, a.Unmap())
				}
			}
			cancel()
		}
	}
	return known, addrs
}

// parseInterfacesText reads interface stanzas from /etc/network/interfaces
// text: names, addresses and what each sits on.
func parseInterfacesText(text string) []Interface {
	out := []Interface{}
	cur := -1
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "iface":
			cur = -1
			if len(f) < 2 || !ifaceName.MatchString(f[1]) {
				continue
			}
			cur = slices.IndexFunc(out, func(it Interface) bool { return it.Iface == f[1] })
			if cur < 0 {
				out = append(out, Interface{Iface: f[1], Ports: []string{}})
				cur = len(out) - 1
			}
		case "auto", "allow-hotplug", "source", "source-directory":
			cur = -1
		case "address":
			if cur >= 0 && len(f) > 1 {
				if pfx, err := netip.ParsePrefix(f[1]); err == nil {
					if pfx.Addr().Is4() {
						out[cur].CIDR = pfx.String()
					} else {
						out[cur].CIDR6 = pfx.String()
					}
				} else if a, err := netip.ParseAddr(f[1]); err == nil {
					if a.Is4() {
						out[cur].CIDR = a.String() + "/32"
					} else {
						out[cur].CIDR6 = a.String() + "/128"
					}
				}
			}
		case "bridge-ports", "bridge_ports", "bond-slaves", "slaves":
			if cur >= 0 {
				for _, p := range f[1:] {
					if ifaceName.MatchString(p) && p != "none" {
						out[cur].Ports = append(out[cur].Ports, p)
					}
				}
			}
		case "vlan-raw-device", "vlan_raw_device":
			if cur >= 0 && len(f) > 1 && ifaceName.MatchString(f[1]) {
				out[cur].VLANDevice = f[1]
			}
		}
	}
	return out
}

// diffSides splits Proxmox's unified diff into the running side's text and
// the names of the interfaces whose stanzas changed.
func diffSides(diff string) (running string, changed map[string]bool) {
	changed = map[string]bool{}
	var b strings.Builder
	stanza := ""
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "@@") || l == "" {
			continue
		}
		mark, body := l[0], l[1:]
		if f := strings.Fields(body); len(f) > 1 && (f[0] == "iface" || f[0] == "auto") && ifaceName.MatchString(f[1]) {
			stanza = f[1]
		}
		if (mark == '+' || mark == '-') && stanza != "" {
			changed[stanza] = true
		}
		if mark == ' ' || mark == '-' {
			b.WriteString(body + "\n")
		}
	}
	return b.String(), changed
}

// onAddress says an interface holds one of addrs, IPv4 or IPv6.
func onAddress(it Interface, addrs []netip.Addr) bool {
	for _, c := range []string{it.CIDR, it.CIDR6} {
		if pfx, err := netip.ParsePrefix(c); err == nil && slices.Contains(addrs, pfx.Addr().Unmap()) {
			return true
		}
	}
	return false
}

// rawDevice is what a dotted VLAN name (eno1.20) sits on.
func rawDevice(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		return name[:i]
	}
	return ""
}

// markManagement names everything on the management path in both
// configurations: the interfaces holding a management address, and what
// carries them (ports, bond slaves, VLAN raw devices, dotted names).
func markManagement(configs [][]Interface, addrs []netip.Addr) map[string]bool {
	mgmt := map[string]bool{}
	for _, list := range configs {
		for _, it := range list {
			if onAddress(it, addrs) {
				mgmt[it.Iface] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, list := range configs {
			for _, it := range list {
				if !mgmt[it.Iface] {
					continue
				}
				for _, p := range append(slices.Clone(it.Ports), it.VLANDevice, rawDevice(it.Iface)) {
					if p != "" && !mgmt[p] {
						mgmt[p], changed = true, true
					}
				}
			}
		}
	}
	return mgmt
}

func (m *Module) readNetwork(ctx context.Context, c *Client, node string) (NodeNetwork, error) {
	out := NodeNetwork{Interfaces: []Interface{}}
	var raw []map[string]any
	changes, err := c.GetChanges(ctx, "/nodes/"+url.PathEscape(node)+"/network", &raw)
	if err != nil {
		return out, err
	}
	known, addrs := managementAddresses(ctx, c, node)
	out.ManagementIP = known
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
		out.Interfaces = append(out.Interfaces, it)
	}
	// What waits is the diff Proxmox sends next to the data.
	running, changed := diffSides(changes)
	out.Pending = strings.TrimSpace(changes) != ""
	out.Changes = clean(changes, 20000)
	out.changed = changed
	out.management = markManagement([][]Interface{out.Interfaces, parseInterfacesText(running)}, addrs)
	out.ManagementUnknown = len(out.management) == 0
	for i := range out.Interfaces {
		out.Interfaces[i].Management = out.management[out.Interfaces[i].Iface]
		if changed[out.Interfaces[i].Iface] {
			out.Interfaces[i].PendingNote = "changed"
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
		if strings.ContainsAny(*in.Comments, "\r\n\x00") || len(*in.Comments) > 200 {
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
	if iface == "" || strings.TrimSpace(confirm) == node {
		return nil
	}
	if n.ManagementUnknown {
		return fmt.Errorf("WeManageIt could not tell which interface carries %s's management path, so any change could cut it. Type %s to change it anyway", node, node)
	}
	if n.management[iface] || n.management[rawDevice(iface)] {
		return fmt.Errorf("%s carries %s's management path: a mistake cuts WeManageIt and you off the node. Type %s to change it anyway", iface, node, node)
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
	if err := pathRisk(n, iface, node, in.RiskConfirm); err != nil {
		platform.Error(w, 409, err.Error())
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
	// The diff names what changes; any of it on the management path, in
	// the running or the pending configuration, is a risk.
	if strings.TrimSpace(in.RiskConfirm) != node {
		if n.ManagementUnknown {
			platform.Error(w, 409, fmt.Sprintf("WeManageIt could not tell which interface carries the management path. Type %s again to apply the changes anyway", node))
			return
		}
		for name := range n.changed {
			if n.management[name] || n.management[rawDevice(name)] {
				platform.Error(w, 409, fmt.Sprintf("The pending changes touch %s, which carries the management path. Type %s again to apply them anyway", name, node))
				return
			}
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
		server = m.nodeServer(s, r.PathValue("id"), node)
	}
	if server == "" || m.HostRun == nil {
		platform.JSON(w, 200, NATStatus{Unavailable: "Set the Server whose agent runs on " + node + " under Provisioning settings to check outbound NAT"})
		return
	}
	exit, out, err := m.nodeRun(r.Context(), server, natScript, 30)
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
