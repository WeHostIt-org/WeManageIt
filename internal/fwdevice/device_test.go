package fwdevice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/fwrules"
)

// The stand-ins below answer the way each API's documentation says; no real
// device or account is used.

func body(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, _ := io.ReadAll(r.Body)
	v := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Errorf("%s %s: %v", r.Method, r.URL, err)
		}
	}
	return v
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// fake is a stand-in: its handler, and what it has as [comment or text] in
// order. back is its own way back, when it has one.
type fake struct {
	http.Handler
	config Config
	back   func()
	count  func() int
}

func fakeHetzner(t *testing.T) *fake {
	rules := []any{map[string]any{"direction": "in", "protocol": "tcp", "port": "9", "source_ips": []any{"0.0.0.0/0"}, "destination_ips": []any{}, "description": "mine"}}
	m := http.NewServeMux()
	m.HandleFunc("GET /firewalls", func(w http.ResponseWriter, r *http.Request) {
		answer(w, 200, map[string]any{"firewalls": []any{map[string]any{"id": 42, "name": "web"}}, "meta": map[string]any{"pagination": map[string]any{"next_page": nil}}})
	})
	m.HandleFunc("GET /firewalls/42", func(w http.ResponseWriter, r *http.Request) {
		answer(w, 200, map[string]any{"firewall": map[string]any{"id": 42, "name": "web", "rules": rules}})
	})
	m.HandleFunc("POST /firewalls/42/actions/set_rules", func(w http.ResponseWriter, r *http.Request) {
		rules = body(t, r)["rules"].([]any)
		answer(w, 201, map[string]any{"actions": []any{}})
	})
	return &fake{Handler: m, config: Config{Target: "42", Secret: "token"}, count: func() int { return len(rules) }}
}

func fakeDigitalOcean(t *testing.T) *fake {
	const id = "bb4b2611-3d72-467b-8602-280330ecd65c"
	fw := map[string]any{"id": id, "name": "web", "status": "succeeded", "created_at": "2026-01-01T00:00:00Z", "pending_changes": []any{}, "droplet_ids": []any{7.0}, "tags": []any{"web"},
		"inbound_rules":  []any{map[string]any{"protocol": "tcp", "ports": "9", "sources": map[string]any{"tags": []any{"lb"}}}},
		"outbound_rules": []any{map[string]any{"protocol": "tcp", "ports": "0", "destinations": map[string]any{"addresses": []any{"0.0.0.0/0", "::/0"}}}}}
	m := http.NewServeMux()
	m.HandleFunc("GET /firewalls", func(w http.ResponseWriter, r *http.Request) {
		answer(w, 200, map[string]any{"firewalls": []any{fw}})
	})
	m.HandleFunc("GET /firewalls/"+id, func(w http.ResponseWriter, r *http.Request) { answer(w, 200, map[string]any{"firewall": fw}) })
	m.HandleFunc("PUT /firewalls/"+id, func(w http.ResponseWriter, r *http.Request) {
		b := body(t, r)
		if b["id"] != nil || len(b["droplet_ids"].([]any)) != 1 || b["name"] != "web" {
			t.Errorf("body %v", b)
		}
		b["id"] = id
		fw = b
		answer(w, 200, map[string]any{"firewall": fw})
	})
	return &fake{Handler: m, config: Config{Target: id, Secret: "token"}, count: func() int { return len(fw["inbound_rules"].([]any)) + len(fw["outbound_rules"].([]any)) }}
}

