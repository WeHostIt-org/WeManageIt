package cloud

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCloud is a fake Hetzner Cloud and DigitalOcean API, answering like
// the recorded fixtures in testdata. Nothing in these tests reaches a real
// provider: newFake points the fixed endpoints at it for one test only.
type fakeCloud struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex
	// servers per provider, by ID.
	servers map[string]map[int64]*fakeServer
	next    int64
	// calls records every request as "METHOD /path?query"; bodies the
	// request bodies, for checking what was sent.
	calls  []string
	bodies []string
	auth   []string
	// createMode makes the next creates misbehave: "drop" creates the
	// server and then answers 504 (the answer is lost), "fail" answers 503
	// without creating, "refuse" answers 422.
	createMode string
	// deleteMode "fail" answers deletes 503 without deleting (the answer
	// is uncertain to Core).
	deleteMode string
	// failAll answers every request 500 with errorText.
	failAll   bool
	errorText string
	// clock dates the servers the fake creates (the module's clock).
	clock func() time.Time
	// hook, when set, sees every request before it is answered.
	hook func(method, path string)
	// actionMode makes power and resize actions misbehave: "drop" makes the
	// change and answers 504 (the answer is lost), "fail" answers 503
	// without changing anything, "ignore" accepts and changes nothing (a
	// system that ignores the shutdown).
	actionMode string
	// things are the accounts' other resources; thingMode "refuse" and
	// "drop" make the next creates of them misbehave as createMode does.
	things    map[string][]*fakeThing
	thingMode string
	// slowSnapshots leaves new snapshots unfinished.
	slowSnapshots bool
	// bill are the lines of DigitalOcean's invoice of November 2026.
	bill []map[string]any
	ovh  *ovhFake
}

// action makes a power or resize action on a server, as the providers do:
// a resize of a running server is refused. It answers false when it has
// already written the answer.
func (f *fakeCloud) action(w http.ResponseWriter, provider string, s *fakeServer, kind, typ string, in map[string]any, refused func(code int, id, msg string)) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch f.actionMode {
	case "fail":
		refused(503, "unavailable", "try again")
		return false
	case "ignore":
		return true
	}
	switch kind {
	case "stop":
		s.Status = "off"
	case "start":
		s.Status = "running"
	case "resize":
		if s.Status != "off" {
			refused(422, "server_not_stopped", "server must be stopped")
			return false
		}
		s.Type = typ
	default:
		if !f.extra(provider, s, kind, in) {
			refused(422, "invalid_input", "unknown action")
			return false
		}
	}
	if f.actionMode == "drop" {
		w.WriteHeader(504)
		return false
	}
	return true
}

func (f *fakeCloud) time() time.Time {
	if f.clock != nil {
		return f.clock()
	}
	return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
}

func createdOf(s *fakeServer) string {
	if s.Created.IsZero() {
		return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Format(time.RFC3339)
	}
	return s.Created.UTC().Format(time.RFC3339)
}

type fakeServer struct {
	ID        int64
	Name      string
	Type      string
	Location  string
	Image     string
	Labels    map[string]string
	Protected bool
	Volumes   int
	UserData  string
	Status    string
	// Created is when the provider says it created the server.
	Created time.Time
	// Boots and Rebuilt count restarts and rebuilds; Rescued says it runs
	// the rescue system.
	Boots, Rebuilt      int
	RescueNext, Rescued bool
}

func newFake(t *testing.T) *fakeCloud {
	t.Helper()
	f := &fakeCloud{t: t, servers: map[string]map[int64]*fakeServer{Hetzner: {}, DigitalOcean: {}}, next: 1000}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	before := map[string]string{}
	for k, v := range endpoints {
		before[k] = v
	}
	endpoints[Hetzner] = f.srv.URL + "/hetzner/v1"
	endpoints[DigitalOcean] = f.srv.URL + "/do/v2"
	endpoints[OVH] = f.srv.URL + "/ovh/v3"
	f.ovh = &ovhFake{servers: map[string]map[string]any{}, things: map[string]map[string]any{}}
	prices, poll := ovhPrices, pollEvery
	ovhPrices, pollEvery = f.srv.URL+"/ovh/prices", time.Millisecond
	t.Cleanup(func() { ovhPrices, pollEvery = prices, poll })
	t.Cleanup(func() {
		for k, v := range before {
			endpoints[k] = v
		}
	})
	return f
}

