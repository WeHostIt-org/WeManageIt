package fwrules

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// Parse reads WeManageIt's table from the JSON nft prints for
// "nft -j list table inet wmi_managed" (libnftables-json(5)) back into the
// model, and normalises it. It reads only what Render writes: anything
// else in the table (a rule added by hand, another chain, an unknown
// statement) is an error, so a table changed outside WeManageIt is never
// taken for one of its own. present is false when the listing holds no
// such table.
func Parse(raw []byte) (rs Ruleset, present bool, err error) {
	var doc struct {
		Nftables []map[string]json.RawMessage `json:"nftables"`
	}
	if len(raw) > 32<<20 {
		return rs, false, errors.New("listing too large")
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		return rs, false, errors.New("not an nftables JSON listing")
	}
	rs = Ruleset{InputPolicy: Accept, Rules: []Rule{}}
	chains := map[string]string{} // name to hook
	type stmt struct {
		chain string
		rule  Rule
	}
	var stmts []stmt
	preamble := map[string]int{}
	for _, obj := range doc.Nftables {
		for kind, body := range obj {
			switch kind {
			case "metainfo":
			case "table":
				var t struct{ Family, Name string }
				if json.Unmarshal(body, &t) == nil && t.Family == "inet" && t.Name == Table {
					present = true
				} else if json.Unmarshal(body, &t) == nil {
					return rs, present, fmt.Errorf("unexpected table %s %s", clipText(t.Family), clipText(t.Name))
				}
			case "chain":
				var c struct {
					Family, Table, Name, Type, Hook, Policy string
					Prio                                    json.RawMessage
				}
				if err := json.Unmarshal(body, &c); err != nil {
					return rs, present, errors.New("unreadable chain")
				}
				if c.Family != "inet" || c.Table != Table {
					return rs, present, errors.New("a chain of another table")
				}
				want := map[string]string{"input": "input", "output": "output", "forward": "forward"}[c.Name]
				if want == "" || c.Hook != want || c.Type != "filter" || strings.TrimSpace(string(c.Prio)) != strconv.Itoa(chainPriority) {
					return rs, present, fmt.Errorf("unexpected chain %s", clipText(c.Name))
				}
				if _, dup := chains[c.Name]; dup {
					return rs, present, errors.New("a chain listed twice")
				}
				chains[c.Name] = c.Hook
				switch {
				case c.Name == "input" && (c.Policy == Accept || c.Policy == Drop):
					rs.InputPolicy = c.Policy
				case c.Name == "forward" && c.Policy == Drop:
					rs.ForwardPolicy = Drop
				case c.Name != "input" && c.Policy == Accept:
				default:
					return rs, present, fmt.Errorf("unexpected policy %s", clipText(c.Policy))
				}
			case "rule":
				var r struct {
					Family, Table, Chain, Comment string
					Expr                          []map[string]json.RawMessage
				}
				if err := json.Unmarshal(body, &r); err != nil {
					return rs, present, errors.New("unreadable rule")
				}
				if r.Family != "inet" || r.Table != Table || (r.Chain != "input" && r.Chain != "output" && r.Chain != "forward") {
					return rs, present, errors.New("a rule of another table or chain")
				}
				if r.Comment == commentLoopback || r.Comment == commentEstablished {
					if !isPreamble(r.Chain, r.Comment, r.Expr) {
						return rs, present, errors.New("a changed built-in rule")
					}
					if len(stmts) > 0 && stmts[len(stmts)-1].chain == r.Chain {
						return rs, present, errors.New("a built-in rule out of place")
					}
					preamble[r.Chain+"|"+r.Comment]++
					continue
				}
				dir := map[string]string{"input": In, "output": Out, "forward": Container}[r.Chain]
				rule, err := parseRule(dir, r.Comment, r.Expr)
				if err != nil {
					return rs, present, err
				}
				stmts = append(stmts, stmt{r.Chain, rule})
			default:
				return rs, present, fmt.Errorf("unexpected %s", clipText(kind))
			}
		}
	}
	if !present {
		if len(chains) > 0 || len(stmts) > 0 {
			return rs, false, errors.New("chains without their table")
		}
		return rs, false, nil
	}
	if chains["input"] == "" || chains["output"] == "" {
		return rs, present, errors.New("a chain is missing")
	}
	if _, ok := chains["forward"]; ok {
		if preamble["forward|"+commentLoopback] != 0 || preamble["forward|"+commentEstablished] != 1 ||
			rs.ForwardPolicy != Drop && (len(stmts) == 0 || stmts[len(stmts)-1].chain != "forward") {
			return rs, present, errors.New("a chain WeManageIt does not write that way")
		}
	}
	for _, ch := range []string{"input", "output"} {
		if preamble[ch+"|"+commentLoopback] != 1 || preamble[ch+"|"+commentEstablished] != 1 {
			return rs, present, errors.New("a built-in rule is missing")
		}
	}
	// One rule may be two statements, one per address family.
	var merged []Rule
	for _, s := range stmts {
		if n := len(merged); n > 0 && merged[n-1].ID == s.rule.ID {
			prev := merged[n-1]
			a, b := prev, s.rule
			a.Remote, b.Remote = nil, nil
			if !sameRule(a, b) || len(prev.Remote) == 0 || len(s.rule.Remote) == 0 {
				return rs, present, fmt.Errorf("rule %s is split in an unexpected way", prev.ID)
			}
			merged[n-1].Remote = append(merged[n-1].Remote, s.rule.Remote...)
			continue
		}
		merged = append(merged, s.rule)
	}
	// Incoming rules render before outgoing ones; keep that order.
	rs.Rules = append(rs.Rules, merged...)
	n, err := Normalize(rs)
	if err != nil {
		return rs, present, err
	}
	return n, true, nil
}