func fakeOVH(t *testing.T) *fake {
	ovhWait = time.Millisecond
	rules := map[int]map[string]any{19: {"sequence": 19, "action": "deny", "protocol": "ipv4", "source": "any", "state": "ok"}}
	going := map[int]int{}
	m := http.NewServeMux()
	m.HandleFunc("GET /auth/time", func(w http.ResponseWriter, r *http.Request) { answer(w, 200, 1800000000) })
	base := "/ip/{block}/firewall/192.0.2.4"
	m.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("block") != "192.0.2.0/28" {
			t.Errorf("block %q", r.PathValue("block"))
		}
		answer(w, 200, map[string]any{"enabled": true, "state": "ok"})
	})
	m.HandleFunc("GET "+base+"/rule", func(w http.ResponseWriter, r *http.Request) {
		out := []int{}
		for n := range rules {
			out = append(out, n)
		}
		answer(w, 200, out)
	})
	m.HandleFunc("GET "+base+"/rule/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		if going[n] > 0 {
			if going[n]--; going[n] == 0 {
				delete(rules, n)
			}
		}
		if rules[n] == nil {
			answer(w, 404, map[string]any{"message": "gone"})
			return
		}
		answer(w, 200, rules[n])
	})
	m.HandleFunc("DELETE "+base+"/rule/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		rules[n]["state"], going[n] = "removalPending", 2
		answer(w, 200, rules[n])
	})
	m.HandleFunc("POST "+base+"/rule", func(w http.ResponseWriter, r *http.Request) {
		b := body(t, r)
		n := int(b["sequence"].(float64))
		if rules[n] != nil {
			answer(w, 409, map[string]any{"message": "This rule exists already"})
			return
		}
		out := map[string]any{"sequence": n, "action": b["action"], "protocol": b["protocol"], "source": "any", "state": "creationPending"}
		if b["source"] != nil {
			out["source"] = b["source"]
		}
		if p, ok := b["destinationPort"].(float64); ok {
			out["destinationPort"] = fmt.Sprintf("eq %.0f", p)
		}
		if o, ok := b["tcpOption"].(map[string]any); ok {
			out["tcpOption"] = o["option"]
		}
		rules[n] = out
		answer(w, 200, out)
	})
	signed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/time" && (r.Header.Get("X-Ovh-Application") != "app" || !strings.HasPrefix(r.Header.Get("X-Ovh-Signature"), "$1$") || r.Header.Get("X-Ovh-Timestamp") != "1800000000") {
			t.Errorf("not signed: %v", r.Header)
		}
		m.ServeHTTP(w, r)
	})
	return &fake{Handler: signed, config: Config{Target: "192.0.2.0/28 192.0.2.4", User: "app", Secret: "secret", Extra: "consumer"}, count: func() int { return len(rules) }}
}

func fakeOPNsense(t *testing.T, savepoints bool) *fake {
	choice := func(v string) any {
		return map[string]any{"any": map[string]any{"value": "any", "selected": 0}, v: map[string]any{"value": v, "selected": 1}}
	}
	rules := map[string]any{"u0": map[string]any{"enabled": "1", "sequence": "1", "action": choice("pass"), "interface": choice("wan"), "direction": choice("in"), "ipprotocol": choice("inet"), "protocol": choice("any"),
		"source_net": "any", "destination_net": "any", "destination_port": "", "log": "0", "description": "mine"}}
	n, applied := 0, 0
	var saved map[string]any
	copyOf := func() map[string]any {
		out := map[string]any{}
		for k, v := range rules {
			out[k] = v
		}
		return out
	}
	m := http.NewServeMux()
	base := "/api/firewall/filter/"
	m.HandleFunc("GET "+base+"get", func(w http.ResponseWriter, r *http.Request) {
		var v any = rules
		if len(rules) == 0 {
			v = []any{}
		}
		answer(w, 200, map[string]any{"filter": map[string]any{"rules": map[string]any{"rule": v}}})
	})
	m.HandleFunc("POST "+base+"addRule", func(w http.ResponseWriter, r *http.Request) {
		v := body(t, r)["rule"].(map[string]any)
		if v["interface"] == "bad" {
			answer(w, 200, map[string]any{"result": "failed", "validations": map[string]any{"rule.interface": "Option not in list."}})
			return
		}
		for _, k := range []string{"action", "interface", "direction", "ipprotocol", "protocol"} {
			v[k] = choice(v[k].(string))
		}
		n++
		rules["u"+strconv.Itoa(n)] = v
		answer(w, 200, map[string]any{"result": "saved", "uuid": "u" + strconv.Itoa(n)})
	})
	m.HandleFunc("POST "+base+"delRule/{id}", func(w http.ResponseWriter, r *http.Request) {
		delete(rules, r.PathValue("id"))
		answer(w, 200, map[string]any{"result": "deleted"})
	})
	m.HandleFunc("POST "+base+"moveRuleBefore/{id}/{target}", func(w http.ResponseWriter, r *http.Request) {
		// It gives the rule the target's number and the target and all after
		// it a higher one.
		num := func(id string) int {
			n, _ := strconv.Atoi(rules[id].(map[string]any)["sequence"].(string))
			return n
		}
		at := num(r.PathValue("target"))
		for id := range rules {
			if n := num(id); n >= at && id != r.PathValue("id") {
				rules[id].(map[string]any)["sequence"] = strconv.Itoa(n + 1)
			}
		}
		rules[r.PathValue("id")].(map[string]any)["sequence"] = strconv.Itoa(at)
		answer(w, 200, map[string]any{"status": "ok"})
	})
	m.HandleFunc("POST "+base+"apply", func(w http.ResponseWriter, r *http.Request) {
		applied++
		answer(w, 200, map[string]any{"status": "OK\n\n"})
	})
	f := &fake{Handler: m, config: Config{Target: "wan", User: "key", Secret: "secret"}, count: func() int { return len(rules) }}
	if savepoints {
		m.HandleFunc("POST "+base+"savepoint", func(w http.ResponseWriter, r *http.Request) {
			saved = copyOf()
			answer(w, 200, map[string]any{"status": "ok", "retention": "60", "revision": "1800000000.1234"})
		})
		m.HandleFunc("POST "+base+"apply/1800000000.1234", func(w http.ResponseWriter, r *http.Request) { answer(w, 200, map[string]any{"status": "ok"}) })
		m.HandleFunc("POST "+base+"cancelRollback/1800000000.1234", func(w http.ResponseWriter, r *http.Request) {
			saved = nil
			answer(w, 200, map[string]any{"status": ""})
		})
		f.back = func() { rules = saved }
		m.HandleFunc("POST "+base+"revert/1800000000.1234", func(w http.ResponseWriter, r *http.Request) {
			f.back()
			answer(w, 200, map[string]any{"status": "ok"})
		})
	}
	return f
}

