package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// fakeCore keeps objects as Core does: versions that must match, defaults
// it adds, secrets it never returns, and numeric tenant IDs.
type fakeCore struct {
	t       *testing.T
	mu      sync.Mutex
	next    int
	objects map[string]dict // by collection path + "/" + id
	secrets map[string]string
	modes   map[string]any
}

func newFakeCore(t *testing.T) (*fakeCore, string) {
	f := &fakeCore{t: t, objects: map[string]dict{}, secrets: map[string]string{}, modes: map[string]any{}}
	f.objects["/api/plugins/example"] = dict{"id": "example", "revision": 4.0}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *fakeCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("Authorization") != "Bearer test-key" || r.Method != "GET" && r.Header.Get("X-WMI-Request") != "1" {
		reply(401, dict{"error": "Sign in"})
		return
	}
	var in dict
	_ = json.NewDecoder(r.Body).Decode(&in)
	p := r.URL.Path
	if p == "/api/sections/policies" {
		if r.Method == "PUT" {
			for k, v := range in["modes"].(map[string]any) {
				if delete(f.modes, k); v != "choice" {
					f.modes[k] = v
				}
			}
		}
		list := []any{}
		for k, v := range f.modes {
			list = append(list, dict{"scope": "instance", "scopeId": "", "section": k, "mode": v})
		}
		reply(200, dict{"policies": list})
		return
	}
	if p == "/api/iam/principals" {
		if r.URL.Query().Get("name") != "olive" {
			reply(404, dict{"error": "Nothing has that name"})
			return
		}
		reply(200, dict{"id": "u-olive", "name": "olive", "kind": "person", "principal": "user:u-olive"})
		return
	}
	if f.links(p, r.Method, in, reply) {
		return
	}
	collection := map[string]bool{"/api/agent-keys": true, "/api/flows": true, "/api/observe/rules": true, "/api/alerters": true,
		"/api/uptime/monitors": true, "/api/uptime/pages": true, "/api/tenants": true, "/api/shared-values": true, "/api/iam/groups": true, "/api/iam/permissions": true, "/api/iam/roles": true}[p]
	idKey := map[string]string{"/api/observe/rules": "uid", "/api/shared-values": "name"}
	switch {
	case collection && r.Method == "GET":
		list := []any{}
		for at, o := range f.objects {
			if strings.HasPrefix(at, p+"/") && strings.Count(at, "/") == strings.Count(p, "/")+1 {
				list = append(list, f.shown(at, o))
			}
		}
		reply(200, list)
	case collection && r.Method == "POST":
		f.next++
		id := "id-" + strconv.Itoa(f.next)
		o := dict{"version": 1.0}
		var made any = o
		key := "id"
		if idKey[p] != "" {
			key = idKey[p]
		}
		o[key] = id
		if p == "/api/tenants" {
			id = strconv.Itoa(f.next + 10)
			o["id"] = f.next + 10
			made = dict{"tenant": o, "invitation": nil}
			f.objects[p+"/"+id+"/quota"] = dict{"version": 0.0, "planId": nil, "overrides": dict{}}
		}
		if p == "/api/agent-keys" {
			delete(o, "version")
			made = dict{"id": id, "key": "wmi-agent-" + id}
		}
		at := p + "/" + id
		f.save(at, o, in)
		f.objects[at] = o
		reply(201, made)
	case strings.HasSuffix(p, "/connection") && r.Method == "PUT":
		o := f.objects[strings.TrimSuffix(p, "/connection")]
		if in["revision"] != o["revision"] {
			reply(409, dict{"error": "The plugin changed"})
			return
		}
		o["revision"] = o["revision"].(float64) + 1
		f.secrets[p] = encoded(in["values"])
		reply(200, dict{"revision": o["revision"]})
	default:
		o := f.objects[p]
		if o == nil && strings.HasPrefix(p, "/api/shared-values/") && r.Method == "PUT" && in["version"] == 0.0 {
			o = dict{"name": strings.TrimPrefix(p, "/api/shared-values/"), "version": 0.0}
			f.objects[p] = o
		}
		if o == nil {
			reply(404, dict{"error": "Not found"})
			return
		}
		switch r.Method {
		case "GET":
			reply(200, f.shown(p, o))
		case "PUT":
			if in["version"] != o["version"] {
				reply(409, dict{"error": "Someone else changed it"})
				return
			}
			o["version"] = o["version"].(float64) + 1
			f.save(p, o, in)
			reply(200, f.shown(p, o))
		case "DELETE":
			if strings.HasPrefix(p, "/api/flows/") || strings.HasPrefix(p, "/api/shared-values/") {
				if in["version"] != o["version"] {
					reply(409, dict{"error": "Someone else changed it"})
					return
				}
			}
			if strings.HasPrefix(p, "/api/agent-keys/") {
				o["revoked"] = true
			} else {
				delete(f.objects, p)
			}
			reply(200, dict{"ok": true})
		}
	}
}