func sameRule(a, b Rule) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// isPreamble checks a built-in rule is exactly what Render writes.
func isPreamble(chain, comment string, expr []map[string]json.RawMessage) bool {
	if len(expr) != 2 || !isVerdict(expr[1], Accept) {
		return false
	}
	m, ok := matchOf(expr[0])
	if !ok {
		return false
	}
	switch comment {
	case commentLoopback:
		key := "iif"
		if chain == "output" {
			key = "oif"
		}
		var s string
		return m.metaKey() == key && json.Unmarshal(m.Right, &s) == nil && s == "lo" && (m.Op == "==" || m.Op == "")
	case commentEstablished:
		var ct struct {
			Ct struct{ Key string } `json:"ct"`
		}
		if json.Unmarshal(m.Left, &ct) != nil || ct.Ct.Key != "state" {
			return false
		}
		states := map[string]bool{}
		var list []string
		var one string
		if json.Unmarshal(m.Right, &list) == nil {
			for _, s := range list {
				states[s] = true
			}
		} else if json.Unmarshal(m.Right, &one) == nil {
			for _, s := range strings.Split(one, ",") {
				states[strings.TrimSpace(s)] = true
			}
		}
		return len(states) == 2 && states["established"] && states["related"]
	}
	return false
}

type match struct {
	Op    string          `json:"op"`
	Left  json.RawMessage `json:"left"`
	Right json.RawMessage `json:"right"`
}

func (m match) metaKey() string {
	var x struct {
		Meta struct{ Key string } `json:"meta"`
	}
	if json.Unmarshal(m.Left, &x) != nil {
		return ""
	}
	return x.Meta.Key
}

func (m match) payload() (proto, field string) {
	var x struct {
		Payload struct{ Protocol, Field string } `json:"payload"`
	}
	if json.Unmarshal(m.Left, &x) != nil {
		return "", ""
	}
	return x.Payload.Protocol, x.Payload.Field
}

func matchOf(e map[string]json.RawMessage) (match, bool) {
	raw, ok := e["match"]
	if !ok || len(e) != 1 {
		return match{}, false
	}
	var m match
	if json.Unmarshal(raw, &m) != nil {
		return m, false
	}
	return m, m.Op == "==" || m.Op == "in" || m.Op == ""
}

