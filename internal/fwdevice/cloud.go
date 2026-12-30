package fwdevice

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/fwrules"
)

func (a api) bearer(req *http.Request, _ []byte) {
	req.Header.Set("Authorization", "Bearer "+a.Secret)
}

func numeric(s string) bool { _, err := strconv.ParseUint(s, 10, 64); return err == nil }

// ---- Hetzner Cloud: a firewall's rules are always written together, and
// each has a description.

type hetzner struct{ api }

type hetznerRule struct {
	Direction      string   `json:"direction"`
	Protocol       string   `json:"protocol"`
	Port           *string  `json:"port,omitempty"`
	SourceIPs      []string `json:"source_ips,omitempty"`
	DestinationIPs []string `json:"destination_ips,omitempty"`
	Description    *string  `json:"description,omitempty"`
}

func (d hetzner) Targets(ctx context.Context) ([]Target, error) {
	out := []Target{}
	for page := 1; page > 0 && page <= 20; {
		var v struct {
			Firewalls []struct {
				ID   json.Number `json:"id"`
				Name string      `json:"name"`
			} `json:"firewalls"`
			Meta struct {
				Pagination struct {
					Next *int `json:"next_page"`
				} `json:"pagination"`
			} `json:"meta"`
		}
		if err := d.call(ctx, "GET", "/firewalls?per_page=50&page="+strconv.Itoa(page), nil, &v, d.bearer); err != nil {
			return nil, err
		}
		for _, f := range v.Firewalls {
			out = append(out, Target{f.ID.String(), f.Name})
		}
		page = 0
		if v.Meta.Pagination.Next != nil {
			page = *v.Meta.Pagination.Next
		}
	}
	return out, nil
}

func (d hetzner) Read(ctx context.Context, _ []string) (State, error) {
	if !numeric(d.Target) {
		return State{}, errors.New("Choose a firewall")
	}
	var v struct {
		Firewall struct {
			Name  string            `json:"name"`
			Rules []json.RawMessage `json:"rules"`
		} `json:"firewall"`
	}
	if err := d.call(ctx, "GET", "/firewalls/"+d.Target, nil, &v, d.bearer); err != nil {
		return State{}, err
	}
	s := State{Name: v.Firewall.Name, Items: []Item{}}
	for _, raw := range v.Firewall.Rules {
		var r hetznerRule
		if json.Unmarshal(raw, &r) != nil {
			return s, errors.New("Hetzner Cloud answered in a form WeManageIt does not read")
		}
		ips, port, note := r.SourceIPs, "", ""
		if r.Direction == "out" {
			ips = r.DestinationIPs
		}
		if r.Port != nil {
			port = *r.Port
		}
		if r.Description != nil {
			note = *r.Description
		}
		it := Item{raw: raw, Text: string(raw), Rule: Rule{Direction: r.Direction, Action: "accept", Protocol: r.Protocol, Ports: port, Comment: note}}
		it.Rule.side(strings.Join(ips, ", "))
		if marked(note) {
			it.Managed = true
			it.Text = text(map[string]any{"direction": r.Direction, "protocol": r.Protocol, "port": port, "ips": ips, "description": note})
		}
		s.Items = append(s.Items, it)
	}
	return s, nil
}

// side puts the other side's address where the direction says.
func (r *Rule) side(remote string) {
	if r.Direction == "out" {
		r.Destination = remote
	} else {
		r.Source = remote
	}
}

func (d hetzner) Write(ctx context.Context, now State, next []string, _ time.Duration) (string, error) {
	rules := []any{}
	for _, t := range next {
		v, err := fields(t)
		if err != nil {
			return "", err
		}
		note, ips := str(v["description"]), strs(v["ips"])
		r := hetznerRule{Direction: str(v["direction"]), Protocol: str(v["protocol"]), Description: &note}
		if p := str(v["port"]); p != "" {
			r.Port = &p
		}
		if r.Direction == "out" {
			r.DestinationIPs = ips
		} else {
			r.SourceIPs = ips
		}
		rules = append(rules, r)
	}
	for _, it := range now.Items {
		if !it.Managed {
			rules = append(rules, it.raw)
		}
	}
	return "", d.call(ctx, "POST", "/firewalls/"+d.Target+"/actions/set_rules", map[string]any{"rules": rules}, nil, d.bearer)
}

