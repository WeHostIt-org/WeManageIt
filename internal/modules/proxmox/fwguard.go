package proxmox

// The lockout guard and the dead-man switch's evidence for firewall
// changes (PX4 review).
//
// The guard simulates a change on the firewall as it applies to each
// node's own inbound traffic, in Proxmox's order: the node's host rules,
// then the datacenter's (with security groups expanded), then the
// management IP set's built-in accepts (8006, 22, 3128 and 5900-5999), then
// the inbound policy. A required allow passes only when an enabled ACCEPT
// rule surely covers it before any DROP or REJECT rule that might match:
// the right protocol and port, any interface (or the one given), and a
// source covering the operator's, for IPv4 and IPv6 alike. A change is
// refused when it would block a required allow that passes now.
//
// The dead-man switch confirms a change only after Core opens new
// connections: a fresh TLS connection to Proxmox's API without
// keep-alives, and new connections to each node's management address on
// every required TCP port Core could reach before the change. What Core
// could not reach before is reported as not proved, never counted.

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/probe"
)

// fwModel is the firewall as it applies to the nodes' own traffic.
type fwModel struct {
	DC     FirewallLevel
	Nodes  map[string]FirewallLevel
	Groups map[string][]FirewallRuleView
}

func cloneLevel(l FirewallLevel) FirewallLevel {
	out := l
	out.Options = map[string]string{}
	for k, v := range l.Options {
		out.Options[k] = v
	}
	out.Rules = slices.Clone(l.Rules)
	out.Groups = slices.Clone(l.Groups)
	out.Aliases = slices.Clone(l.Aliases)
	out.IPSets = make([]FirewallIPSet, len(l.IPSets))
	for i, s := range l.IPSets {
		s.Entries = slices.Clone(s.Entries)
		out.IPSets[i] = s
	}
	return out
}

func (md fwModel) clone() fwModel {
	out := fwModel{DC: cloneLevel(md.DC), Nodes: map[string]FirewallLevel{}, Groups: map[string][]FirewallRuleView{}}
	for k, v := range md.Nodes {
		out.Nodes[k] = cloneLevel(v)
	}
	for k, v := range md.Groups {
		out.Groups[k] = slices.Clone(v)
	}
	return out
}

// loadModel reads the datacenter, its security groups and the nodes'
// firewalls.
func (c *Client) loadModel(ctx context.Context, nodes []string) (fwModel, error) {
	md := fwModel{Nodes: map[string]FirewallLevel{}, Groups: map[string][]FirewallRuleView{}}
	dc, err := c.readFirewall(ctx, "/cluster/firewall", FirewallScope{Kind: "datacenter"})
	if err != nil {
		return md, err
	}
	md.DC = dc
	for i, g := range dc.Groups {
		if i >= 100 || !fwGroupName.MatchString(g) {
			continue
		}
		lvl, err := c.readFirewall(ctx, "/cluster/firewall/groups/"+url.PathEscape(g), FirewallScope{Kind: "group", Name: g})
		if err != nil {
			return md, err
		}
		md.Groups[g] = lvl.Rules
	}
	for _, n := range nodes {
		lvl, err := c.readFirewall(ctx, "/nodes/"+url.PathEscape(n)+"/firewall", FirewallScope{Kind: "node", Name: n})
		if err != nil {
			return md, err
		}
		md.Nodes[n] = lvl
	}
	return md, nil
}

// ruleView is a rule form as the model keeps it.
func ruleView(f url.Values) FirewallRuleView {
	return FirewallRuleView{Type: f.Get("type"), Action: f.Get("action"), Macro: f.Get("macro"), Proto: f.Get("proto"), Source: f.Get("source"), Dest: f.Get("dest"),
		Sport: f.Get("sport"), Dport: f.Get("dport"), Iface: f.Get("iface"), Log: f.Get("log"), Comment: f.Get("comment"), Enable: f.Get("enable") == "1"}
}

func renumber(list []FirewallRuleView) []FirewallRuleView {
	for i := range list {
		list[i].Pos = i
	}
	return list
}

// insertRule puts a rule at pos, as Proxmox does (the top when pos is 0).
func insertRule(list []FirewallRuleView, pos int, r FirewallRuleView) []FirewallRuleView {
	if pos < 0 || pos > len(list) {
		pos = len(list)
	}
	list = slices.Insert(slices.Clone(list), pos, r)
	return renumber(list)
}

// setRules replaces a scope's rules.
func (md *fwModel) setRules(s FirewallScope, list []FirewallRuleView) {
	switch s.Kind {
	case "datacenter":
		md.DC.Rules = list
	case "node":
		l := md.Nodes[s.Name]
		l.Rules = list
		md.Nodes[s.Name] = l
	case "group":
		md.Groups[s.Name] = list
	}
}