func isVerdict(e map[string]json.RawMessage, v string) bool {
	_, ok := e[v]
	return ok && len(e) == 1
}

// parseRule reads one statement Render wrote: matches, a counter, an
// optional log, a verdict, and the comment "wmi:<id>[ <comment>]".
func parseRule(dir, comment string, expr []map[string]json.RawMessage) (Rule, error) {
	r := Rule{Direction: dir}
	if !strings.HasPrefix(comment, commentPrefix) {
		return r, errors.New("a rule WeManageIt did not write")
	}
	id, text, _ := strings.Cut(strings.TrimPrefix(comment, commentPrefix), " ")
	r.ID, r.Comment = id, text
	addrKey, ifaceKey := "saddr", "iifname"
	if dir == Out {
		addrKey, ifaceKey = "daddr", "oifname"
	}
	verdict, published := false, false
	for i, e := range expr {
		if verdict {
			return r, fmt.Errorf("rule %s: statements after its verdict", clipText(id))
		}
		switch {
		case isVerdict(e, Accept), isVerdict(e, Drop), isVerdict(e, Reject):
			for _, v := range []string{Accept, Drop, Reject} {
				if _, ok := e[v]; ok {
					r.Action = v
				}
			}
			if i != len(expr)-1 {
				return r, fmt.Errorf("rule %s: statements after its verdict", clipText(id))
			}
			verdict = true
		case len(e) == 1 && e["counter"] != nil:
		case len(e) == 1 && e["log"] != nil:
			var l struct{ Prefix string }
			if json.Unmarshal(e["log"], &l) != nil || l.Prefix != commentPrefix+id+" " {
				return r, fmt.Errorf("rule %s: an unexpected log statement", clipText(id))
			}
			r.Log = true
		default:
			m, ok := matchOf(e)
			if !ok {
				return r, fmt.Errorf("rule %s: an unexpected statement", clipText(id))
			}
			if dir == Container {
				if isPublished(m) && !published {
					published = true
					continue
				}
				if ports, ok, err := publishedPorts(m); err != nil {
					return r, fmt.Errorf("rule %s: %s", clipText(id), err.Error())
				} else if ok && len(r.Ports) == 0 {
					r.Ports = ports
					continue
				}
			}
			if err := applyMatch(&r, m, addrKey, ifaceKey); err != nil {
				return r, fmt.Errorf("rule %s: %s", clipText(id), err.Error())
			}
		}
	}
	if !verdict {
		return r, fmt.Errorf("rule %s: no verdict", clipText(id))
	}
	if dir == Container && !published {
		return r, fmt.Errorf("rule %s: it is not limited to published ports", clipText(id))
	}
	return r, nil
}

// ctKey is the connection tracking key a match looks at, and its direction.
func (m match) ctKey() (key, dir string) {
	var x struct {
		Ct struct{ Key, Dir string } `json:"ct"`
	}
	if json.Unmarshal(m.Left, &x) != nil {
		return "", ""
	}
	return x.Ct.Key, x.Ct.Dir
}

func isPublished(m match) bool {
	key, dir := m.ctKey()
	var one string
	var list []string
	if json.Unmarshal(m.Right, &one) != nil && json.Unmarshal(m.Right, &list) == nil && len(list) == 1 {
		one = list[0]
	}
	return key == "status" && dir == "" && one == "dnat"
}

// publishedPorts reads "ct original proto-dst"; ok is false for another
// match.
func publishedPorts(m match) ([]PortRange, bool, error) {
	if key, dir := m.ctKey(); key != "proto-dst" || dir != "original" {
		return nil, false, nil
	}
	items, err := setItems(m.Right)
	if err != nil {
		return nil, true, err
	}
	var out []PortRange
	for _, it := range items {
		p, err := portItem(it)
		if err != nil {
			return nil, true, err
		}
		out = append(out, p)
	}
	return out, true, nil
}