func fakePfSense(t *testing.T) *fake {
	rules := []map[string]any{{"type": "pass", "interface": []any{"lan"}, "ipprotocol": "inet", "protocol": nil, "source": "lan", "destination": "any", "destination_port": nil, "descr": "mine", "disabled": false, "log": false, "floating": false}}
	m := http.NewServeMux()
	m.HandleFunc("GET /api/v2/firewall/rules", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "key" {
			answer(w, 401, map[string]any{"message": "no"})
			return
		}
		for i := range rules {
			rules[i]["id"] = i
		}
		answer(w, 200, map[string]any{"code": 200, "status": "ok", "data": rules})
	})
	m.HandleFunc("POST /api/v2/firewall/rule", func(w http.ResponseWriter, r *http.Request) {
		v := body(t, r)
		at := int(v["placement"].(float64))
		delete(v, "placement")
		if v["direction"] != nil && v["floating"] != true {
			t.Errorf("a direction needs a floating rule: %v", v)
		}
		rules = slices.Insert(rules, at, v)
		answer(w, 200, map[string]any{"data": v})
	})
	m.HandleFunc("DELETE /api/v2/firewall/rule", func(w http.ResponseWriter, r *http.Request) {
		i, _ := strconv.Atoi(r.URL.Query().Get("id"))
		rules = slices.Delete(rules, i, i+1)
		answer(w, 200, map[string]any{"data": map[string]any{}})
	})
	m.HandleFunc("POST /api/v2/firewall/apply", func(w http.ResponseWriter, r *http.Request) { answer(w, 200, map[string]any{}) })
	return &fake{Handler: m, config: Config{Target: "wan", Secret: "key"}, count: func() int { return len(rules) }}
}