// add puts a server in an account, as if created outside WeManageIt.
func (f *fakeCloud) add(provider, name string, labels map[string]string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	if labels == nil {
		labels = map[string]string{}
	}
	f.servers[provider][f.next] = &fakeServer{ID: f.next, Name: name, Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04", Labels: labels, Status: "running", Created: f.time()}
	if provider == DigitalOcean {
		f.servers[provider][f.next].Type, f.servers[provider][f.next].Location = "s-1vcpu-1gb", "fra1"
	}
	return f.next
}

func (f *fakeCloud) get(provider string, id int64) *fakeServer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.servers[provider][id]
}

func (f *fakeCloud) remove(provider string, id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.servers[provider], id)
}

func (f *fakeCloud) count(provider string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.servers[provider])
}

func (f *fakeCloud) callCount(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fakeCloud) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	f.bodies = append(f.bodies, string(body))
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	failAll, text, deleteMode, hook := f.failAll, f.errorText, f.deleteMode, f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(r.Method, r.URL.Path)
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "DELETE" && deleteMode == "fail" {
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"error":{"code":"unavailable","message":"try again"}}`))
		return
	}
	if failAll {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"error":{"code":"server_error","message":` + strconv.Quote(text) + `}}`))
		return
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/hetzner/v1/"):
		f.hetzner(w, r, strings.TrimPrefix(r.URL.Path, "/hetzner/v1"), body)
	case strings.HasPrefix(r.URL.Path, "/do/v2/"):
		f.digitalocean(w, r, strings.TrimPrefix(r.URL.Path, "/do/v2"), body)
	case strings.HasPrefix(r.URL.Path, "/ovh/"):
		f.openstack(w, r, strings.TrimPrefix(r.URL.Path, "/ovh"), body)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeCloud) create(provider string, w http.ResponseWriter, s *fakeServer) bool {
	f.mu.Lock()
	mode := f.createMode
	f.mu.Unlock()
	switch mode {
	case "fail":
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"error":{"code":"unavailable","message":"try again"}}`))
		return false
	case "echo":
		// Refused, repeating the request (user data included) in its answer.
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_input","message":` + strconv.Quote("invalid user_data: "+s.UserData) + `}}`))
		return false
	case "refuse":
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_input","message":"invalid server type"}}`))
		return false
	}
	f.mu.Lock()
	f.next++
	s.ID, s.Status, s.Created = f.next, "initializing", f.time()
	f.servers[provider][s.ID] = s
	f.mu.Unlock()
	if mode == "drop" {
		// Created, but the answer never arrives.
		w.WriteHeader(504)
		return false
	}
	return true
}