func applyMatch(r *Rule, m match, addrKey, ifaceKey string) error {
	if k := m.metaKey(); k != "" {
		var s string
		if json.Unmarshal(m.Right, &s) != nil {
			var n int
			if k != "l4proto" || json.Unmarshal(m.Right, &n) != nil {
				return errors.New("an unexpected value")
			}
			s = map[int]string{6: "tcp", 17: "udp", 1: "icmp", 58: "ipv6-icmp"}[n]
		}
		switch k {
		case ifaceKey:
			if r.Interface != "" {
				return errors.New("two interfaces")
			}
			r.Interface = s
		case "l4proto":
			p := map[string]string{"tcp": TCP, "udp": UDP, "icmp": ICMP, "ipv6-icmp": ICMPv6, "icmpv6": ICMPv6}[s]
			if p == "" || r.Proto != "" {
				return errors.New("an unexpected protocol")
			}
			r.Proto = p
		default:
			return errors.New("an unexpected match")
		}
		return nil
	}
	proto, field := m.payload()
	switch {
	case (proto == "ip" || proto == "ip6") && field == addrKey:
		items, err := setItems(m.Right)
		if err != nil {
			return err
		}
		if len(r.Remote) > 0 {
			return errors.New("two address matches")
		}
		for _, it := range items {
			p, err := addrItem(it)
			if err != nil {
				return err
			}
			if (proto == "ip") != p.Addr().Is4() {
				return errors.New("an address of the other family")
			}
			r.Remote = append(r.Remote, PrefixString(p))
		}
	case (proto == "tcp" || proto == "udp") && field == "dport":
		if r.Proto != "" || len(r.Ports) > 0 {
			return errors.New("two port matches")
		}
		items, err := setItems(m.Right)
		if err != nil {
			return err
		}
		for _, it := range items {
			p, err := portItem(it)
			if err != nil {
				return err
			}
			r.Ports = append(r.Ports, p)
		}
		r.Proto = proto
	default:
		return errors.New("an unexpected match")
	}
	return nil
}

// setItems returns the elements of {"set": [...]}, or the one value.
func setItems(raw json.RawMessage) ([]json.RawMessage, error) {
	var s struct {
		Set []json.RawMessage `json:"set"`
	}
	if json.Unmarshal(raw, &s) == nil && s.Set != nil {
		if len(s.Set) == 0 || len(s.Set) > MaxRemotes {
			return nil, errors.New("a set of unexpected size")
		}
		return s.Set, nil
	}
	return []json.RawMessage{raw}, nil
}

func addrItem(raw json.RawMessage) (netip.Prefix, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return ParsePrefix(s)
	}
	var p struct {
		Prefix *struct {
			Addr string `json:"addr"`
			Len  int    `json:"len"`
		} `json:"prefix"`
	}
	if json.Unmarshal(raw, &p) == nil && p.Prefix != nil {
		return ParsePrefix(p.Prefix.Addr + "/" + strconv.Itoa(p.Prefix.Len))
	}
	return netip.Prefix{}, errors.New("an unexpected address")
}

func portItem(raw json.RawMessage) (PortRange, error) {
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return PortRange{n, n}, nil
	}
	var rg struct {
		Range []int `json:"range"`
	}
	if json.Unmarshal(raw, &rg) == nil && len(rg.Range) == 2 {
		return PortRange{rg.Range[0], rg.Range[1]}, nil
	}
	return PortRange{}, errors.New("an unexpected port")
}

