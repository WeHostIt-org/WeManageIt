package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/tenancy/workload"
)

// Tenant network fence (stage 8, docs/TENANCY.md "Shared nodes: threat
// model"). Tenant containers join only their tenant's bridge networks, so
// two tenants cannot reach each other on those networks; without more,
// though, each could still reach everything the node reaches: the node's
// own services, its LAN and private ranges (other tenants' and the
// platform's container networks included) and the cloud's instance
// metadata. The agent keeps an nftables table of its own, wmi_tenants,
// that drops traffic from every tenant network's subnet to:
//
//   - link-local addresses (169.254.0.0/16, fe80::/10), where cloud
//     metadata answers, and the other metadata addresses known
//     (100.100.100.200, fd00:ec2::254);
//   - private ranges (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7)
//     other than the network's own subnet;
//   - the node itself (the input hook): its addresses and services.
//
// Replies to connections made to a tenant container (its published ports)
// pass, and so does DNS to the resolvers the node itself uses, which
// Docker's embedded resolver asks from inside the container. The table is
// its own, beside Docker's and the firewall's: a drop in any table drops,
// so nothing another table accepts can lift it. It is loaded in one nft
// transaction before every tenant task, after a task that may create a
// network, and every minute while tenant networks exist (after a reboot,
// containers with a restart policy come back before any task). Without
// the host root the agent cannot fence, so it does not report the tenant
// policy and receives no tenant work.

// tenantFenceTable is the nftables table the fence lives in.
const tenantFenceTable = "wmi_tenants"

// tenantFenceEvery is how often the fence is loaded again.
const tenantFenceEvery = time.Minute

// tenantFenceMax bounds the tenant networks one fence lists.
const tenantFenceMax = 4096

var (
	fenceLinkLocal4 = []string{"169.254.0.0/16", "100.100.100.200/32"}
	fencePrivate4   = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"}
	fenceLinkLocal6 = []string{"fe80::/10", "fd00:ec2::254/128"}
	fencePrivate6   = []string{"fc00::/7"}
)

// tenantSubnets are the subnets of the node's tenant networks: networks
// that carry the tenant label and a name Core gave that tenant.
func (c *Client) tenantSubnets(ctx context.Context) ([]netip.Prefix, error) {
	filters, _ := json.Marshal(map[string][]string{"label": {workload.Label}})
	var list []struct {
		Name   string
		Labels map[string]string
		IPAM   struct {
			Config []struct{ Subnet string }
		}
	}
	if err := c.dockerJSON(ctx, "GET", "/networks?filters="+url.QueryEscape(string(filters)), nil, &list); err != nil {
		return nil, errors.New("Could not list the tenant networks on this server")
	}
	var out []netip.Prefix
	for _, n := range list {
		if workload.OwnerOf(n.Labels[workload.Label], n.Name) <= 0 {
			continue
		}
		for _, cfg := range n.IPAM.Config {
			if p, err := netip.ParsePrefix(cfg.Subnet); err == nil {
				out = append(out, p.Masked())
			}
		}
	}
	if len(out) > tenantFenceMax {
		return nil, errors.New("Too many tenant networks on this server to fence")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, nil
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

// tenantFenceScript is the nft script for the subnets: built from parsed
// addresses only, never from text a tenant chose.
func tenantFenceScript(subnets []netip.Prefix, resolvers []netip.Addr) string {
	var b strings.Builder
	// Create, then delete and create again in the same transaction: the
	// table is replaced whole, atomically, whether or not it existed.
	b.WriteString("table inet " + tenantFenceTable + " {}\n")
	b.WriteString("delete table inet " + tenantFenceTable + "\n")
	b.WriteString("table inet " + tenantFenceTable + " {\n")
	var v4, v6 []string
	for _, p := range subnets {
		if p.Addr().Is4() {
			v4 = append(v4, p.String())
		} else {
			v6 = append(v6, p.String())
		}
	}
	set := func(name, typ string, items []string) {
		b.WriteString("  set " + name + " {\n    type " + typ + "\n    flags interval\n")
		if len(items) > 0 {
			b.WriteString("    elements = { " + strings.Join(items, ", ") + " }\n")
		}
		b.WriteString("  }\n")
	}
	set("tenant4", "ipv4_addr", v4)
	set("tenant6", "ipv6_addr", v6)
	var dns4, dns6 []string
	for _, a := range resolvers {
		if a.Is4() {
			dns4 = append(dns4, a.String())
		} else {
			dns6 = append(dns6, a.String())
		}
	}
	b.WriteString("  chain forward {\n    type filter hook forward priority -10; policy accept;\n")
	b.WriteString("    ct state established,related accept\n")
	for _, p := range subnets {
		fam := "ip"
		if !p.Addr().Is4() {
			fam = "ip6"
		}
		b.WriteString("    " + fam + " saddr " + p.String() + " " + fam + " daddr " + p.String() + " accept\n")
	}
	if len(dns4) > 0 {
		b.WriteString("    ip saddr @tenant4 ip daddr { " + strings.Join(dns4, ", ") + " } meta l4proto { tcp, udp } th dport 53 accept\n")
	}
	if len(dns6) > 0 {
		b.WriteString("    ip6 saddr @tenant6 ip6 daddr { " + strings.Join(dns6, ", ") + " } meta l4proto { tcp, udp } th dport 53 accept\n")
	}
	b.WriteString("    ip saddr @tenant4 ip daddr { " + strings.Join(append(append([]string{}, fenceLinkLocal4...), fencePrivate4...), ", ") + " } drop\n")
	b.WriteString("    ip6 saddr @tenant6 ip6 daddr { " + strings.Join(append(append([]string{}, fenceLinkLocal6...), fencePrivate6...), ", ") + " } drop\n")
	b.WriteString("  }\n")
	b.WriteString("  chain input {\n    type filter hook input priority -10; policy accept;\n")
	b.WriteString("    ct state established,related accept\n")
	if len(dns4) > 0 {
		b.WriteString("    ip saddr @tenant4 ip daddr { " + strings.Join(dns4, ", ") + " } meta l4proto { tcp, udp } th dport 53 accept\n")
	}
	if len(dns6) > 0 {
		b.WriteString("    ip6 saddr @tenant6 ip6 daddr { " + strings.Join(dns6, ", ") + " } meta l4proto { tcp, udp } th dport 53 accept\n")
	}
	b.WriteString("    ip saddr @tenant4 drop\n    ip6 saddr @tenant6 drop\n  }\n}\n")
	return b.String()
}

// tenantFence loads the fence for the node's tenant networks now. It
// fails closed: a tenant task is refused when the fence cannot be loaded.
func (c *Client) tenantFence(ctx context.Context) error {
	if c.config.HostRoot == "" {
		return errors.New("This server's agent runs without -host-root, so it cannot fence tenant networks off and takes no tenant work")
	}
	subnets, err := c.tenantSubnets(ctx)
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
	if err := load(ctx, tenantFenceScript(subnets, hostResolvers(c.config.HostRoot))); err != nil {
		return errors.New("Could not fence the tenant networks on this server, so no tenant work runs here: " + err.Error())
	}
	return nil
}

// tenantFenceLoop loads the fence every tenantFenceEvery while the node
// has tenant networks.
func (c *Client) tenantFenceLoop(ctx context.Context) {
	t := time.NewTicker(tenantFenceEvery)
	defer t.Stop()
	for {
		if subnets, err := c.tenantSubnets(ctx); err == nil && len(subnets) > 0 {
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