func (f *fakeCloud) hetzner(w http.ResponseWriter, r *http.Request, path string, body []byte) {
	if f.hetznerMore(w, r, path, body) {
		return
	}
	enc := json.NewEncoder(w)
	switch {
	case r.Method == "GET" && path == "/server_types":
		_, _ = w.Write(fixture(f.t, "hetzner_server_types.json"))
	case r.Method == "GET" && path == "/locations":
		_, _ = w.Write(fixture(f.t, "hetzner_locations.json"))
	case r.Method == "GET" && path == "/images":
		_, _ = w.Write(fixture(f.t, "hetzner_images.json"))
	case r.Method == "GET" && path == "/servers":
		sel := r.URL.Query().Get("label_selector")
		k, v, _ := strings.Cut(sel, "=")
		list := []any{}
		f.mu.Lock()
		for _, s := range f.servers[Hetzner] {
			if sel == "" || s.Labels[k] == v {
				list = append(list, hzJSON(s))
			}
		}
		f.mu.Unlock()
		_ = enc.Encode(map[string]any{"servers": list, "meta": map[string]any{"pagination": map[string]any{"page": 1, "next_page": nil}}})
	case r.Method == "GET" && strings.HasPrefix(path, "/servers/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/servers/"), 10, 64)
		s := f.get(Hetzner, id)
		if s == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"server not found"}}`))
			return
		}
		_ = enc.Encode(map[string]any{"server": hzJSON(s)})
	case r.Method == "POST" && path == "/servers":
		var in struct {
			Name       string            `json:"name"`
			ServerType string            `json:"server_type"`
			Location   string            `json:"location"`
			Image      string            `json:"image"`
			Labels     map[string]string `json:"labels"`
			UserData   string            `json:"user_data"`
		}
		_ = json.Unmarshal(body, &in)
		f.mu.Lock()
		for _, s := range f.servers[Hetzner] {
			if s.Name == in.Name {
				f.mu.Unlock()
				w.WriteHeader(409)
				_, _ = w.Write([]byte(`{"error":{"code":"uniqueness_error","message":"server name is already used"}}`))
				return
			}
		}
		f.mu.Unlock()
		s := &fakeServer{Name: in.Name, Type: in.ServerType, Location: in.Location, Image: in.Image, Labels: in.Labels, UserData: in.UserData}
		if !f.create(Hetzner, w, s) {
			return
		}
		w.WriteHeader(201)
		_ = enc.Encode(map[string]any{"server": hzJSON(s), "action": map[string]any{"id": 1, "status": "running"}})
	case r.Method == "POST" && strings.HasPrefix(path, "/servers/") && strings.Contains(path, "/actions/"):
		idText, verb, _ := strings.Cut(strings.TrimPrefix(path, "/servers/"), "/actions/")
		id, _ := strconv.ParseInt(idText, 10, 64)
		s := f.get(Hetzner, id)
		refused := func(code int, id, msg string) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":{"code":"` + id + `","message":"` + msg + `"}}`))
		}
		if s == nil {
			refused(404, "not_found", "server not found")
			return
		}
		var in struct {
			ServerType  string `json:"server_type"`
			UpgradeDisk *bool  `json:"upgrade_disk"`
		}
		_ = json.Unmarshal(body, &in)
		kind := firstNonEmpty(map[string]string{"shutdown": "stop", "poweron": "start", "change_type": "resize"}[verb], verb)
		var rest map[string]any
		_ = json.Unmarshal(body, &rest)
		if kind == "resize" && (in.UpgradeDisk == nil || *in.UpgradeDisk) {
			refused(422, "invalid_input", "upgrade_disk must be given")
			return
		}
		if !f.action(w, Hetzner, s, kind, in.ServerType, rest, refused) {
			return
		}
		w.WriteHeader(201)
		_ = enc.Encode(map[string]any{"action": map[string]any{"id": 3, "command": verb, "status": "running"}})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/servers/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/servers/"), 10, 64)
		s := f.get(Hetzner, id)
		if s == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"server not found"}}`))
			return
		}
		if s.Protected {
			w.WriteHeader(423)
			_, _ = w.Write([]byte(`{"error":{"code":"protected","message":"server is delete protected"}}`))
			return
		}
		f.remove(Hetzner, id)
		_ = enc.Encode(map[string]any{"action": map[string]any{"id": 2, "command": "delete_server", "status": "running"}})
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no route"}}`))
	}
}

func hzJSON(s *fakeServer) map[string]any {
	return map[string]any{"id": s.ID, "name": s.Name, "status": s.Status, "created": createdOf(s),
		"server_type": map[string]any{"name": s.Type, "cores": 2, "memory": 4.0, "disk": 40},
		"location":    map[string]any{"name": s.Location}, "rescue_enabled": s.RescueNext,
		"image":      map[string]any{"name": s.Image, "description": "Ubuntu 24.04"},
		"public_net": map[string]any{"ipv4": map[string]any{"ip": "203.0.113." + strconv.FormatInt(s.ID%250, 10)}, "ipv6": map[string]any{"ip": "2001:db8::/64"}},
		"labels":     s.Labels, "protection": map[string]any{"delete": s.Protected, "rebuild": s.Protected}, "volumes": make([]int64, s.Volumes)}
}