func fakeMikroTik(t *testing.T) *fake {
	lists := map[string][]map[string]any{"ip": {{".id": "*0", "chain": "forward", "action": "passthrough", "dynamic": "true", "comment": "special dummy rule"}, {".id": "*1", "chain": "input", "action": "accept", "comment": "mine"}}, "ipv6": {}}
	n := 1
	scheduler := ""
	rename := func(from, to, disabled string) {
		for _, l := range lists {
			for _, r := range l {
				if c := r["comment"].(string); strings.HasPrefix(c, from) {
					r["comment"], r["disabled"] = to+strings.TrimPrefix(c, from), disabled
				}
			}
		}
	}
	drop := func(from string) {
		for k, l := range lists {
			lists[k] = slices.DeleteFunc(l, func(r map[string]any) bool { return strings.HasPrefix(r["comment"].(string), from) })
		}
	}
	// Each piece the scripts are made of, and what RouterOS would do.
	pieces := []struct {
		text string
		do   func()
	}{
		{mtEach("wmi:", mtOld, "yes"), func() { rename("wmi:", mtOld, "true") }}, {mtEach(mtNew, "wmi:", "no"), func() { rename(mtNew, "wmi:", "false") }},
		{mtEach(mtOld, "wmi:", "no"), func() { rename(mtOld, "wmi:", "false") }}, {mtDrop("wmi:"), func() { drop("wmi:") }}, {mtDrop(mtNew), func() { drop(mtNew) }}, {mtDrop(mtOld), func() { drop(mtOld) }},
		{mtUnschedule, func() { scheduler = "" }},
	}
	run := func(script string) {
		for script != "" {
			found := false
			for _, p := range pieces {
				if strings.HasPrefix(script, p.text) {
					p.do()
					script, found = script[len(p.text):], true
					break
				}
			}
			if !found {
				t.Fatalf("unknown script %q", script)
			}
		}
	}
	m := http.NewServeMux()
	m.HandleFunc("GET /rest/system/resource", func(w http.ResponseWriter, r *http.Request) {
		answer(w, 200, map[string]any{"board-name": "CHR", "version": "7.20 (stable)"})
	})
	m.HandleFunc("GET /rest/{ip}/firewall/filter", func(w http.ResponseWriter, r *http.Request) { answer(w, 200, lists[r.PathValue("ip")]) })
	m.HandleFunc("PUT /rest/{ip}/firewall/filter", func(w http.ResponseWriter, r *http.Request) {
		k, v := r.PathValue("ip"), body(t, r)
		at := len(lists[k])
		if b, ok := v["place-before"]; ok {
			if at = slices.IndexFunc(lists[k], func(r map[string]any) bool { return r[".id"] == b }); at < 0 {
				t.Errorf("place-before %v", b)
				at = 0
			}
			delete(v, "place-before")
		}
		n++
		v[".id"] = "*" + strconv.Itoa(n)
		for _, a := range []string{"src-address", "dst-address"} {
			if s, _ := v[a].(string); k == "ipv6" && s != "" && !strings.Contains(s, "/") {
				v[a] = s + "/128"
			}
		}
		lists[k] = slices.Insert(lists[k], at, v)
		answer(w, 201, v)
	})
	m.HandleFunc("PUT /rest/system/scheduler", func(w http.ResponseWriter, r *http.Request) {
		scheduler = body(t, r)["on-event"].(string)
		answer(w, 201, map[string]any{})
	})
	m.HandleFunc("GET /rest/system/scheduler", func(w http.ResponseWriter, r *http.Request) {
		out := []any{}
		if scheduler != "" {
			out = append(out, map[string]any{"name": mtScheduler})
		}
		answer(w, 200, out)
	})
	m.HandleFunc("POST /rest/execute", func(w http.ResponseWriter, r *http.Request) {
		run(body(t, r)["script"].(string))
		answer(w, 200, map[string]any{"ret": ""})
	})
	return &fake{Handler: m, config: Config{User: "wmi", Secret: "secret"}, back: func() { run(scheduler) }, count: func() int { return len(lists["ip"]) - 1 + len(lists["ipv6"]) }}
}

func fakeOpenWrt(t *testing.T) *fake {
	type section struct {
		id string
		v  map[string]any
	}
	live := []section{{"cfg0192bd", map[string]any{".type": "rule", "name": "mine", "src": "wan", "target": "ACCEPT", "proto": []any{"tcp", "udp"}}}, {"cfg02dc81", map[string]any{".type": "zone", "name": "wan"}}}
	const session = "0123456789abcdef0123456789abcdef"
	staged := slices.Clone(live)
	var before []section
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := body(t, r)["params"].([]any)
		call, args := p[1].(string)+" "+p[2].(string), p[3].(map[string]any)
		reply := func(v ...any) {
			answer(w, 200, map[string]any{"jsonrpc": "2.0", "id": 1, "result": v})
		}
		if call == "session login" {
			if args["password"] != "secret" {
				reply(6)
				return
			}
			reply(0, map[string]any{"ubus_rpc_session": session})
			return
		}
		if p[0] != session {
			answer(w, 200, map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32002, "message": "Access denied"}})
			return
		}
		switch call {
		case "system board":
			reply(0, map[string]any{"model": "x86", "release": map[string]any{"version": "24.10.4"}})
		case "uci get":
			out := map[string]any{}
			for i, s := range staged {
				v := map[string]any{".index": i}
				for k, x := range s.v {
					v[k] = x
				}
				out[s.id] = v
			}
			reply(0, map[string]any{"values": out})
		case "uci delete":
			staged = slices.DeleteFunc(slices.Clone(staged), func(s section) bool { return s.id == args["section"] })
			reply(0)
		case "uci add":
			v := args["values"].(map[string]any)
			v[".type"] = args["type"]
			staged = append(slices.Clone(staged), section{args["name"].(string), v})
			reply(0, map[string]any{"section": args["name"]})
		case "uci order":
			first := []section{}
			for _, id := range args["sections"].([]any) {
				first = append(first, staged[slices.IndexFunc(staged, func(s section) bool { return s.id == id })])
			}
			for _, s := range staged {
				if !slices.Contains(args["sections"].([]any), any(s.id)) {
					first = append(first, s)
				}
			}
			staged = first
			reply(0)
		case "uci apply":
			if before != nil {
				reply(6)
				return
			}
			if args["rollback"] == true {
				before = live
			}
			live = staged
			reply(0)
		case "uci confirm":
			if before == nil {
				reply(5)
				return
			}
			before = nil
			reply(0)
		case "uci rollback":
			live, staged, before = before, before, nil
			reply(0)
		case "uci revert":
			staged = live
			reply(0)
		default:
			t.Errorf("call %s", call)
			reply(3)
		}
	})
	return &fake{Handler: h, config: Config{Target: "wan", User: "root", Secret: "secret"}, back: func() { live, staged, before = before, before, nil }, count: func() int { return len(live) - 1 }}
}