// links serves a group's members and a role template's assignments, which
// have no ID of their own.
func (f *fakeCore) links(p, method string, in dict, reply func(int, any)) bool {
	parts := strings.Split(p, "/")
	if len(parts) < 6 || parts[2] != "iam" || parts[5] != "members" && parts[5] != "assignments" {
		return false
	}
	owner, field, match := f.objects[strings.Join(parts[:5], "/")], parts[5], "principal"
	if owner == nil {
		reply(404, dict{"error": "Not found"})
		return true
	}
	if field == "members" {
		match = "userId"
	}
	list, _ := owner[field].([]any)
	who := ""
	if len(parts) == 7 {
		who = parts[6]
	} else if method == "POST" {
		who, _ = in["principal"].(string)
	}
	rest := []any{}
	for _, x := range list {
		if x.(dict)[match] != who {
			rest = append(rest, x)
		}
	}
	switch method {
	case "GET":
		reply(200, list)
		return true
	case "DELETE":
		if len(rest) == len(list) {
			reply(404, dict{"error": "Not found"})
			return true
		}
	default:
		rest = append(rest, dict{match: who})
	}
	owner[field] = rest
	reply(200, dict{"ok": true})
	return true
}

// save replaces an object's settings and takes its secrets out.
func (f *fakeCore) save(at string, o, in dict) {
	for k := range o {
		if k != "id" && k != "uid" && k != "name" && k != "version" && k != "revoked" {
			delete(o, k)
		}
	}
	for k, v := range in {
		if k != "version" && k != "days" {
			o[k] = v
		}
	}
	if ids, ok := o["managers"].([]any); ok {
		people := []any{}
		for _, id := range ids {
			people = append(people, dict{"id": id, "username": "someone"})
		}
		o["managers"] = people
	}
	if d, ok := o["destination"]; ok {
		f.secrets[at] = encoded(d)
		o["destination"] = dict{"url": "https://hooks.example.com/…"}
	}
	if s, ok := o["spec"].(map[string]any); ok {
		if h, ok := s["headers"]; ok {
			f.secrets[at] = encoded(h)
			delete(s, "headers")
			o["secrets"] = []any{"headers"}
		}
		s["method"] = "GET"
	}
	if g, ok := o["group"].(map[string]any); ok {
		g["folderId"] = "general"
		// Core writes durations its own way.
		if o["for"] == "300s" {
			o["for"] = "5m"
		}
	}
	if strings.HasPrefix(at, "/api/shared-values/") && o["secret"] == true {
		f.secrets[at] = o["value"].(string)
		delete(o, "value")
	}
	if strings.HasPrefix(at, "/api/uptime/pages/") && o["name"] == nil {
		o["name"], o["theme"] = o["title"], "auto"
	}
	if strings.HasPrefix(at, "/api/flows/") && o["workspaceId"] == nil {
		o["workspaceId"] = "w-default"
	}
	if strings.HasPrefix(at, "/api/observe/rules/") && o["condition"] == nil {
		o["condition"] = "A"
	}
	if strings.HasPrefix(at, "/api/uptime/monitors/") && o["vantage"] == nil {
		o["vantage"] = dict{"where": "core"}
	}
}

func (f *fakeCore) shown(_ string, o dict) dict { return o }

