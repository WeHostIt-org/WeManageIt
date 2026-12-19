package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/tenancy/workload"
)

// Tenant network fence (stage 8, docs/TENANCY.md "Shared nodes: threat
// model"). Tenant containers join only their tenant's bridge networks, so
// two tenants cannot reach each other on those networks; without more,
// though, each could still reach everything the node reaches: the node's
// own services, its LAN and private ranges (other tenants' and the
// platform's container networks included) and the cloud's instance
// metadata. The agent keeps an nftables table of its own, wmi_tenants,
// that drops traffic from every tenant network (by its subnet and by its
// bridge interface) to:
//
//   - link-local addresses (169.254.0.0/16, fe80::/10), where cloud
//     metadata answers, and the other metadata addresses known
//     (100.100.100.200, 168.63.129.16, fd00:ec2::254);
//   - private ranges (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7)
//     other than the network's own subnet;
//   - other tenant networks, and every Docker network on the node,
//     whatever its range;
//   - the node itself (the input hook): its addresses and services.
//
// Traffic leaving a tenant bridge with a source address outside that
// network's subnets is dropped, so a container cannot pass the subnet
// match by forging its source (tenant containers also run without
// NET_RAW). Replies to connections made to a tenant container (its
// published ports) pass: the established accept matches the reply
// direction only, so a connection a container opened before the fence was
// loaded (after a reboot, containers with a restart policy start before
// the agent) is still dropped packet by packet. The agent also removes the
// connection-tracking entries of each tenant subnet the first time it
// fences it, where the conntrack tool is installed. DNS to the resolvers
// the node itself uses passes, and so does IPv6 neighbour and router
// discovery towards the node. The table is its own, beside Docker's and
// the firewall's: a drop in any table drops, so nothing another table
// accepts can lift it. It is loaded in one nft transaction before every
// tenant task, after a task that may create a network, and every minute
// while tenant networks exist. Without the host root, or when the agent
// does not share the host's network namespace (nft would then load the
// table into the agent's own namespace and fence nothing), the agent
// cannot fence, so it does not report the tenant policy and receives no
// tenant work.

// tenantFenceTable is the nftables table the fence lives in.
const tenantFenceTable = "wmi_tenants"

// tenantFenceEvery is how often the fence is loaded again.
const tenantFenceEvery = time.Minute

// tenantFenceMax bounds the networks one fence lists.
const tenantFenceMax = 4096

var (
	fenceLinkLocal4 = []string{"169.254.0.0/16", "100.100.100.200/32", "168.63.129.16/32"}
	fencePrivate4   = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"}
	fenceLinkLocal6 = []string{"fe80::/10", "fd00:ec2::254/128"}
	fencePrivate6   = []string{"fc00::/7"}
)

// bridgeName is a Linux interface name (at most 15 bytes) the fence may
// write into its script.
var bridgeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)

// fenceNet is one tenant network: its bridge interface and subnets.
type fenceNet struct {
	bridge  string
	subnets []netip.Prefix
}

// fencePlan is what the fence is built from: the node's tenant networks
// and the subnets of every Docker network on it.
type fencePlan struct {
	tenants []fenceNet
	docker  []netip.Prefix
}

// subnets are the subnets of the plan's tenant networks.
func (p fencePlan) subnets() []netip.Prefix {
	var out []netip.Prefix
	for _, n := range p.tenants {
		out = append(out, n.subnets...)
	}
	return out
}

