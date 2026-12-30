package cloud

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// fakeThing is a snapshot, volume, address, firewall, network or SSH key
// in a fake account.
type fakeThing struct {
	Kind, ID, Name, Location string
	Size                     float64
	// Server is what it is attached to, or was taken from.
	Server  string
	InUse   bool
	Labels  map[string]string
	Created time.Time
	Pending bool
	Body    map[string]any
}

// thing puts a resource in an account.
func (f *fakeCloud) thing(provider string, x fakeThing) *fakeThing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.put(provider, x)
}

func (f *fakeCloud) put(provider string, x fakeThing) *fakeThing {
	f.next++
	if x.ID == "" {
		x.ID = strconv.FormatInt(f.next, 10)
	}
	if x.Created.IsZero() {
		x.Created = f.time()
	}
	if x.Labels == nil {
		x.Labels = map[string]string{}
	}
	if f.things == nil {
		f.things = map[string][]*fakeThing{}
	}
	f.things[provider] = append(f.things[provider], &x)
	return &x
}

func (f *fakeCloud) of(provider, kind string) []*fakeThing {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*fakeThing{}
	for _, x := range f.things[provider] {
		if x.Kind == kind {
			out = append(out, x)
		}
	}
	return out
}

func (f *fakeCloud) drop(provider, kind, id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, x := range f.things[provider] {
		if x.Kind == kind && x.ID == id {
			f.things[provider] = append(f.things[provider][:i:i], f.things[provider][i+1:]...)
			return true
		}
	}
	return false
}

func num(s string) any {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil
	}
	return n
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

var hzPaths = map[string]string{"/volumes": "volume", "/primary_ips": "ip", "/firewalls": "firewall", "/networks": "network", "/ssh_keys": "ssh-key", "/images": "snapshot"}

func hzThing(x *fakeThing) map[string]any {
	out := map[string]any{"id": num(x.ID), "name": x.Name, "status": "available", "created": x.Created.UTC().Format(time.RFC3339), "labels": x.Labels, "protection": map[string]any{"delete": false}}
	if x.Location != "" {
		out["location"] = map[string]any{"name": x.Location}
	}
	switch x.Kind {
	case "snapshot":
		out["name"], out["description"], out["image_size"], out["created_from"] = nil, x.Name, x.Size, map[string]any{"id": num(x.Server)}
		if x.Pending {
			out["status"], out["image_size"] = "creating", nil
		}
	case "volume":
		out["size"], out["server"] = x.Size, num(x.Server)
	case "ip":
		out["ip"], out["assignee_id"] = "203.0.113.200", num(x.Server)
	case "firewall":
		out["rules"], out["applied_to"] = x.Body["rules"], make([]any, map[bool]int{true: 1}[x.InUse])
	case "network":
		out["ip_range"], out["servers"] = x.Body["ip_range"], make([]int64, map[bool]int{true: 1}[x.InUse])
	case "ssh-key":
		out["fingerprint"] = "b7:2f"
	}
	return out
}

