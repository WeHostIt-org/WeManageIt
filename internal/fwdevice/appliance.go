package fwdevice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/fwrules"
)

func (a api) basic(req *http.Request, _ []byte) { req.SetBasicAuth(a.User, a.Secret) }

// ---- OPNsense: the rules under Firewall, Rules (Automation before), which
// have an API. Changes wait in the configuration until they are applied.

type opnsense struct{ api }

// picked reads a field of OPNsense's: text, or its choices with the
// selected ones marked.
func picked(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var options map[string]struct {
		Selected json.RawMessage `json:"selected"`
	}
	if json.Unmarshal(raw, &options) != nil {
		return strings.Trim(string(raw), `"`)
	}
	out := []string{}
	for k, o := range options {
		if v := strings.Trim(string(o.Selected), `"`); v == "1" || v == "true" {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

func (d opnsense) Read(ctx context.Context, _ []string) (State, error) {
	var v struct {
		Filter struct {
			Rules struct {
				Rule json.RawMessage `json:"rule"`
			} `json:"rules"`
		} `json:"filter"`
	}
	if err := d.call(ctx, "GET", "/api/firewall/filter/get", nil, &v, d.basic); err != nil {
		return State{}, err
	}
	s := State{Name: "OPNsense", Items: []Item{}}
	rules := map[string]map[string]json.RawMessage{}
	// Without rules it answers an empty list instead of an object.
	if raw := strings.TrimSpace(string(v.Filter.Rules.Rule)); raw != "" && raw != "[]" && raw != "null" {
		if err := json.Unmarshal(v.Filter.Rules.Rule, &rules); err != nil {
			return s, errors.New("OPNsense answered in a form WeManageIt does not read")
		}
	}
	type entry struct {
		seq int
		Item
	}
	list := []entry{}
	for id, raw := range rules {
		f := func(k string) string { return picked(raw[k]) }
		orAny := func(s string) string {
			if s == "" {
				return "any"
			}
			return s
		}
		note := f("description")
		it := Item{ID: id, Rule: Rule{Direction: f("direction"), Action: map[string]string{"pass": "accept", "block": "drop"}[f("action")], Protocol: f("protocol"), Source: orAny(f("source_net")), Destination: orAny(f("destination_net")),
			Ports: f("destination_port"), Interface: f("interface"), Comment: note, Off: f("enabled") == "0"}}
		if it.Rule.Action == "" {
			it.Rule.Action = f("action")
		}
		if marked(note) {
			it.Managed = true
			m := map[string]any{"action": f("action"), "interface": f("interface"), "direction": f("direction"), "ipprotocol": f("ipprotocol"), "protocol": orAny(f("protocol")),
				"source_net": orAny(f("source_net")), "destination_net": orAny(f("destination_net")), "destination_port": f("destination_port"), "log": map[bool]string{true: "1", false: "0"}[f("log") == "1"], "description": note}
			if it.Rule.Off {
				m["enabled"] = "0" // never written: it shows as changed
			}
			it.Text = text(m)
		} else {
			it.Text = id
		}
		seq, _ := strconv.Atoi(f("sequence"))
		it.seq = seq
		list = append(list, entry{seq, it})
	}
	slices.SortFunc(list, func(a, b entry) int {
		if a.seq != b.seq {
			return a.seq - b.seq
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, e := range list {
		s.Items = append(s.Items, e.Item)
	}
	return s, nil
}

// result is OPNsense's answer to a change, which is 200 also when it was
// refused.
type opnResult struct {
	Result      string         `json:"result"`
	Status      string         `json:"status"`
	Revision    string         `json:"revision"`
	UUID        string         `json:"uuid"`
	Validations map[string]any `json:"validations"`
}

func (d opnsense) change(ctx context.Context, path string, body any, want ...string) (opnResult, error) {
	if body == nil {
		body = map[string]any{}
	}
	var r opnResult
	if err := d.call(ctx, "POST", path, body, &r, d.basic); err != nil {
		return r, err
	}
	if got := strings.ToLower(strings.TrimSpace(r.Result + r.Status)); !slices.ContainsFunc(want, func(w string) bool { return strings.HasPrefix(got, w) }) {
		for k, v := range r.Validations {
			return r, fmt.Errorf("OPNsense refused a rule: %s: %s", k, str(v))
		}
		return r, errors.New("OPNsense did not accept the change")
	}
	return r, nil
}

func (d opnsense) Write(ctx context.Context, now State, next []string, hold time.Duration) (string, error) {
	// Older versions keep a savepoint and go back to it 60 seconds after an
	// apply unless told not to; newer ones no longer have it.
	token := ""
	if hold > 0 {
		r, err := d.change(ctx, "/api/firewall/filter/savepoint", nil, "ok")
		if err != nil && !missing(err) {
			return "", err
		}
		if err == nil && opnRevision.MatchString(r.Revision) {
			token = r.Revision
		}
	}
	// Rules of one interface are read by their number. When the first of the
	// others has a low one, the new rules are moved before it. (Floating and
	// interface group rules are always read before, whoever wrote them.)
	first := map[string]Item{}
	for _, it := range now.Items {
		if _, ok := first[it.Rule.Interface]; !it.Managed && !ok {
			first[it.Rule.Interface] = it
		}
	}
	for i, t := range next {
		v, err := fields(t)
		if err != nil {
			return "", err
		}
		v["enabled"], v["quick"], v["sequence"] = "1", "1", strconv.Itoa(i+1)
		r, err := d.change(ctx, "/api/firewall/filter/addRule", map[string]any{"rule": v}, "saved")
		if err != nil {
			return "", err
		}
		if other, ok := first[str(v["interface"])]; ok && other.seq <= len(next) {
			_, err := d.change(ctx, "/api/firewall/filter/moveRuleBefore/"+url.PathEscape(r.UUID)+"/"+url.PathEscape(other.ID), nil, "ok")
			if missing(err) {
				return "", fmt.Errorf("this version of OPNsense cannot move rules through its API; give its first rule a sequence above %d", len(next))
			} else if err != nil {
				return "", err
			}
		}
	}
	for _, it := range now.Items {
		if it.Managed {
			if _, err := d.change(ctx, "/api/firewall/filter/delRule/"+it.ID, nil, "deleted", "not found"); err != nil {
				return "", err
			}
		}
	}
	path := "/api/firewall/filter/apply"
	if token != "" {
		path += "/" + token
	}
	_, err := d.change(ctx, path, nil, "ok")
	return token, err
}

var opnRevision = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func (d opnsense) Keep(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	// It answers with the output of the cancelled wait, not a status.
	return d.call(ctx, "POST", "/api/firewall/filter/cancelRollback/"+token, map[string]any{}, nil, d.basic)
}

func (d opnsense) Undo(ctx context.Context, token string) error {
	if token == "" {
		return errNoUndo
	}
	return d.call(ctx, "POST", "/api/firewall/filter/revert/"+token, map[string]any{}, nil, d.basic)
}

// ---- pfSense, through the REST API package (pfrest.org), version 2. A
// rule's ID is its place in the list.

type pfsense struct{ api }

func (d pfsense) key(req *http.Request, _ []byte) { req.Header.Set("X-API-Key", d.Secret) }

func (d pfsense) Read(ctx context.Context, _ []string) (State, error) {
	var v struct {
		Data []map[string]any `json:"data"`
	}
	if err := d.call(ctx, "GET", "/api/v2/firewall/rules?limit=0", nil, &v, d.key); err != nil {
		return State{}, err
	}
	s := State{Name: "pfSense", Items: []Item{}}
	for _, r := range v.Data {
		iface := str(r["interface"])
		if l := strs(r["interface"]); len(l) > 0 {
			iface = strings.Join(l, ",")
		}
		dir := str(r["direction"])
		if floating, _ := r["floating"].(bool); !floating || dir == "" {
			dir = "in"
		}
		port := strings.ReplaceAll(str(r["destination_port"]), "-", ":")
		log, _ := r["log"].(bool)
		off, _ := r["disabled"].(bool)
		note := str(r["descr"])
		it := Item{ID: str(r["id"]), Rule: Rule{Direction: dir, Action: map[string]string{"pass": "accept", "block": "drop", "reject": "reject"}[str(r["type"])], Protocol: str(r["protocol"]), Source: str(r["source"]),
			Destination: str(r["destination"]), Ports: strings.ReplaceAll(port, ":", "-"), Interface: iface, Comment: note, Off: off}}
		if marked(note) {
			it.Managed = true
			m := map[string]any{"type": str(r["type"]), "interface": iface, "direction": dir, "ipprotocol": str(r["ipprotocol"]), "protocol": r["protocol"],
				"source": str(r["source"]), "destination": str(r["destination"]), "destination_port": nil, "log": log, "descr": note}
			if port != "" {
				m["destination_port"] = port
			}
			if off {
				m["disabled"] = true
			}
			it.Text = text(m)
		} else {
			it.Text = text(r)
		}
		s.Items = append(s.Items, it)
	}
	return s, nil
}

func (d pfsense) Write(ctx context.Context, now State, next []string, _ time.Duration) (string, error) {
	// From the last to the first: removing one moves those after it.
	ids := []int{}
	for _, it := range now.Items {
		if it.Managed {
			n, err := strconv.Atoi(it.ID)
			if err != nil {
				return "", errors.New("pfSense answered in a form WeManageIt does not read")
			}
			ids = append(ids, n)
		}
	}
	slices.Sort(ids)
	for _, n := range slices.Backward(ids) {
		if err := d.call(ctx, "DELETE", "/api/v2/firewall/rule?id="+strconv.Itoa(n), nil, nil, d.key); err != nil {
			return "", err
		}
	}
	for i, t := range next {
		v, err := fields(t)
		if err != nil {
			return "", err
		}
		v["interface"], v["placement"] = []string{str(v["interface"])}, i
		if str(v["direction"]) == "out" {
			v["floating"], v["quick"] = true, true
		} else {
			delete(v, "direction") // a rule of an interface is about what comes in
		}
		if err := d.call(ctx, "POST", "/api/v2/firewall/rule", v, nil, d.key); err != nil {
			return "", err
		}
	}
	return "", d.call(ctx, "POST", "/api/v2/firewall/apply", map[string]any{}, nil, d.key)
}

func (pfsense) Keep(context.Context, string) error { return nil }
func (pfsense) Undo(context.Context, string) error { return errNoUndo }

// ---- MikroTik RouterOS 7, through its REST API. The new rules are added
// switched off; one script on the router then switches them on and the old
// ones off, so nothing depends on the connection, and a scheduler on the
// router switches back unless the change is kept.

type mikrotik struct{ api }

const (
	mtNew       = "wmi-new:"
	mtOld       = "wmi-old:"
	mtScheduler = "wemanageit-rollback"
	mtFilters   = `"/ip firewall filter";"/ipv6 firewall filter"`
)

// The scripts are the same for every change: they find WeManageIt's rules
// by the start of their comment, and nothing is ever put into them.
var (
	mtSwitch = mtEach("wmi:", mtOld, "yes") + mtEach(mtNew, "wmi:", "no")
	mtBack   = mtDrop("wmi:") + mtDrop(mtNew) + mtEach(mtOld, "wmi:", "no") + mtUnschedule
	mtKeep   = mtDrop(mtOld) + mtUnschedule

	mtUnschedule = `/system scheduler remove [find name="` + mtScheduler + `"];`
)

// mtEach gives the rules whose comment starts with from another start, and
// switches them on or off.
func mtEach(from, to, disabled string) string {
	out := ""
	for _, menu := range []string{"/ip firewall filter", "/ipv6 firewall filter"} {
		out += `:foreach r in=[` + menu + ` find where comment~"^` + from + `"] do={:local c [` + menu + ` get $r comment];` +
			menu + ` set $r disabled=` + disabled + ` comment=("` + to + `" . [:pick $c ` + strconv.Itoa(len(from)) + ` [:len $c]])};`
	}
	return out
}

func mtDrop(from string) string {
	return `/ip firewall filter remove [find where comment~"^` + from + `"];/ipv6 firewall filter remove [find where comment~"^` + from + `"];`
}

var mtMenus = []struct{ path, family string }{{"/rest/ip/firewall/filter", "inet"}, {"/rest/ipv6/firewall/filter", "inet6"}}

var mtFields = []string{"chain", "action", "comment", "src-address", "dst-address", "dst-port", "protocol", "in-interface", "out-interface", "log-prefix"}

func (d mikrotik) Read(ctx context.Context, _ []string) (State, error) {
	var res map[string]any
	if err := d.call(ctx, "GET", "/rest/system/resource", nil, &res, d.basic); err != nil {
		return State{}, err
	}
	s := State{Name: str(res["board-name"]), Version: str(res["version"]), Items: []Item{}}
	for _, menu := range mtMenus {
		var list []map[string]any
		if err := d.call(ctx, "GET", menu.path, nil, &list, d.basic); err != nil {
			return s, err
		}
		for _, r := range list {
			if str(r["dynamic"]) == "true" {
				continue
			}
			note := str(r["comment"])
			if strings.HasPrefix(note, mtNew) || strings.HasPrefix(note, mtOld) {
				continue // switched off, of a change that is not kept yet
			}
			dir := map[string]string{"input": "in", "output": "out", "forward": "container"}[str(r["chain"])]
			it := Item{ID: str(r[".id"]), Rule: Rule{Direction: dir, Action: str(r["action"]), Protocol: str(r["protocol"]), Source: str(r["src-address"]), Destination: str(r["dst-address"]), Ports: str(r["dst-port"]),
				Interface: str(r["in-interface"]) + str(r["out-interface"]), Comment: note, Off: str(r["disabled"]) == "true"}}
			m := map[string]any{"family": menu.family}
			for _, k := range mtFields {
				v := str(r[k])
				if strings.HasSuffix(k, "-address") {
					v = strings.TrimSuffix(strings.TrimSuffix(v, "/32"), "/128")
				}
				if v != "" {
					m[k] = v
				}
			}
			if str(r["log"]) == "true" {
				m["log"] = "true"
			}
			if marked(note) {
				it.Managed = true
				if it.Rule.Off {
					m["disabled"] = "true"
				}
			}
			it.Text = text(m)
			s.Items = append(s.Items, it)
		}
	}
	return s, nil
}

func (d mikrotik) script(ctx context.Context, script string) error {
	return d.call(ctx, "POST", "/rest/execute", map[string]any{"script": script, "as-string": ""}, nil, d.basic)
}

func (d mikrotik) Write(ctx context.Context, now State, next []string, hold time.Duration) (string, error) {
	// What an interrupted change left.
	if err := d.script(ctx, mtDrop(mtNew)+mtDrop(mtOld)); err != nil {
		return "", err
	}
	// Before the first rule of the chain, in order.
	first := map[string]string{}
	for _, menu := range mtMenus {
		var list []map[string]any
		if err := d.call(ctx, "GET", menu.path, nil, &list, d.basic); err != nil {
			return "", err
		}
		for _, r := range list {
			if first[menu.family] == "" && str(r["dynamic"]) != "true" {
				first[menu.family] = str(r[".id"])
			}
		}
	}
	for _, t := range next {
		v, err := fields(t)
		if err != nil {
			return "", err
		}
		family := str(v["family"])
		delete(v, "family")
		v["comment"], v["disabled"] = mtNew+strings.TrimPrefix(str(v["comment"]), fwrules.Mark), "true"
		if first[family] != "" {
			v["place-before"] = first[family]
		}
		path := mtMenus[0].path
		if family == "inet6" {
			path = mtMenus[1].path
		}
		if err := d.call(ctx, "PUT", path, v, nil, d.basic); err != nil {
			_ = d.script(context.WithoutCancel(ctx), mtDrop(mtNew))
			return "", err
		}
	}
	token := ""
	if hold > 0 {
		if err := d.script(ctx, mtUnschedule); err != nil {
			return "", err
		}
		if err := d.call(ctx, "PUT", "/rest/system/scheduler", map[string]any{"name": mtScheduler, "interval": strconv.Itoa(int(hold.Seconds())) + "s", "policy": "read,write,policy,test", "on-event": mtBack,
			"comment": "Puts the firewall rules from before WeManageIt's last change back unless it is kept"}, nil, d.basic); err != nil {
			_ = d.script(context.WithoutCancel(ctx), mtDrop(mtNew))
			return "", err
		}
		token = mtScheduler
	}
	if err := d.script(ctx, mtSwitch); err != nil {
		return token, err
	}
	if hold == 0 {
		return "", d.script(ctx, mtKeep)
	}
	return token, nil
}

func (d mikrotik) Keep(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	// Once the router has switched back there is nothing to keep.
	var list []map[string]any
	if err := d.call(ctx, "GET", "/rest/system/scheduler?name="+mtScheduler, nil, &list, d.basic); err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrTakenBack
	}
	return d.script(ctx, mtKeep)
}

func (d mikrotik) Undo(ctx context.Context, token string) error {
	if token == "" {
		return errNoUndo
	}
	var list []map[string]any
	if err := d.call(ctx, "GET", "/rest/system/scheduler?name="+mtScheduler, nil, &list, d.basic); err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	return d.script(ctx, mtBack)
}

// ErrTakenBack is Keep's when the device has already gone back.
var ErrTakenBack = errors.New("the device already put the previous rules back")

// ---- OpenWrt, through ubus over HTTP (uhttpd-mod-ubus and rpcd). Changes
// are applied with rpcd's own rollback, which goes back by itself.

type openwrt struct{ api }

const noSession = "00000000000000000000000000000000"

var ubusErrors = map[int]string{2: "the call is not valid", 4: "it is not there", 5: "there is no answer", 6: "the user may not do this", 7: "it took too long"}

type ubusError int

func (e ubusError) Error() string {
	if s := ubusErrors[int(e)]; s != "" {
		return "OpenWrt: " + s
	}
	return fmt.Sprintf("OpenWrt answered with error %d", int(e))
}

func (d openwrt) ubus(ctx context.Context, session, object, method string, args, out any) error {
	var v struct {
		Result []json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := d.call(ctx, "POST", "/ubus", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "call", "params": []any{session, object, method, args}}, &v, func(*http.Request, []byte) {}); err != nil {
		return err
	}
	if v.Error != nil {
		if v.Error.Code == -32002 {
			return ubusError(6)
		}
		return errors.New("OpenWrt: " + d.scrub(v.Error.Message))
	}
	code := 0
	if len(v.Result) == 0 || json.Unmarshal(v.Result[0], &code) != nil {
		return errors.New("OpenWrt answered in a form WeManageIt does not read")
	}
	if code != 0 {
		return ubusError(code)
	}
	if out != nil && len(v.Result) > 1 {
		return json.Unmarshal(v.Result[1], out)
	}
	return nil
}

func (d openwrt) login(ctx context.Context, lasts time.Duration) (string, error) {
	var v struct {
		Session string `json:"ubus_rpc_session"`
	}
	if err := d.ubus(ctx, noSession, "session", "login", map[string]any{"username": d.User, "password": d.Secret, "timeout": int(lasts.Seconds())}, &v); err != nil {
		if err == ubusError(6) {
			return "", StatusError{d.Kind, 403, ""}
		}
		return "", err
	}
	if !owSession.MatchString(v.Session) {
		return "", errors.New("OpenWrt answered in a form WeManageIt does not read")
	}
	return v.Session, nil
}

var owSession = regexp.MustCompile(`^[0-9a-f]{32}$`)

var owFields = []string{"name", "family", "proto", "target", "src", "dest", "src_ip", "dest_ip", "dest_port"}

func (d openwrt) read(ctx context.Context, session string) (State, error) {
	s := State{Name: "OpenWrt", Items: []Item{}}
	var v struct {
		Values map[string]map[string]any `json:"values"`
	}
	if err := d.ubus(ctx, session, "uci", "get", map[string]any{"config": "firewall"}, &v); err != nil {
		return s, err
	}
	type entry struct {
		at float64
		Item
	}
	list := []entry{}
	for id, r := range v.Values {
		if str(r[".type"]) != "rule" {
			continue
		}
		get := func(k string) string {
			if l, ok := r[k].([]any); ok {
				return strings.Join(strs(l), " ")
			}
			return str(r[k])
		}
		dir := "in"
		switch {
		case get("src") == "":
			dir = "out"
		case get("dest") != "":
			dir = "container"
		}
		zone := get("src")
		if dir == "out" {
			zone = get("dest")
		}
		off := get("enabled") == "0"
		it := Item{ID: id, Managed: strings.HasPrefix(id, "wmi_"), Rule: Rule{Direction: dir, Action: strings.ToLower(get("target")), Protocol: get("proto"), Source: get("src_ip"), Destination: get("dest_ip"),
			Ports: get("dest_port"), Interface: zone, Comment: get("name"), Off: off}}
		m := map[string]any{}
		for _, k := range owFields {
			if x := get(k); x != "" {
				m[k] = x
			}
		}
		if off {
			m["enabled"] = "0"
		}
		it.Text = text(m)
		at, _ := r[".index"].(float64)
		list = append(list, entry{at, it})
	}
	slices.SortFunc(list, func(a, b entry) int { return int(a.at - b.at) })
	for _, e := range list {
		s.Items = append(s.Items, e.Item)
	}
	return s, nil
}

func (d openwrt) Read(ctx context.Context, _ []string) (State, error) {
	session, err := d.login(ctx, 5*time.Minute)
	if err != nil {
		return State{}, err
	}
	s, err := d.read(ctx, session)
	if err != nil {
		return s, err
	}
	var board struct {
		Model   string `json:"model"`
		Release struct {
			Version string `json:"version"`
		} `json:"release"`
	}
	if d.ubus(ctx, session, "system", "board", map[string]any{}, &board) == nil {
		s.Name, s.Version = board.Model, board.Release.Version
	}
	return s, nil
}

func (d openwrt) Write(ctx context.Context, now State, next []string, hold time.Duration) (string, error) {
	session, err := d.login(ctx, hold+10*time.Minute)
	if err != nil {
		return "", err
	}
	stage := func() error {
		order := []string{}
		for _, it := range now.Items {
			if it.Managed {
				if err := d.ubus(ctx, session, "uci", "delete", map[string]any{"config": "firewall", "section": it.ID}, nil); err != nil && err != ubusError(4) {
					return err
				}
			}
		}
		for i, t := range next {
			v, err := fields(t)
			if err != nil {
				return err
			}
			id := "wmi_" + strconv.Itoa(i+1)
			if err := d.ubus(ctx, session, "uci", "add", map[string]any{"config": "firewall", "type": "rule", "name": id, "values": v}, nil); err != nil {
				return err
			}
			order = append(order, id)
		}
		if len(order) == 0 {
			return nil
		}
		// First among the sections: rules are read in order.
		return d.ubus(ctx, session, "uci", "order", map[string]any{"config": "firewall", "sections": order}, nil)
	}
	if err := stage(); err != nil {
		_ = d.ubus(context.WithoutCancel(ctx), session, "uci", "revert", map[string]any{"config": "firewall"}, nil)
		return "", err
	}
	args := map[string]any{"rollback": hold > 0}
	if hold > 0 {
		args["timeout"] = int(hold.Seconds())
	}
	if err := d.ubus(ctx, session, "uci", "apply", args, nil); err != nil {
		_ = d.ubus(context.WithoutCancel(ctx), session, "uci", "revert", map[string]any{"config": "firewall"}, nil)
		if err == ubusError(6) {
			return "", errors.New("OpenWrt refused to apply: another change waits to be confirmed there, or the user may not change the firewall")
		}
		return "", err
	}
	if hold == 0 {
		return "", nil
	}
	return session, nil
}

func (d openwrt) Keep(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	err := d.ubus(ctx, token, "uci", "confirm", map[string]any{}, nil)
	if err == ubusError(5) || err == ubusError(6) {
		return ErrTakenBack
	}
	return err
}

func (d openwrt) Undo(ctx context.Context, token string) error {
	if token == "" {
		return errNoUndo
	}
	err := d.ubus(ctx, token, "uci", "rollback", map[string]any{}, nil)
	if err == ubusError(5) {
		return nil
	}
	return err
}