// tenantNetworks reads the node's networks: tenant networks are those
// that carry the tenant label and a name Core gave that tenant.
func (c *Client) tenantNetworks(ctx context.Context) (fencePlan, error) {
	var list []struct {
		ID      string `json:"Id"`
		Name    string
		Driver  string
		Options map[string]string
		Labels  map[string]string
		IPAM    struct {
			Config []struct{ Subnet string }
		}
	}
	if err := c.dockerJSON(ctx, "GET", "/networks", nil, &list); err != nil {
		return fencePlan{}, errors.New("Could not list the tenant networks on this server")
	}
	if len(list) > tenantFenceMax {
		return fencePlan{}, errors.New("Too many networks on this server to fence")
	}
	var plan fencePlan
	for _, n := range list {
		var subnets []netip.Prefix
		for _, cfg := range n.IPAM.Config {
			if p, err := netip.ParsePrefix(cfg.Subnet); err == nil {
				subnets = append(subnets, p.Masked())
			}
		}
		plan.docker = append(plan.docker, subnets...)
		if workload.OwnerOf(n.Labels[workload.Label], n.Name) <= 0 {
			continue
		}
		net := fenceNet{subnets: subnets}
		if n.Driver == "" || n.Driver == "bridge" {
			// Docker names a bridge br-<first 12 characters of the ID>
			// unless the network sets its name (tenants cannot).
			net.bridge = n.Options["com.docker.network.bridge.name"]
			if net.bridge == "" && len(n.ID) >= 12 {
				net.bridge = "br-" + n.ID[:12]
			}
			if !bridgeName.MatchString(net.bridge) {
				return fencePlan{}, errors.New("Could not tell the bridge interface of a tenant network on this server")
			}
		}
		plan.tenants = append(plan.tenants, net)
	}
	sort.Slice(plan.tenants, func(i, j int) bool { return plan.tenants[i].bridge < plan.tenants[j].bridge })
	plan.docker = mergePrefixes(plan.docker)
	return plan, nil
}