func (md *fwModel) getRules(s FirewallScope) []FirewallRuleView {
	switch s.Kind {
	case "datacenter":
		return md.DC.Rules
	case "node":
		return md.Nodes[s.Name].Rules
	case "group":
		return md.Groups[s.Name]
	}
	return nil
}

// macroDefs are the protocols and ports of the macros the guard knows;
// a rule with another macro is judged as matching nothing.
var macroDefs = map[string][][2]string{
	"SSH": {{"tcp", "22"}}, "HTTP": {{"tcp", "80"}}, "HTTPS": {{"tcp", "443"}}, "Web": {{"tcp", "80"}, {"tcp", "443"}},
	"DNS": {{"tcp", "53"}, {"udp", "53"}}, "Wireguard": {{"udp", "51820"}}, "SMTP": {{"tcp", "25"}}, "SMTPS": {{"tcp", "465"}},
	"Submission": {{"tcp", "587"}}, "IMAP": {{"tcp", "143"}}, "IMAPS": {{"tcp", "993"}}, "POP3": {{"tcp", "110"}}, "POP3S": {{"tcp", "995"}},
	"NTP": {{"udp", "123"}}, "RDP": {{"tcp", "3389"}}, "VNC": {{"tcp", "5900:5999"}}, "MySQL": {{"tcp", "3306"}}, "PostgreSQL": {{"tcp", "5432"}},
	"Rsync": {{"tcp", "873"}}, "Telnet": {{"tcp", "23"}}, "FTP": {{"tcp", "21"}}, "SNMP": {{"udp", "161:162"}}, "OpenVPN": {{"udp", "1194"}},
	"Ceph": {{"tcp", "6789"}, {"tcp", "3300"}, {"tcp", "6800:7300"}}, "BGP": {{"tcp", "179"}}, "Squid": {{"tcp", "3128"}},
}

// sources are the address families a required allow must pass from.
func allowSources(src string) []netip.Prefix {
	if strings.TrimSpace(src) == "" {
		return []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}
	}
	out := []netip.Prefix{}
	for _, p := range strings.Split(src, ",") {
		if pfx, ok := parsePrefix(strings.TrimSpace(p)); ok {
			out = append(out, pfx)
		}
	}
	return out
}

func parsePrefix(s string) (netip.Prefix, bool) {
	if pfx, err := netip.ParsePrefix(s); err == nil {
		return pfx.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()), true
	}
	return netip.Prefix{}, false
}

// covers says whether q holds all of p.
func covers(q, p netip.Prefix) bool {
	return q.Addr().Is4() == p.Addr().Is4() && q.Bits() <= p.Bits() && q.Contains(p.Addr())
}

// setCovers judges an IP set: sure when an entry holds p and no nomatch
// entry overlaps it; possible when any entry overlaps.
func setCovers(set FirewallIPSet, p netip.Prefix) (sure, possible bool) {
	excluded := false
	for _, e := range set.Entries {
		neg := strings.HasPrefix(e, "!")
		q, ok := parsePrefix(strings.TrimPrefix(e, "!"))
		if !ok {
			possible = true
			continue
		}
		switch {
		case neg && q.Overlaps(p):
			excluded = true
		case !neg && covers(q, p):
			sure, possible = true, true
		case !neg && q.Overlaps(p):
			possible = true
		}
	}
	return sure && !excluded, possible
}