func open(t *testing.T, kind string, f *fake) Device {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := f.config
	c.Kind, c.URL, c.Client = kind, srv.URL, srv.Client()
	d, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func ruleset(t *testing.T, engine string, port int) fwrules.Ruleset {
	t.Helper()
	p := []fwrules.PortRange{{From: port, To: port}}
	rs := fwrules.Ruleset{Engine: engine, Rules: []fwrules.Rule{
		{ID: "ssh", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 22, To: 22}}, Remote: []string{"203.0.113.7", "198.51.100.0/24"}, Comment: "Office"},
		{ID: "web", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: p},
	}}
	switch engine {
	case fwrules.OVH:
	case fwrules.Hetzner, fwrules.DigitalOcean:
		rs.Rules = append(rs.Rules, fwrules.Rule{ID: "dns", Direction: fwrules.Out, Action: fwrules.Accept, Proto: fwrules.UDP, Remote: []string{"2001:db8::1"}}, fwrules.Rule{ID: "ping", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.ICMP})
	default:
		rs.Rules[0].Remote = append(rs.Rules[0].Remote, "2001:db8::1")
		rs.Rules = append(rs.Rules, fwrules.Rule{ID: "smtp", Direction: fwrules.Out, Action: fwrules.Reject, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 25, To: 25}, {From: 465, To: 470}}, Log: engine != fwrules.OpenWrt})
	}
	if engine == fwrules.MikroTik || engine == fwrules.OpenWrt {
		rs.Rules = append(rs.Rules, fwrules.Rule{ID: "db", Direction: fwrules.Container, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: p, Local: []string{"192.0.2.10"}})
	}
	n, err := fwrules.Normalize(rs)
	if err != nil {
		t.Fatalf("%s: %v", engine, err)
	}
	return n
}