func (f *fakeCore) find(path, key, value string) (string, dict) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for at, o := range f.objects {
		if strings.HasPrefix(at, path+"/") && o[key] == value {
			return at, o
		}
	}
	return "", nil
}

// Every resource of the table is created, read back, planned without
// changes, changed in place, imported and deleted.
func TestEveryResource(t *testing.T) {
	covered := map[string]bool{"wemanageit_tenant_quota": true, "wemanageit_group_member": true, "wemanageit_role_assignment": true}
	for _, x := range examples() {
		covered[x.kind] = true
		t.Run(x.kind, func(t *testing.T) {
			_, url := newFakeCore(t)
			newHarness(t, url, "test-key").live(x)
		})
	}
	for _, d := range definitions() {
		if !covered["wemanageit_"+d.Name] {
			t.Errorf("no test covers %s", d.Name)
		}
	}
	t.Run("quota", func(t *testing.T) {
		f, url := newFakeCore(t)
		h := newHarness(t, url, "test-key")
		tenant := h.apply("wemanageit_tenant", h.none("wemanageit_tenant"), dict{"slug": "acme", "name": "Acme"})
		id := tenant.text("id")
		h.live(example{kind: "wemanageit_tenant_quota",
			first:  dict{"tenant_id": id, "plan_id": 3, "overrides": encoded(dict{"servers": dict{"hard": 3}})},
			second: dict{"tenant_id": id, "overrides": encoded(dict{"servers": dict{"hard": 5}})}})
		// Destroying a quota resets it; destroying a tenant leaves it.
		if q := f.objects["/api/tenants/"+id+"/quota"]; q["overrides"] != nil || q["planId"] != nil {
			t.Fatalf("quota after destroy: %v", q)
		}
		h.destroy("wemanageit_tenant", tenant)
		if f.objects["/api/tenants/"+id] == nil {
			t.Fatal("destroying the resource deleted the tenant")
		}
	})
}

// A membership and an assignment join two objects: their IDs name both.
func TestLinks(t *testing.T) {
	f, url := newFakeCore(t)
	h := newHarness(t, url, "test-key")
	olive, problem := h.account("olive")
	if got := olive["principal"]; problem != "" || !got.Equal(tftypes.NewValue(tftypes.String, "user:u-olive")) {
		t.Fatalf("account: %v %s", got, problem)
	}
	if _, problem := h.account("nobody"); !strings.Contains(problem, "Nothing has that name") {
		t.Fatalf("an unknown account: %q", problem)
	}
	group := h.apply("wemanageit_group", h.none("wemanageit_group"), dict{"name": "Web", "managers": []string{"u-olive"}}).text("id")
	role := h.apply("wemanageit_role_template", h.none("wemanageit_role_template"), dict{"name": "Reader"}).text("id")
	h.links(group, role, "u-olive")
	if got := f.objects["/api/iam/groups/"+group]["members"]; len(got.([]any)) != 0 {
		t.Fatalf("members after destroy: %v", got)
	}
}