func (f *fakeCloud) digitalocean(w http.ResponseWriter, r *http.Request, path string, body []byte) {
	if f.doMore(w, r, path, body) {
		return
	}
	enc := json.NewEncoder(w)
	switch {
	case r.Method == "GET" && path == "/sizes":
		_, _ = w.Write(fixture(f.t, "do_sizes.json"))
	case r.Method == "GET" && path == "/regions":
		_, _ = w.Write(fixture(f.t, "do_regions.json"))
	case r.Method == "GET" && path == "/images":
		_, _ = w.Write(fixture(f.t, "do_images.json"))
	case r.Method == "GET" && path == "/droplets":
		tag := r.URL.Query().Get("tag_name")
		list := []any{}
		f.mu.Lock()
		for _, s := range f.servers[DigitalOcean] {
			if tag == "" || hasTag(s, tag) {
				list = append(list, doJSON(s))
			}
		}
		f.mu.Unlock()
		_ = enc.Encode(map[string]any{"droplets": list, "links": map[string]any{}, "meta": map[string]any{"total": len(list)}})
	case r.Method == "GET" && strings.HasPrefix(path, "/droplets/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/droplets/"), 10, 64)
		s := f.get(DigitalOcean, id)
		if s == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"id":"not_found","message":"The resource you were accessing could not be found."}`))
			return
		}
		_ = enc.Encode(map[string]any{"droplet": doJSON(s)})
	case r.Method == "POST" && path == "/droplets":
		var in struct {
			Name     string   `json:"name"`
			Region   string   `json:"region"`
			Size     string   `json:"size"`
			Image    string   `json:"image"`
			Tags     []string `json:"tags"`
			UserData string   `json:"user_data"`
		}
		_ = json.Unmarshal(body, &in)
		labels := map[string]string{}
		for _, t := range in.Tags {
			k, v, _ := strings.Cut(t, ":")
			labels[k] = v
		}
		s := &fakeServer{Name: in.Name, Type: in.Size, Location: in.Region, Image: in.Image, Labels: labels, UserData: in.UserData}
		if !f.create(DigitalOcean, w, s) {
			return
		}
		w.WriteHeader(202)
		_ = enc.Encode(map[string]any{"droplet": doJSON(s)})
	case r.Method == "POST" && strings.HasPrefix(path, "/droplets/") && strings.HasSuffix(path, "/actions"):
		id, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(path, "/droplets/"), "/actions"), 10, 64)
		s := f.get(DigitalOcean, id)
		refused := func(code int, id, msg string) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"id":"` + id + `","message":"` + msg + `"}`))
		}
		if s == nil {
			refused(404, "not_found", "The resource you were accessing could not be found.")
			return
		}
		var in struct {
			Type string `json:"type"`
			Size string `json:"size"`
			Disk *bool  `json:"disk"`
		}
		_ = json.Unmarshal(body, &in)
		kind := firstNonEmpty(map[string]string{"shutdown": "stop", "power_on": "start"}[in.Type], in.Type)
		var rest map[string]any
		_ = json.Unmarshal(body, &rest)
		if kind == "resize" && (in.Disk == nil || *in.Disk) {
			refused(422, "unprocessable_entity", "disk must be false")
			return
		}
		if !f.action(w, DigitalOcean, s, kind, in.Size, rest, refused) {
			return
		}
		w.WriteHeader(201)
		_ = enc.Encode(map[string]any{"action": map[string]any{"id": 4, "type": in.Type, "status": "in-progress"}})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/droplets/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/droplets/"), 10, 64)
		if f.get(DigitalOcean, id) == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"id":"not_found","message":"The resource you were accessing could not be found."}`))
			return
		}
		f.remove(DigitalOcean, id)
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"id":"not_found","message":"no route"}`))
	}
}

func hasTag(s *fakeServer, tag string) bool {
	k, v, _ := strings.Cut(tag, ":")
	x, ok := s.Labels[k]
	return ok && x == v
}

func doJSON(s *fakeServer) map[string]any {
	tags := []string{}
	for k, v := range s.Labels {
		tags = append(tags, k+":"+v)
	}
	status := s.Status
	if status == "initializing" {
		status = "new"
	} else if status == "running" {
		status = "active"
	}
	vols := []string{}
	for i := 0; i < s.Volumes; i++ {
		vols = append(vols, "vol-"+strconv.Itoa(i))
	}
	return map[string]any{"id": s.ID, "name": s.Name, "status": status, "vcpus": 1, "memory": 1024, "disk": 25, "size_slug": s.Type,
		"created_at": createdOf(s), "tags": tags, "volume_ids": vols,
		"region": map[string]any{"slug": s.Location}, "image": map[string]any{"slug": s.Image, "name": "24.04 (LTS) x64"},
		"size":     map[string]any{"price_monthly": 6.0},
		"networks": map[string]any{"v4": []any{map[string]any{"ip_address": "198.51.100." + strconv.FormatInt(s.ID%250, 10), "type": "public"}, map[string]any{"ip_address": "10.10.0.5", "type": "private"}}, "v6": []any{}}}
}