// TestDevices walks every kind through a change that is kept, one that is
// taken back, and the removal; rules of others never move.
func TestDevices(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		fake       func(*testing.T) *fake
	}{
		{"OPNsense", fwrules.OPNsense, func(t *testing.T) *fake { return fakeOPNsense(t, false) }}, {"OPNsense with savepoints", fwrules.OPNsense, func(t *testing.T) *fake { return fakeOPNsense(t, true) }},
		{"pfSense", fwrules.PfSense, fakePfSense}, {"MikroTik", fwrules.MikroTik, fakeMikroTik}, {"OpenWrt", fwrules.OpenWrt, fakeOpenWrt},
		{"Hetzner", fwrules.Hetzner, fakeHetzner}, {"DigitalOcean", fwrules.DigitalOcean, fakeDigitalOcean}, {"OVHcloud", fwrules.OVH, fakeOVH},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, f := context.Background(), c.fake(t)
			d, others := open(t, c.kind, f), f.count()
			owned := []string{}
			read := func(want []string) State {
				t.Helper()
				s, err := d.Read(ctx, owned)
				if err != nil {
					t.Fatal(err)
				}
				if !Same(c.kind, s.Managed(), want) {
					t.Fatalf("read\n%s\nwant\n%s", strings.Join(Canonical(c.kind, s.Managed()), "\n"), strings.Join(Canonical(c.kind, want), "\n"))
				}
				if n := len(s.Items) - len(s.Managed()); n != others {
					t.Fatalf("%d rules of others, want %d", n, others)
				}
				return s
			}
			now := read(nil)
			first, second := fwrules.DeviceRules(ruleset(t, c.kind, 443), f.config.Target), fwrules.DeviceRules(ruleset(t, c.kind, 8443), f.config.Target)
			if c.kind == fwrules.OVH {
				first, second = fwrules.DeviceRules(ruleset(t, c.kind, 443), ""), fwrules.DeviceRules(ruleset(t, c.kind, 8443), "")
			}
			token, err := d.Write(ctx, now, first, 2*time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if (token != "") != (f.back != nil) {
				t.Fatalf("token %q", token)
			}
			if err := d.Keep(ctx, token); err != nil {
				t.Fatal(err)
			}
			owned = first
			now = read(first)
			if i := slices.IndexFunc(now.Items, func(i Item) bool { return !i.Managed }); c.kind != fwrules.DigitalOcean && c.kind != fwrules.MikroTik && i < len(first) {
				t.Fatalf("a rule of others is at %d, before WeManageIt's", i)
			}
			// Taken back: by the device, or by writing what was there.
			back := func() {
				t.Helper()
				if token, err = d.Write(ctx, now, second, 2*time.Minute); err != nil {
					t.Fatal(err)
				}
				owned = second
				now = read(second)
			}
			back()
			if token != "" {
				if err := d.Undo(ctx, token); err != nil {
					t.Fatal(err)
				}
			} else if _, err := d.Write(ctx, now, first, 0); err != nil {
				t.Fatal(err)
			}
			owned = first
			now = read(first)
			if f.back != nil {
				back()
				f.back()
				owned = first
				now = read(first)
				if c.kind != fwrules.OPNsense {
					if err := d.Keep(ctx, token); err != ErrTakenBack {
						t.Fatalf("keep after the device went back: %v", err)
					}
				}
			}
			if token, err = d.Write(ctx, now, []string{}, time.Minute); err != nil {
				t.Fatal(err)
			}
			if err := d.Keep(ctx, token); err != nil {
				t.Fatal(err)
			}
			owned = nil
			read(nil)
			if f.count() != others {
				t.Fatalf("%d rules left", f.count())
			}
			if l, ok := d.(Lister); ok {
				if list, err := l.Targets(ctx); err != nil || len(list) != 1 || list[0].Name != "web" || list[0].ID != f.config.Target {
					t.Fatalf("%v %v", list, err)
				}
			}
		})
	}
}

// TestDeviceErrors: what a device says is shown, never the credentials.
func TestDeviceErrors(t *testing.T) {
	d := open(t, fwrules.PfSense, &fake{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer(w, 400, map[string]any{"message": "bad key topsecret for you"})
	}), config: Config{Secret: "topsecret"}})
	if _, err := d.Read(context.Background(), nil); err == nil || strings.Contains(err.Error(), "topsecret") || !strings.Contains(err.Error(), "bad key") {
		t.Fatal(err)
	}
	f := fakeOpenWrt(t)
	f.config.Secret = "wrong"
	if _, err := open(t, fwrules.OpenWrt, f).Read(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "refused the credentials") {
		t.Fatal(err)
	}
	f = fakeOPNsense(t, false)
	o := open(t, fwrules.OPNsense, f)
	now, _ := o.Read(context.Background(), nil)
	if _, err := o.Write(context.Background(), now, fwrules.DeviceRules(ruleset(t, fwrules.OPNsense, 1), "bad"), 0); err == nil || !strings.Contains(err.Error(), "Option not in list") {
		t.Fatal(err)
	}
	v := fakeOVH(t)
	many := make([]string, 20)
	ov := open(t, fwrules.OVH, v)
	now, _ = ov.Read(context.Background(), nil)
	if _, err := ov.Write(context.Background(), now, many, 0); err == nil || !strings.Contains(err.Error(), "20 rules") {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://10.0.0.1", "https://u:p@10.0.0.1", "https://10.0.0.1/x", "10.0.0.1", ""} {
		if _, err := CheckURL(fwrules.OPNsense, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if u, err := CheckURL(fwrules.OPNsense, "https://10.0.0.1:8443/"); err != nil || u != "https://10.0.0.1:8443" {
		t.Error(u, err)
	}
	if _, err := New(Config{Kind: fwrules.OPNsense, CA: "x"}); err == nil {
		t.Error("a certificate that is not one was accepted")
	}
}