func (hetzner) Keep(context.Context, string) error { return nil }
func (hetzner) Undo(context.Context, string) error { return errNoUndo }

var errNoUndo = errors.New("the device does not take a change back by itself")

// ---- DigitalOcean: a firewall is always written whole, and its rules have
// no description.

type digitalocean struct{ api }

type doSide struct {
	Addresses []string `json:"addresses"`
}

type doRule struct {
	Protocol     string          `json:"protocol"`
	Ports        string          `json:"ports"`
	Action       string          `json:"action"`
	Sources      json.RawMessage `json:"sources"`
	Destinations json.RawMessage `json:"destinations"`
}

func (d digitalocean) Targets(ctx context.Context) ([]Target, error) {
	var v struct {
		Firewalls []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"firewalls"`
	}
	if err := d.call(ctx, "GET", "/firewalls?per_page=200", nil, &v, d.bearer); err != nil {
		return nil, err
	}
	out := []Target{}
	for _, f := range v.Firewalls {
		out = append(out, Target{f.ID, f.Name})
	}
	return out, nil
}

var doID = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

func (d digitalocean) Read(ctx context.Context, owned []string) (State, error) {
	if !doID.MatchString(d.Target) {
		return State{}, errors.New("Choose a firewall")
	}
	var v struct {
		Firewall json.RawMessage `json:"firewall"`
	}
	if err := d.call(ctx, "GET", "/firewalls/"+d.Target, nil, &v, d.bearer); err != nil {
		return State{}, err
	}
	var f struct {
		Name     string            `json:"name"`
		Inbound  []json.RawMessage `json:"inbound_rules"`
		Outbound []json.RawMessage `json:"outbound_rules"`
	}
	if json.Unmarshal(v.Firewall, &f) != nil || f.Name == "" {
		return State{}, errors.New("DigitalOcean answered in a form WeManageIt does not read")
	}
	s := State{Name: f.Name, Items: []Item{}, raw: v.Firewall}
	for dir, list := range map[string][]json.RawMessage{"in": f.Inbound, "out": f.Outbound} {
		for _, raw := range list {
			var r doRule
			if json.Unmarshal(raw, &r) != nil {
				return s, errors.New("DigitalOcean answered in a form WeManageIt does not read")
			}
			side := r.Sources
			if dir == "out" {
				side = r.Destinations
			}
			var a doSide
			var all map[string]json.RawMessage
			_, _ = json.Unmarshal(side, &a), json.Unmarshal(side, &all)
			// Droplets, tags, load balancers and clusters are more than
			// addresses: such a rule is never one of WeManageIt's.
			more := []string{}
			for k, x := range all {
				if k != "addresses" && string(x) != "null" && string(x) != "[]" {
					more = append(more, k)
				}
			}
			slices.Sort(more)
			ports := r.Ports
			switch {
			case r.Protocol == "icmp":
				ports = ""
			case ports == "0" || ports == "all":
				ports = "1-65535"
			}
			action := "accept"
			if r.Action == "deny" {
				action = "drop"
			}
			it := Item{raw: raw, Text: string(raw), Rule: Rule{Direction: dir, Action: action, Protocol: r.Protocol, Ports: ports}}
			it.Rule.side(strings.Join(append(slices.Clone(a.Addresses), more...), ", "))
			if len(more) == 0 && action == "accept" {
				it.Text = text(map[string]any{"direction": dir, "protocol": r.Protocol, "ports": ports, "addresses": sorted(a.Addresses)})
			}
			s.Items = append(s.Items, it)
		}
	}
	slices.SortStableFunc(s.Items, func(a, b Item) int { return strings.Compare(a.Rule.Direction, b.Rule.Direction) })
	claim(s.Items, sortedField(owned, "addresses"))
	return s, nil
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	if out == nil {
		out = []string{}
	}
	slices.Sort(out)
	return out
}

func (d digitalocean) Write(ctx context.Context, now State, next []string, _ time.Duration) (string, error) {
	var body map[string]json.RawMessage
	if json.Unmarshal(now.raw, &body) != nil {
		return "", errors.New("the firewall was not read")
	}
	// What the API only answers.
	for _, k := range []string{"id", "status", "created_at", "pending_changes"} {
		delete(body, k)
	}
	in, out := []any{}, []any{}
	for _, t := range next {
		v, err := fields(t)
		if err != nil {
			return "", err
		}
		side := map[string]any{"addresses": strs(v["addresses"])}
		r := map[string]any{"protocol": str(v["protocol"])}
		switch p := str(v["ports"]); p {
		case "":
		case "1-65535":
			r["ports"] = "0"
		default:
			r["ports"] = p
		}
		if str(v["direction"]) == "out" {
			r["destinations"] = side
			out = append(out, r)
		} else {
			r["sources"] = side
			in = append(in, r)
		}
	}
	for _, it := range now.Items {
		if it.Managed {
			continue
		}
		if it.Rule.Direction == "out" {
			out = append(out, it.raw)
		} else {
			in = append(in, it.raw)
		}
	}
	body["inbound_rules"], _ = json.Marshal(in)
	body["outbound_rules"], _ = json.Marshal(out)
	return "", d.call(ctx, "PUT", "/firewalls/"+d.Target, body, nil, d.bearer)
}

func (digitalocean) Keep(context.Context, string) error { return nil }
func (digitalocean) Undo(context.Context, string) error { return errNoUndo }

// ---- OVHcloud's Edge Network Firewall: at most 20 numbered rules for an
// IPv4 address, each made or removed on its own.

type ovh struct{ api }

var ovhRegions = map[string]string{"eu": "https://eu.api.ovh.com/1.0", "ca": "https://ca.api.ovh.com/1.0", "us": "https://api.us.ovhcloud.com/1.0"}

// ovhWait is how often a rule being removed is asked about; tests shorten
// it.
var ovhWait = 2 * time.Second

func (d ovh) send(ctx context.Context, method, path string, body, out any) error {
	// Signed with OVHcloud's own clock, which this one may differ from.
	var at json.Number
	if err := d.call(ctx, "GET", "/auth/time", nil, &at, func(*http.Request, []byte) {}); err != nil {
		return err
	}
	return d.call(ctx, method, path, body, out, func(req *http.Request, raw []byte) {
		sum := sha1.Sum([]byte(strings.Join([]string{d.Secret, d.Extra, method, d.URL + path, string(raw), at.String()}, "+")))
		req.Header.Set("X-Ovh-Application", d.User)
		req.Header.Set("X-Ovh-Consumer", d.Extra)
		req.Header.Set("X-Ovh-Timestamp", at.String())
		req.Header.Set("X-Ovh-Signature", "$1$"+hex.EncodeToString(sum[:]))
	})
}

// place is the API's path of the address: target is an address, or a block
// and an address in it, as 192.0.2.0/28 192.0.2.4.
func (d ovh) place() (string, error) {
	block, ip, two := strings.Cut(d.Target, " ")
	if !two {
		ip = block
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return "", errors.New("Give the IPv4 address the firewall is for")
	}
	if !strings.Contains(block, "/") {
		block += "/32"
	}
	p, err := netip.ParsePrefix(block)
	if err != nil || !p.Contains(a) {
		return "", errors.New("The address is not in that block")
	}
	return "/ip/" + url.PathEscape(p.String()) + "/firewall/" + a.String(), nil
}

var firstNumber = regexp.MustCompile(`\d+`)

func (d ovh) Read(ctx context.Context, owned []string) (State, error) {
	base, err := d.place()
	if err != nil {
		return State{}, err
	}
	var fw struct {
		Enabled bool   `json:"enabled"`
		State   string `json:"state"`
	}
	if err := d.send(ctx, "GET", base, nil, &fw); missing(err) {
		return State{}, errors.New("OVHcloud has no Edge Network Firewall for this address yet; create it there first")
	} else if err != nil {
		return State{}, err
	}
	s := State{Name: d.Target, Items: []Item{}, Version: map[bool]string{true: "on", false: "off"}[fw.Enabled]}
	var seqs []int
	if err := d.send(ctx, "GET", base+"/rule", nil, &seqs); err != nil {
		return s, err
	}
	slices.Sort(seqs)
	for _, n := range seqs {
		var v map[string]any
		if err := d.send(ctx, "GET", base+"/rule/"+strconv.Itoa(n), nil, &v); missing(err) {
			continue
		} else if err != nil {
			return s, err
		}
		if str(v["state"]) == "removalPending" {
			continue
		}
		port := 0
		if m := firstNumber.FindString(str(v["destinationPort"])); m != "" {
			port, _ = strconv.Atoi(m)
		}
		option := str(v["tcpOption"])
		fragments, _ := v["fragments"].(bool)
		if o, ok := v["tcpOption"].(map[string]any); ok {
			option = str(o["option"])
			fragments, _ = o["fragments"].(bool)
		}
		src := str(v["source"])
		if src == "any" || src == "0.0.0.0/0" {
			src = ""
		} else if p, err := fwrules.ParsePrefix(src); err == nil {
			src = fwrules.PrefixString(p)
		}
		it := Item{ID: strconv.Itoa(n), Rule: Rule{Direction: "in", Action: map[string]string{"permit": "accept", "deny": "drop"}[str(v["action"])], Protocol: str(v["protocol"]), Source: src, Comment: option}}
		if port > 0 {
			it.Rule.Ports = strconv.Itoa(port)
		}
		it.Text = text(map[string]any{"action": str(v["action"]), "protocol": str(v["protocol"]), "source": src, "port": port, "established": option == "established"})
		ranged := strings.ContainsAny(str(v["destinationPort"]), "-:")
		if src2 := str(v["sourcePort"]); src2 != "" || fragments || option == "syn" || ranged {
			it.Text = text(v) // more than WeManageIt writes
		}
		s.Items = append(s.Items, it)
	}
	claim(s.Items, owned)
	return s, nil
}

func (d ovh) Write(ctx context.Context, now State, next []string, _ time.Duration) (string, error) {
	base, err := d.place()
	if err != nil {
		return "", err
	}
	used, others, first := map[int]bool{}, 0, 20
	for _, it := range now.Items {
		if !it.Managed {
			n, _ := strconv.Atoi(it.ID)
			used[n], others = true, others+1
			first = min(first, n)
		}
	}
	if others+len(next) > 20 {
		return "", fmt.Errorf("OVHcloud keeps 20 rules for an address: %d are there already and %d are needed", others, len(next))
	}
	// Room for the new rules before the others, in order; the numbers of
	// WeManageIt's old ones are free once those are gone.
	free := []int{}
	for n := range 20 {
		if !used[n] {
			free = append(free, n)
		}
	}
	if others > 0 && len(next) > 0 && free[len(next)-1] > first {
		return "", fmt.Errorf("OVHcloud reads rules by number, and rule %d, which is not WeManageIt's, leaves no room before it for %d rules; move it to a higher number", first, len(next))
	}
	for _, it := range now.Items {
		if it.Managed {
			if err := d.send(ctx, "DELETE", base+"/rule/"+it.ID, nil, nil); err != nil && !missing(err) {
				return "", err
			}
		}
	}
	for _, it := range now.Items {
		if it.Managed {
			if err := d.gone(ctx, base+"/rule/"+it.ID); err != nil {
				return "", err
			}
		}
	}
	for i, t := range next {
		v, err := fields(t)
		if err != nil {
			return "", err
		}
		r := map[string]any{"sequence": free[i], "action": str(v["action"]), "protocol": str(v["protocol"])}
		if s := str(v["source"]); s != "" {
			if !strings.Contains(s, "/") {
				s += "/32"
			}
			r["source"] = s
		}
		if p, _ := strconv.Atoi(str(v["port"])); p > 0 {
			r["destinationPort"] = p
		}
		if est, _ := v["established"].(bool); est {
			r["tcpOption"] = map[string]any{"option": "established"}
		}
		if err := d.send(ctx, "POST", base+"/rule", r, nil); err != nil {
			return "", err
		}
	}
	return "", nil
}

// gone waits until a removed rule's number is free.
func (d ovh) gone(ctx context.Context, path string) error {
	for range 30 {
		if err := d.send(ctx, "GET", path, nil, nil); missing(err) {
			return nil
		} else if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(ovhWait):
		}
	}
	return errors.New("OVHcloud is still removing a rule")
}

func (ovh) Keep(context.Context, string) error { return nil }
func (ovh) Undo(context.Context, string) error { return errNoUndo }