// JSON returns the listing nft would print for rs (libnftables-json(5)),
// for test engines that stand in for nft. Real hosts are read with nft.
func JSON(rs Ruleset) []byte {
	type obj = map[string]any
	list := []obj{{"metainfo": obj{"version": "1.0.9", "json_schema_version": 1}}, {"table": obj{"family": "inet", "name": Table, "handle": 1}}}
	handle := 2
	for _, dir := range chainDirs(rs) {
		chain, policy, iface := "input", rs.InputPolicy, "iif"
		switch dir {
		case Out:
			chain, policy, iface = "output", Accept, "oif"
		case Container:
			chain, policy = "forward", Accept
			if rs.ForwardPolicy == Drop {
				policy = Drop
			}
		}
		list = append(list, obj{"chain": obj{"family": "inet", "table": Table, "name": chain, "handle": handle, "type": "filter", "hook": chain, "prio": chainPriority, "policy": policy}})
		handle++
		rule := func(comment string, expr []obj) {
			list = append(list, obj{"rule": obj{"family": "inet", "table": Table, "chain": chain, "handle": handle, "comment": comment, "expr": expr}})
			handle++
		}
		if dir != Container {
			rule(commentLoopback, []obj{{"match": obj{"op": "==", "left": obj{"meta": obj{"key": iface}}, "right": "lo"}}, {"accept": nil}})
		}
		rule(commentEstablished, []obj{{"match": obj{"op": "in", "left": obj{"ct": obj{"key": "state"}}, "right": []string{"established", "related"}}}, {"accept": nil}})
		for _, r := range rs.Rules {
			if r.Direction != dir {
				continue
			}
			addrKey, ifaceKey := "saddr", "iifname"
			if dir == Out {
				addrKey, ifaceKey = "daddr", "oifname"
			}
			var v4, v6 []any
			for _, a := range r.Remote {
				p, _ := ParsePrefix(a)
				var item any = p.Addr().String()
				if p.Bits() != p.Addr().BitLen() {
					item = obj{"prefix": obj{"addr": p.Addr().String(), "len": p.Bits()}}
				}
				if p.Addr().Is4() {
					v4 = append(v4, item)
				} else {
					v6 = append(v6, item)
				}
			}
			one := func(items []any) any {
				if len(items) == 1 {
					return items[0]
				}
				return obj{"set": items}
			}
			build := func(family string, addrs []any) []obj {
				var e []obj
				if r.Interface != "" {
					e = append(e, obj{"match": obj{"op": "==", "left": obj{"meta": obj{"key": ifaceKey}}, "right": r.Interface}})
				}
				if dir == Container {
					e = append(e, obj{"match": obj{"op": "in", "left": obj{"ct": obj{"key": "status"}}, "right": "dnat"}})
				}
				if family != "" {
					e = append(e, obj{"match": obj{"op": "==", "left": obj{"payload": obj{"protocol": family, "field": addrKey}}, "right": one(addrs)}})
				}
				if r.Proto != "" && len(r.Ports) > 0 {
					var ports []any
					for _, p := range r.Ports {
						if p.From == p.To {
							ports = append(ports, p.From)
						} else {
							ports = append(ports, obj{"range": []int{p.From, p.To}})
						}
					}
					if dir == Container {
						e = append(e, obj{"match": obj{"op": "==", "left": obj{"meta": obj{"key": "l4proto"}}, "right": l4Name(r.Proto)}},
							obj{"match": obj{"op": "==", "left": obj{"ct": obj{"key": "proto-dst", "dir": "original"}}, "right": one(ports)}})
					} else {
						e = append(e, obj{"match": obj{"op": "==", "left": obj{"payload": obj{"protocol": r.Proto, "field": "dport"}}, "right": one(ports)}})
					}
				} else if r.Proto != "" {
					e = append(e, obj{"match": obj{"op": "==", "left": obj{"meta": obj{"key": "l4proto"}}, "right": l4Name(r.Proto)}})
				}
				e = append(e, obj{"counter": obj{"packets": 0, "bytes": 0}})
				if r.Log {
					e = append(e, obj{"log": obj{"prefix": commentPrefix + r.ID + " "}})
				}
				e = append(e, obj{r.Action: nil})
				return e
			}
			c := commentPrefix + r.ID
			if r.Comment != "" {
				c += " " + r.Comment
			}
			if len(v4) > 0 {
				rule(c, build("ip", v4))
			}
			if len(v6) > 0 {
				rule(c, build("ip6", v6))
			}
			if len(v4) == 0 && len(v6) == 0 {
				rule(c, build("", nil))
			}
		}
	}
	b, _ := json.Marshal(obj{"nftables": list})
	return b
}