// Write-only values reach Core on creation and on every change, and the
// state never.
func TestSecrets(t *testing.T) {
	f, url := newFakeCore(t)
	h := newHarness(t, url, "test-key")
	config := dict{"name": "a", "kind": "webhook", "destination_wo": encoded(dict{"url": "https://hooks.example.com/" + secretText})}
	st := h.apply("wemanageit_alerter", h.none("wemanageit_alerter"), config)
	at, _ := f.find("/api/alerters", "name", "a")
	if !strings.Contains(f.secrets[at], secretText) || strings.Contains(st.value.String(), secretText) {
		t.Fatalf("sent %q, state %s", f.secrets[at], st.value)
	}
	// A new value alone is not a change Terraform can see; its version is.
	config["destination_wo"] = encoded(dict{"url": "https://hooks.example.com/" + secretText + "/new"})
	if next, _ := h.plan("wemanageit_alerter", st, config); !next.value.Equal(st.value) {
		t.Fatal("a write-only value showed in the plan")
	}
	config["destination_wo_version"] = 2
	h.apply("wemanageit_alerter", st, config)
	if !strings.Contains(f.secrets[at], "/new") {
		t.Fatalf("the new value was not sent: %q", f.secrets[at])
	}
	// The onboarding key is the one secret that is returned, once.
	key := h.apply("wemanageit_agent_key", h.none("wemanageit_agent_key"), dict{"name": "k", "days": 1})
	if !strings.HasPrefix(key.text("key"), "wmi-agent-") {
		t.Fatalf("key %q", key.text("key"))
	}
	if _, replace := h.plan("wemanageit_agent_key", key, dict{"name": "k", "days": 1, "max_uses": 5}); len(replace) != 1 || replace[0] != "max_uses" {
		t.Fatalf("replaces for %v", replace)
	}
	// Invalid JSON is refused without repeating it.
	s := h.schemas["wemanageit_alerter"]
	v, err := h.server.ValidateResourceConfig(t.Context(), validation(h, s, dict{"name": "a", "kind": "webhook", "destination_wo": secretText}))
	if err != nil {
		t.Fatal(err)
	}
	if p := problems(v.Diagnostics); p == "" || strings.Contains(p, secretText) {
		t.Fatalf("invalid JSON: %q", p)
	}
}

// Changes and deletions outside Terraform show up, and a change made
// meanwhile is never overwritten.
func TestOutsideChanges(t *testing.T) {
	f, url := newFakeCore(t)
	h := newHarness(t, url, "test-key")
	const kind = "wemanageit_monitor"
	config := dict{"name": "m", "type": "http", "spec": encoded(dict{"url": "https://shop.example.com"})}
	st := h.apply(kind, h.none(kind), config)
	at, o := f.find("/api/uptime/monitors", "name", "m")

	f.mu.Lock()
	o["version"], o["intervalSeconds"] = 2.0, 30.0
	f.mu.Unlock()
	changed := dict{"name": "m", "type": "http", "spec": config["spec"], "description": "New"}
	if _, problem := h.tryApply(kind, st, changed); !strings.Contains(problem, "409") {
		t.Fatalf("a stale state overwrote a change: %q", problem)
	}
	drifted := h.read(kind, st)
	if v := attributes(drifted.value)["interval_seconds"]; !v.Equal(typed(tftypes.Number, 30)) {
		t.Fatalf("drift not seen: %s", v)
	}
	st = h.apply(kind, drifted, changed)
	if o["intervalSeconds"] != 60.0 {
		t.Fatalf("drift not put right: %v", o["intervalSeconds"])
	}

	f.mu.Lock()
	delete(f.objects, at)
	f.mu.Unlock()
	if gone := h.read(kind, st); !gone.value.IsNull() {
		t.Fatal("a deleted monitor stayed in the state")
	}

	// A variable that exists is imported, not taken over.
	v := dict{"name": "REGION", "value": "a"}
	h.apply("wemanageit_shared_variable", h.none("wemanageit_shared_variable"), v)
	if _, problem := h.tryApply("wemanageit_shared_variable", h.none("wemanageit_shared_variable"), v); !strings.Contains(problem, "exists already") {
		t.Fatalf("took over an existing variable: %q", problem)
	}
}

func TestCovers(t *testing.T) {
	read := func(s string) (v any) {
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, x := range []struct {
		wanted, got string
		want        bool
	}{
		{`{"a":1}`, `{"a":1,"b":2}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{`{"a":false,"b":""}`, `{}`, true},
		{`{"a":true}`, `{}`, false},
		{`[{"a":1}]`, `[{"a":1,"id":"x"}]`, true},
		{`[1]`, `[1,2]`, false},
		{`[]`, `null`, true},
		{`{"a":{"b":[1]}}`, `{"a":{"b":[2]}}`, false},
	} {
		if got := covers(read(x.wanted), read(x.got)); got != x.want {
			t.Errorf("covers(%s, %s) = %v", x.wanted, x.got, got)
		}
	}
	if got := encoded(without(read(`{"url":"u","auth":{"user":"a","password":"p"}}`), []any{"auth.password"})); got != `{"auth":{"user":"a"},"url":"u"}` {
		t.Errorf("without: %s", got)
	}
}