func (md fwModel) ipset(name string) (FirewallIPSet, bool) {
	name = strings.TrimPrefix(name, "dc/")
	for _, s := range md.DC.IPSets {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return FirewallIPSet{}, false
}

// sourceCovers judges a rule's source against p.
func (md fwModel) sourceCovers(src string, p netip.Prefix) (sure, possible bool) {
	if strings.TrimSpace(src) == "" {
		return true, true
	}
	for _, part := range strings.Split(src, ",") {
		part = strings.TrimSpace(part)
		switch {
		case strings.HasPrefix(part, "!"):
			possible = true
		case strings.HasPrefix(part, "+"):
			set, ok := md.ipset(strings.TrimPrefix(part, "+"))
			if !ok {
				possible = true
				continue
			}
			s, pos := setCovers(set, p)
			sure, possible = sure || s, possible || pos
		default:
			if q, ok := parsePrefix(part); ok {
				sure, possible = sure || covers(q, p), possible || q.Overlaps(p)
				continue
			}
			found := false
			for _, a := range md.DC.Aliases {
				if strings.EqualFold(a.Name, strings.TrimPrefix(part, "dc/")) {
					found = true
					if q, ok := parsePrefix(a.CIDR); ok {
						sure, possible = sure || covers(q, p), possible || q.Overlaps(p)
					} else {
						possible = true
					}
				}
			}
			if !found {
				possible = true // a range or a name the guard cannot read
			}
		}
	}
	return sure, possible
}

// portMatch judges a rule's protocol and destination port.
func portMatch(x FirewallRuleView, req AllowRule) (sure, possible bool) {
	if x.Macro != "" {
		for _, mp := range macroDefs[x.Macro] {
			if mp[0] == req.Proto && portIn(mp[1], req.Port) {
				return true, true
			}
		}
		return false, false
	}
	switch {
	case x.Proto == "":
		return true, true
	case x.Proto != req.Proto:
		return false, false
	case x.Dport == "":
		return true, true
	}
	ok := portIn(x.Dport, req.Port)
	return ok, ok
}

func (md fwModel) matches(x FirewallRuleView, req AllowRule, p netip.Prefix) (sure, possible bool) {
	ps, pp := portMatch(x, req)
	ss, sp := md.sourceCovers(x.Source, p)
	sure, possible = ps && ss, pp && sp
	if x.Sport != "" || x.Dest != "" || x.Iface != "" && x.Iface != req.Iface {
		sure = false
	}
	return sure, possible
}

// managementPorts are what Proxmox accepts from the management IP set.
func managementPort(req AllowRule) bool {
	return req.Proto == "tcp" && (req.Port == 8006 || req.Port == 22 || req.Port == 3128 || req.Port >= 5900 && req.Port <= 5999)
}

type placedRule struct {
	rule  FirewallRuleView
	where string
}

// hostSequence is the order Proxmox checks a node's inbound traffic.
func (md fwModel) hostSequence(node string) []placedRule {
	seq := []placedRule{}
	add := func(list []FirewallRuleView, where string) {
		for _, x := range list {
			if x.Type == "group" {
				if !x.Enable {
					continue
				}
				for _, g := range md.Groups[x.Action] {
					if g.Iface == "" {
						g.Iface = x.Iface
					}
					seq = append(seq, placedRule{g, fmt.Sprintf("%s rule %d (group %s)", where, x.Pos, x.Action)})
				}
				continue
			}
			seq = append(seq, placedRule{x, fmt.Sprintf("%s rule %d", where, x.Pos)})
		}
	}
	add(md.Nodes[node].Rules, "node "+node)
	add(md.DC.Rules, "datacenter")
	return seq
}

// blocked says why the firewall would refuse req on node, or "" when it
// surely lets it through (or is off there).
func (md fwModel) blocked(node string, req AllowRule) string {
	if md.DC.Options["enable"] != "1" || md.Nodes[node].Options["enable"] == "0" {
		return ""
	}
	seq := md.hostSequence(node)
	for _, p := range allowSources(req.Source) {
		decided, reason := false, ""
		for _, pr := range seq {
			x := pr.rule
			if !x.Enable || x.Type != "in" {
				continue
			}
			sure, possible := md.matches(x, req, p)
			action := strings.ToUpper(x.Action)
			if action == "ACCEPT" && sure {
				decided = true
				break
			}
			if (action == "DROP" || action == "REJECT") && possible {
				decided, reason = true, fmt.Sprintf("%s (%s) may drop it", pr.where, action)
				break
			}
		}
		if !decided {
			// No rule decided: the management IP set, then the policy.
			if set, ok := md.ipset("management"); ok && managementPort(req) {
				if s, _ := setCovers(set, p); s {
					continue
				}
			}
			if policy := firstNonEmpty(strings.ToUpper(md.DC.Options["policy_in"]), "DROP"); policy != "ACCEPT" {
				reason = "the inbound policy " + policy + " drops it"
			}
		}
		if reason != "" {
			return fmt.Sprintf("from %s: %s", p, reason)
		}
	}
	return ""
}

// defaultAllows are judged when no allow rules were chosen: SSH and the
// web interface from anywhere.
var defaultAllows = []AllowRule{{Name: "SSH", Proto: "tcp", Port: 22}, {Name: "Web interface", Proto: "tcp", Port: 8006}}

// normalizeAllows checks the chosen allow rules.
func normalizeAllows(list []AllowRule) ([]AllowRule, error) {
	out := []AllowRule{}
	for _, r := range list {
		r.Proto = strings.ToLower(r.Proto)
		if r.Proto != "tcp" && r.Proto != "udp" || r.Port < 1 || r.Port > 65535 || r.Source != "" && !fwAddress.MatchString(r.Source) || len(r.Name) > 64 ||
			strings.ContainsAny(r.Name, "\r\n\x00") || r.Iface != "" && !fwIface.MatchString(r.Iface) {
			return nil, fmt.Errorf("Each required rule needs tcp or udp, a port and, optionally, a source")
		}
		out = append(out, r)
	}
	return out, nil
}

// newBlocks are the required allows the change would block that pass now.
func newBlocks(before, after fwModel, nodes []string, required []AllowRule) []string {
	out := []string{}
	for _, n := range nodes {
		for _, r := range required {
			if b := after.blocked(n, r); b != "" && before.blocked(n, r) == "" {
				out = append(out, fmt.Sprintf("%s (%s %d) on %s %s", firstNonEmpty(r.Name, "rule"), r.Proto, r.Port, n, b))
			}
		}
	}
	return out
}

// probeTarget is a node port Core opens a new connection to.
type probeTarget struct {
	Node string `json:"node"`
	Addr string `json:"addr"`
	Port int    `json:"port"`
}

func (t probeTarget) String() string {
	return fmt.Sprintf("%s (%s)", net.JoinHostPort(t.Addr, strconv.Itoa(t.Port)), t.Node)
}

// probeTargets are the nodes' management addresses and the required TCP
// ports (the web interface always); notProved what Core cannot check.
func (c *Client) probeTargets(ctx context.Context, nodes []string, required []AllowRule) (targets []probeTarget, notProved []string) {
	var status []struct {
		Type string `json:"type"`
		Name string `json:"name"`
		IP   string `json:"ip"`
	}
	_ = c.Get(ctx, "/cluster/status", &status)
	ports := []int{8006}
	for _, r := range required {
		if r.Proto == "tcp" && !slices.Contains(ports, r.Port) {
			ports = append(ports, r.Port)
		}
		if r.Proto == "udp" {
			notProved = append(notProved, fmt.Sprintf("%s (udp %d) cannot be checked from Core", firstNonEmpty(r.Name, "rule"), r.Port))
		}
	}
	for _, n := range nodes {
		addr := ""
		for _, s := range status {
			if a, err := netip.ParseAddr(s.IP); err == nil && s.Type == "node" && s.Name == n {
				addr = a.Unmap().String()
			}
		}
		if addr == "" {
			notProved = append(notProved, n+" has no management address Proxmox reports")
			continue
		}
		for _, p := range ports {
			targets = append(targets, probeTarget{Node: n, Addr: addr, Port: p})
		}
	}
	return targets, notProved
}

// probeAll opens a new connection to each target (with a TLS handshake on
// the web interface's port) and says which answered.
func (m *Module) probeAll(ctx context.Context, targets []probeTarget) map[string]bool {
	timeout := m.ProbeTimeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := map[string]bool{}
	for _, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			conn, err := probe.GuardedDialer(true, timeout).DialContext(pctx, "tcp", net.JoinHostPort(t.Addr, strconv.Itoa(t.Port)))
			ok := err == nil
			if ok && t.Port == 8006 {
				// Reachability only: no token or data goes over it.
				tc := tls.Client(conn, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
				ok = tc.HandshakeContext(pctx) == nil
				conn = tc
			}
			if conn != nil {
				conn.Close()
			}
			mu.Lock()
			out[t.String()] = ok
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// freshClient reaches the cluster's API over a new transport with no
// kept connections, so each request makes a new TCP and TLS connection.
func (m *Module) freshClient(ctx context.Context, id string) (*Client, error) {
	var address, tokenID, sealed, fingerprint, sealedHeaders string
	if m.DB.QueryRow(ctx, `SELECT url,token_id,token_secret,fingerprint,headers FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&address, &tokenID, &sealed, &fingerprint, &sealedHeaders) != nil {
		return nil, fmt.Errorf("Integration not found")
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, fmt.Errorf("Could not decrypt the token's secret")
	}
	headers, err := m.openHeaders(sealedHeaders)
	if err != nil {
		return nil, err
	}
	t := &http.Transport{TLSClientConfig: pinnedTLS(fingerprint, "The cluster's certificate does not match the pinned fingerprint"),
		DialContext: probe.GuardedDialer(true, 10*time.Second).DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 15 * time.Second}
	return &Client{base: address, token: "PVEAPIToken=" + tokenID + "=" + secret, http: &http.Client{Timeout: 30 * time.Second, Transport: withHeaders(t, address, headers), CheckRedirect: noRedirect}}, nil
}

// plainLine says s fits n bytes on one line, without control characters.
func plainLine(s string, n int) bool { return len(s) <= n && !strings.ContainsAny(s, "\r\n\x00") }

// alert raises or resolves a cluster alert when alerts are wired.
func (m *Module) alert(ctx context.Context, key, cluster, name, level, title, message string, raise bool) {
	if m.Alert != nil {
		_ = m.Alert(ctx, key, cluster, name, level, title, message, raise)
	}
}