// mergePrefixes sorts prefixes and leaves out those another one covers, so
// an nft interval set gets no overlapping elements.
func mergePrefixes(in []netip.Prefix) []netip.Prefix {
	ps := append([]netip.Prefix(nil), in...)
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Bits() != ps[j].Bits() {
			return ps[i].Bits() < ps[j].Bits()
		}
		return ps[i].Addr().Less(ps[j].Addr())
	})
	var out []netip.Prefix
	for _, p := range ps {
		covered := false
		for _, q := range out {
			if q.Overlaps(p) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// prefixStrings splits prefixes into IPv4 and IPv6 text, merged.
func prefixStrings(in []netip.Prefix) (v4, v6 []string) {
	for _, p := range mergePrefixes(in) {
		if p.Addr().Is4() {
			v4 = append(v4, p.String())
		} else {
			v6 = append(v6, p.String())
		}
	}
	return v4, v6
}

// parsedPrefixes parses fixed prefix lists.
func parsedPrefixes(lists ...[]string) []netip.Prefix {
	var out []netip.Prefix
	for _, l := range lists {
		for _, s := range l {
			out = append(out, netip.MustParsePrefix(s))
		}
	}
	return out
}

// hostResolvers are the DNS servers the node uses, from its resolv.conf
// files (systemd-resolved's upstream list included).
func hostResolvers(root string) []netip.Addr {
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	for _, f := range []string{"etc/resolv.conf", "run/systemd/resolve/resolv.conf"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil || len(raw) > 64<<10 {
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(raw))
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 || fields[0] != "nameserver" {
				continue
			}
			a, err := netip.ParseAddr(fields[1])
			if err != nil || a.IsLoopback() || seen[a.Unmap()] || len(out) >= 16 {
				continue
			}
			seen[a.Unmap()] = true
			out = append(out, a.Unmap())
		}
	}
	return out
}

// tenantFenceScript is the nft script for the plan: built from parsed
// addresses and checked interface names only, never from text a tenant
// chose.
func tenantFenceScript(plan fencePlan, resolvers []netip.Addr) string {
	var b strings.Builder
	// Create, then delete and create again in the same transaction: the
	// table is replaced whole, atomically, whether or not it existed.
	b.WriteString("table inet " + tenantFenceTable + " {}\n")
	b.WriteString("delete table inet " + tenantFenceTable + "\n")
	b.WriteString("table inet " + tenantFenceTable + " {\n")
	set := func(name, typ string, items []string) {
		b.WriteString("  set " + name + " {\n    type " + typ + "\n")
		if typ != "ifname" {
			b.WriteString("    flags interval\n")
		}
		if len(items) > 0 {
			b.WriteString("    elements = { " + strings.Join(items, ", ") + " }\n")
		}
		b.WriteString("  }\n")
	}
	t4, t6 := prefixStrings(plan.subnets())
	d4, d6 := prefixStrings(plan.docker)
	var ifs []string
	for _, n := range plan.tenants {
		if n.bridge != "" {
			ifs = append(ifs, strconv.Quote(n.bridge))
		}
	}
	set("tenant4", "ipv4_addr", t4)
	set("tenant6", "ipv6_addr", t6)
	set("tenantif", "ifname", ifs)
	set("docker4", "ipv4_addr", d4)
	set("docker6", "ipv6_addr", d6)
	fence4, fence6 := prefixStrings(parsedPrefixes(fenceLinkLocal4, fencePrivate4, fenceLinkLocal6, fencePrivate6))
	var dns4, dns6 []string
	for _, a := range resolvers {
		if a.Is4() {
			dns4 = append(dns4, a.String())
		} else {
			dns6 = append(dns6, a.String())
		}
	}
	dns := func() {
		if len(dns4) > 0 {
			b.WriteString("    ip saddr @tenant4 ip daddr { " + strings.Join(dns4, ", ") + " } meta l4proto { tcp, udp } th dport 53 accept\n")
		}
		if len(dns6) > 0 {
			b.WriteString("    ip6 saddr @tenant6 ip6 daddr { " + strings.Join(dns6, ", ") + " } meta l4proto { tcp, udp } th dport 53 accept\n")
		}
	}
	// Replies only: packets a tenant container sends on a connection it
	// opened itself go through the drops below, whenever it was opened.
	const replies = "    ct state established,related ct direction reply accept\n"

	b.WriteString("  chain forward {\n    type filter hook forward priority -10; policy accept;\n")
	b.WriteString(replies)
	// A source address outside the network's own subnets, from its bridge,
	// is forged.
	for _, n := range plan.tenants {
		if n.bridge == "" {
			continue
		}
		n4, n6 := prefixStrings(n.subnets)
		ifn := "iifname " + strconv.Quote(n.bridge)
		if len(n4) > 0 {
			b.WriteString("    " + ifn + " ip saddr != { " + strings.Join(n4, ", ") + " } drop\n")
		} else {
			b.WriteString("    " + ifn + " meta nfproto ipv4 drop\n")
		}
		if len(n6) > 0 {
			b.WriteString("    " + ifn + " ip6 saddr != { " + strings.Join(n6, ", ") + " } drop\n")
		} else {
			b.WriteString("    " + ifn + " meta nfproto ipv6 drop\n")
		}
	}
	for _, p := range mergePrefixes(plan.subnets()) {
		fam := "ip"
		if !p.Addr().Is4() {
			fam = "ip6"
		}
		b.WriteString("    " + fam + " saddr " + p.String() + " " + fam + " daddr " + p.String() + " accept\n")
	}
	dns()
	for _, from := range []string{"ip saddr @tenant4", "iifname @tenantif"} {
		b.WriteString("    " + from + " ip daddr { " + strings.Join(fence4, ", ") + " } drop\n")
		b.WriteString("    " + from + " ip daddr @tenant4 drop\n")
		b.WriteString("    " + from + " ip daddr @docker4 drop\n")
	}
	for _, from := range []string{"ip6 saddr @tenant6", "iifname @tenantif"} {
		b.WriteString("    " + from + " ip6 daddr { " + strings.Join(fence6, ", ") + " } drop\n")
		b.WriteString("    " + from + " ip6 daddr @tenant6 drop\n")
		b.WriteString("    " + from + " ip6 daddr @docker6 drop\n")
	}
	b.WriteString("  }\n")

	b.WriteString("  chain input {\n    type filter hook input priority -10; policy accept;\n")
	b.WriteString(replies)
	// IPv6 needs neighbour and router discovery with the node (the
	// network's gateway); hop limit 255 means the packet was not routed.
	const ndp = " icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit } ip6 hoplimit 255 accept\n"
	b.WriteString("    iifname @tenantif" + ndp)
	b.WriteString("    ip6 saddr @tenant6" + ndp)
	dns()
	b.WriteString("    ip saddr @tenant4 drop\n    ip6 saddr @tenant6 drop\n    iifname @tenantif drop\n  }\n}\n")
	return b.String()
}

// fenceNetns reports whether the agent shares the host's network
// namespace; tests replace it.
func (c *Client) fenceNetns() (same, known bool) {
	if c.netnsCheck != nil {
		return c.netnsCheck()
	}
	return c.sameNetns()
}

// tenancyReady says why the agent cannot fence tenant networks, or "".
func (c *Client) tenancyReady() string {
	if c.config.HostRoot == "" {
		return "This server's agent runs without -host-root, so it cannot fence tenant networks off and takes no tenant work"
	}
	// nft run in another namespace loads the table there and succeeds,
	// leaving the host's tenant networks unfenced: refuse instead.
	if same, known := c.fenceNetns(); !known || !same {
		return "This server's agent does not share the host's network namespace, so it cannot fence tenant networks off and takes no tenant work; run it with network_mode: host and pid: host, or as the native agent"
	}
	return ""
}

// tenancyPolicy is the tenant policy version the agent reports to Core:
// empty, so it gets no tenant work, when it cannot fence.
func (c *Client) tenancyPolicy() string {
	if c.tenancyReady() != "" {
		return ""
	}
	return strconv.Itoa(workload.Version)
}

// tenantFence loads the fence for the node's tenant networks now. It
// fails closed: a tenant task is refused when the fence cannot be loaded.
func (c *Client) tenantFence(ctx context.Context) error {
	if msg := c.tenancyReady(); msg != "" {
		return errors.New(msg)
	}
	plan, err := c.tenantNetworks(ctx)
	if err != nil {
		return err
	}
	c.fenceMu.Lock()
	defer c.fenceMu.Unlock()
	load := c.fenceLoad
	if load == nil {
		eng := execNft{root: c.config.HostRoot, start: c.osCommand}
		load = eng.Load
	}
	if err := load(ctx, tenantFenceScript(plan, hostResolvers(c.config.HostRoot))); err != nil {
		return errors.New("Could not fence the tenant networks on this server, so no tenant work runs here: " + err.Error())
	}
	// Connections tracked before a subnet was first fenced by this agent
	// (after a reboot, say) are forgotten once.
	var fresh []netip.Prefix
	for _, p := range mergePrefixes(plan.subnets()) {
		if !c.fenceFlushed[p] {
			fresh = append(fresh, p)
		}
	}
	if len(fresh) > 0 {
		flush := c.fenceFlush
		if flush == nil {
			flush = c.conntrackForget
		}
		flush(ctx, fresh)
		if c.fenceFlushed == nil {
			c.fenceFlushed = map[netip.Prefix]bool{}
		}
		for _, p := range fresh {
			if len(c.fenceFlushed) < tenantFenceMax {
				c.fenceFlushed[p] = true
			}
		}
	}
	return nil
}

// conntrackArgs is the conntrack command that deletes the entries whose
// original source is in p: fixed words and a parsed prefix only.
func conntrackArgs(p netip.Prefix) []string {
	fam, bits := "ipv4", 32
	if !p.Addr().Is4() {
		fam, bits = "ipv6", 128
	}
	mask := make([]byte, bits/8)
	for i := 0; i < p.Bits(); i++ {
		mask[i/8] |= 0x80 >> (i % 8)
	}
	m, _ := netip.AddrFromSlice(mask)
	return []string{"conntrack", "-D", "-f", fam, "-s", p.Addr().String(), "--mask-src", m.String()}
}

// conntrackForget deletes the tracked connections from the subnets on the
// host, where the conntrack tool is installed; it is best effort (the
// reply-only accept already drops what such a connection sends).
func (c *Client) conntrackForget(ctx context.Context, subnets []netip.Prefix) {
	if !hostBinary(c.config.HostRoot, "conntrack") {
		return
	}
	start := c.osCommand
	if start == nil {
		start = exec.CommandContext
	}
	for _, p := range subnets {
		argv := conntrackArgs(p)
		if c.config.HostRoot != "/" {
			argv = append([]string{"chroot", c.config.HostRoot}, argv...)
		}
		cctx, cancel := context.WithTimeout(ctx, firewallCmdTimeout)
		cmd := start(cctx, argv[0], argv[1:]...)
		platform.IsolateCommand(cmd)
		cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
		cmd.WaitDelay = 5 * time.Second
		// conntrack exits 1 when nothing matched; neither case matters here.
		_ = cmd.Run()
		cancel()
	}
}

// tenantFenceLoop loads the fence every tenantFenceEvery while the node
// has tenant networks.
func (c *Client) tenantFenceLoop(ctx context.Context) {
	t := time.NewTicker(tenantFenceEvery)
	defer t.Stop()
	for {
		if plan, err := c.tenantNetworks(ctx); err == nil && len(plan.tenants) > 0 {
			if err := c.tenantFence(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Tenant network fence not loaded", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