// hetznerMore answers what is not about servers' lists; false when the
// request is not its.
func (f *fakeCloud) hetznerMore(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
	enc := json.NewEncoder(w)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	if r.Method == "GET" && path == "/pricing" {
		_, _ = w.Write(fixture(f.t, "hetzner_pricing.json"))
		return true
	}
	if r.Method == "GET" && strings.HasPrefix(path, "/actions/") {
		_ = enc.Encode(map[string]any{"action": map[string]any{"id": 3, "status": "success"}})
		return true
	}
	base, id, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	kind, ok := hzPaths["/"+base]
	if r.Method == "GET" && base == "floating_ips" {
		_ = enc.Encode(map[string]any{"floating_ips": []any{}, "meta": map[string]any{"pagination": map[string]any{"next_page": nil}}})
		return true
	}
	if !ok || kind == "snapshot" && r.Method == "GET" && r.URL.Query().Get("type") != "snapshot" {
		return false
	}
	switch r.Method {
	case "GET":
		list := []any{}
		for _, x := range f.of(Hetzner, kind) {
			list = append(list, hzThing(x))
		}
		_ = enc.Encode(map[string]any{base: list, "meta": map[string]any{"pagination": map[string]any{"next_page": nil}}})
	case "POST":
		f.mu.Lock()
		mode := f.thingMode
		f.mu.Unlock()
		if mode == "refuse" {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_input","message":"not allowed"}}`))
			return true
		}
		labels := map[string]string{}
		if l, ok := in["labels"].(map[string]any); ok {
			for k, v := range l {
				labels[k] = fmt.Sprint(v)
			}
		}
		size, _ := in["size"].(float64)
		x := fakeThing{Kind: kind, Name: str(in, "name"), Location: str(in, "location"), Size: size, Labels: labels, Body: in}
		if n, ok := in["server"].(float64); ok {
			x.Server, x.InUse = strconv.Itoa(int(n)), true
		}
		made := f.thing(Hetzner, x)
		if mode == "drop" {
			w.WriteHeader(504)
			return true
		}
		w.WriteHeader(201)
		_ = enc.Encode(map[string]any{strings.TrimSuffix(base, "s"): hzThing(made)})
	case "DELETE":
		if !f.drop(Hetzner, kind, id) {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"not found"}}`))
			return true
		}
		w.WriteHeader(204)
	}
	return true
}

func (f *fakeCloud) doMore(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
	enc := json.NewEncoder(w)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	kinds := map[string][2]string{"/snapshots": {"snapshot", "snapshots"}, "/volumes": {"volume", "volumes"}, "/reserved_ips": {"ip", "reserved_ips"}, "/firewalls": {"firewall", "firewalls"},
		"/vpcs": {"network", "vpcs"}, "/account/keys": {"ssh-key", "ssh_keys"}}
	show := func(x *fakeThing) map[string]any {
		out := map[string]any{"id": x.ID, "name": x.Name, "created_at": x.Created.UTC().Format(time.RFC3339), "tags": []string{}, "size_gigabytes": x.Size}
		switch x.Kind {
		case "snapshot":
			out["resource_id"], out["resource_type"], out["regions"] = x.Server, "droplet", []string{x.Location}
		case "volume":
			out["region"], out["droplet_ids"] = map[string]any{"slug": x.Location}, []any{}
			if x.Server != "" {
				out["droplet_ids"] = []any{num(x.Server)}
			}
		case "ip":
			out = map[string]any{"ip": x.ID, "region": map[string]any{"slug": x.Location}, "droplet": nil}
		case "firewall":
			out["inbound_rules"], out["droplet_ids"] = x.Body["inbound_rules"], []any{}
		case "network":
			out["region"], out["ip_range"], out["default"] = x.Location, x.Body["ip_range"], false
		case "ssh-key":
			out = map[string]any{"id": num(x.ID), "name": x.Name, "fingerprint": "b7:2f"}
		}
		return out
	}
	if path == "/account" {
		_ = enc.Encode(map[string]any{"account": map[string]any{"droplet_limit": 4, "reserved_ip_limit": 3, "volume_limit": 100}})
		return true
	}
	if path == "/customers/my/invoices" {
		_ = enc.Encode(map[string]any{"invoices": []any{map[string]any{"invoice_uuid": "22737513-0ea7-4206-8ceb-98a575af7681", "amount": "12.34", "invoice_period": "2026-11"}}, "links": map[string]any{}})
		return true
	}
	if strings.HasPrefix(path, "/customers/my/invoices/") {
		_ = enc.Encode(map[string]any{"invoice_items": f.bill, "links": map[string]any{}})
		return true
	}
	if r.Method == "POST" && (path == "/tags" || strings.HasPrefix(path, "/firewalls/") && strings.HasSuffix(path, "/tags") || strings.HasPrefix(path, "/volumes/")) {
		w.WriteHeader(204)
		return true
	}
	for p, k := range kinds {
		switch {
		case r.Method == "GET" && path == p:
			list := []any{}
			for _, x := range f.of(DigitalOcean, k[0]) {
				list = append(list, show(x))
			}
			_ = enc.Encode(map[string]any{k[1]: list, "links": map[string]any{}, "meta": map[string]any{"total": len(list)}})
			return true
		case r.Method == "POST" && path == p:
			size, _ := in["size_gigabytes"].(float64)
			x := f.thing(DigitalOcean, fakeThing{Kind: k[0], Name: str(in, "name"), Location: str(in, "region"), Size: size, Body: in})
			w.WriteHeader(201)
			_ = enc.Encode(map[string]any{map[string]string{"network": "vpc", "ssh-key": "ssh_key"}[k[0]] + map[bool]string{true: k[0]}[k[0] == "volume" || k[0] == "firewall"]: show(x)})
			return true
		case r.Method == "DELETE" && strings.HasPrefix(path, p+"/"):
			if !f.drop(DigitalOcean, k[0], strings.TrimPrefix(path, p+"/")) {
				w.WriteHeader(404)
				return true
			}
			w.WriteHeader(204)
			return true
		}
	}
	return false
}

// extra makes the actions beside power and resize; the caller holds the
// lock.
func (f *fakeCloud) extra(provider string, s *fakeServer, kind string, in map[string]any) bool {
	switch kind {
	case "reboot", "reset":
		s.Boots++
		s.Rescued = s.RescueNext
	case "enable_rescue":
		s.RescueNext = true
	case "disable_rescue":
		s.RescueNext = false
	case "rebuild":
		s.Rebuilt++
		s.Image, s.Status = fmt.Sprint(in["image"]), "running"
		if u := str(in, "user_data"); u != "" {
			s.UserData = u
		}
	case "create_image", "snapshot":
		labels := map[string]string{}
		if l, ok := in["labels"].(map[string]any); ok {
			for k, v := range l {
				labels[k] = fmt.Sprint(v)
			}
		}
		f.put(provider, fakeThing{Kind: "snapshot", Name: str(in, "description") + str(in, "name"), Size: 10, Server: strconv.FormatInt(s.ID, 10), Location: s.Location, Labels: labels, Pending: f.slowSnapshots})
	default:
		return false
	}
	return true
}

// ovhFake is one region of a fake OpenStack, under /ovh.
type ovhFake struct {
	servers map[string]map[string]any
	things  map[string]map[string]any
	actions []string
	signIns int
	// expire refuses the first token once.
	expire bool
}

func (f *fakeCloud) openstack(w http.ResponseWriter, r *http.Request, path string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := f.ovh
	enc := json.NewEncoder(w)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	if path == "/v3/auth/tokens" {
		o.signIns++
		if !strings.Contains(string(body), testToken) || !strings.Contains(string(body), "user-Ab1") {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("X-Subject-Token", "tok-"+strconv.Itoa(o.signIns))
		w.WriteHeader(201)
		catalog := []any{}
		for _, s := range []string{"compute", "image", "network", "volumev3"} {
			ends := []any{map[string]any{"interface": "public", "region_id": "GRA11", "url": f.srv.URL + "/ovh/GRA11/" + s},
				map[string]any{"interface": "public", "region_id": "EVIL1", "url": "https://evil.example/" + s}}
			catalog = append(catalog, map[string]any{"type": s, "endpoints": ends})
		}
		_ = enc.Encode(map[string]any{"token": map[string]any{"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "catalog": catalog}})
		return
	}
	if path == "/prices" {
		_, _ = w.Write(fixture(f.t, "ovh_catalog.json"))
		return
	}
	if !strings.HasPrefix(r.Header.Get("X-Auth-Token"), "tok-") || o.expire && r.Header.Get("X-Auth-Token") == "tok-1" {
		w.WriteHeader(401)
		return
	}
	p, ok := strings.CutPrefix(path, "/GRA11")
	if !ok {
		w.WriteHeader(404)
		return
	}
	all := func(kind string) []any {
		out := []any{}
		keys := []string{}
		for k := range o.things {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.HasPrefix(k, kind+"/") {
				out = append(out, o.things[k])
			}
		}
		return out
	}
	add := func(kind, wrap string) {
		x, _ := in[wrap].(map[string]any)
		f.next++
		id := fmt.Sprintf("%08d-aaaa-bbbb-cccc-000000000000", f.next)
		x["id"], x["status"], x["created_at"] = id, "available", f.time().UTC().Format("2006-01-02T15:04:05.000000")
		if kind == "key" {
			id = str(x, "name")
		}
		o.things[kind+"/"+id] = x
		w.WriteHeader(201)
		_ = enc.Encode(map[string]any{wrap: x})
	}
	switch {
	case p == "/compute/limits":
		_ = enc.Encode(map[string]any{"limits": map[string]any{"absolute": map[string]any{"maxTotalInstances": 20, "totalInstancesUsed": 17, "maxTotalCores": -1, "maxTotalRAMSize": 40960, "totalRAMUsed": 4096}}})
	case p == "/compute/flavors/detail":
		_ = enc.Encode(map[string]any{"flavors": []any{map[string]any{"id": "f1", "name": "b3-8", "vcpus": 2, "ram": 8192, "disk": 50}, map[string]any{"id": "f2", "name": "b3-16", "vcpus": 4, "ram": 16384, "disk": 100}, map[string]any{"id": "f3", "name": "win-b3-8", "vcpus": 2, "ram": 8192, "disk": 50}}})
	case p == "/image/v2/images" && r.URL.Query().Get("visibility") == "private":
		_ = enc.Encode(map[string]any{"images": all("snapshot")})
	case p == "/image/v2/images":
		_ = enc.Encode(map[string]any{"images": []any{map[string]any{"id": "i1", "name": "Ubuntu 24.04", "status": "active"}, map[string]any{"id": "i2", "name": "Windows Server 2022", "status": "active"}}})
	case r.Method == "GET" && p == "/network/v2.0/networks":
		_ = enc.Encode(map[string]any{"networks": append(all("network"), map[string]any{"id": "ext", "name": "Ext-Net", "router:external": true})})
	case r.Method == "POST" && p == "/network/v2.0/networks":
		add("network", "network")
	case p == "/network/v2.0/subnets", p == "/network/v2.0/security-group-rules":
		w.WriteHeader(201)
		_, _ = w.Write([]byte("{}"))
	case p == "/network/v2.0/floatingips":
		_ = enc.Encode(map[string]any{"floatingips": []any{}})
	case r.Method == "GET" && p == "/network/v2.0/security-groups":
		_ = enc.Encode(map[string]any{"security_groups": append(all("group"), map[string]any{"id": "def", "name": "default"})})
	case r.Method == "POST" && p == "/network/v2.0/security-groups":
		add("group", "security_group")
	case r.Method == "GET" && p == "/compute/os-keypairs":
		list := []any{}
		for _, k := range all("key") {
			list = append(list, map[string]any{"keypair": k})
		}
		_ = enc.Encode(map[string]any{"keypairs": list})
	case r.Method == "POST" && p == "/compute/os-keypairs":
		add("key", "keypair")
	case r.Method == "GET" && p == "/volumev3/volumes/detail":
		_ = enc.Encode(map[string]any{"volumes": all("volume")})
	case r.Method == "POST" && p == "/volumev3/volumes":
		add("volume", "volume")
	case r.Method == "GET" && strings.HasPrefix(p, "/volumev3/volumes/"):
		_ = enc.Encode(map[string]any{"volume": o.things["volume/"+strings.TrimPrefix(p, "/volumev3/volumes/")]})
	case r.Method == "DELETE" && !strings.HasPrefix(p, "/compute/servers/"):
		_, id, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
		id = id[strings.LastIndex(id, "/")+1:]
		for k := range o.things {
			if strings.HasSuffix(k, "/"+id) {
				delete(o.things, k)
				w.WriteHeader(204)
				return
			}
		}
		w.WriteHeader(404)
	case p == "/compute/servers/detail":
		list := []any{}
		for _, s := range o.servers {
			list = append(list, s)
		}
		_ = enc.Encode(map[string]any{"servers": list})
	case r.Method == "POST" && p == "/compute/servers":
		s, _ := in["server"].(map[string]any)
		f.next++
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", f.next)
		o.servers[id] = map[string]any{"id": id, "name": s["name"], "status": "ACTIVE", "created": f.time().UTC().Format(time.RFC3339), "metadata": s["metadata"], "sent": s,
			"flavor": map[string]any{"id": s["flavorRef"]}, "image": map[string]any{"id": s["imageRef"]}, "addresses": map[string]any{"Ext-Net": []any{map[string]any{"addr": "198.51.100.7", "version": 4}}}}
		w.WriteHeader(202)
		_ = enc.Encode(map[string]any{"server": map[string]any{"id": id, "adminPass": "root-password-never-kept"}})
	case strings.HasPrefix(p, "/compute/servers/"):
		id, rest, _ := strings.Cut(strings.TrimPrefix(p, "/compute/servers/"), "/")
		s := o.servers[id]
		if s == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"itemNotFound":{"message":"Instance could not be found.","code":404}}`))
			return
		}
		switch {
		case r.Method == "GET":
			_ = enc.Encode(map[string]any{"server": s})
		case r.Method == "DELETE":
			delete(o.servers, id)
			w.WriteHeader(204)
		case rest == "action":
			for verb, v := range in {
				o.actions = append(o.actions, verb)
				arg, _ := v.(map[string]any)
				switch verb {
				case "os-stop":
					s["status"] = "SHUTOFF"
				case "os-start", "unrescue":
					s["status"] = "ACTIVE"
				case "rescue":
					s["status"] = "RESCUE"
				case "resize":
					s["status"], s["flavor"] = "VERIFY_RESIZE", map[string]any{"id": arg["flavorRef"]}
				case "confirmResize":
					s["status"] = "SHUTOFF"
				case "createImage":
					f.next++
					x := map[string]any{"id": fmt.Sprintf("img-%d", f.next), "name": arg["name"], "status": "active", "size": 3 << 30, "instance_uuid": id, "created_at": f.time().UTC().Format(time.RFC3339)}
					if meta, ok := arg["metadata"].(map[string]any); ok {
						for k, v := range meta {
							x[k] = v
						}
					}
					o.things["snapshot/"+str(x, "id")] = x
				}
			}
			w.WriteHeader(202)
		}
	default:
		w.WriteHeader(404)
	}
}
