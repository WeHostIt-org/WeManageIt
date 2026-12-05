package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// fakeNetworks is a Docker engine that keeps networks in memory.
type fakeNetworks struct {
	mu       sync.Mutex
	networks map[string]map[string]any
	requests []string
}

func (f *fakeNetworks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, r.Method+" "+path+" "+string(body))
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"message":%q}`, message)
	}
	find := func(ref string) map[string]any {
		for id, n := range f.networks {
			if id == ref || n["Name"] == ref {
				return n
			}
		}
		return nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case path == "/networks" && r.Method == "GET":
		list := []map[string]any{}
		for _, n := range f.networks {
			list = append(list, map[string]any{"Id": n["Id"], "Name": n["Name"], "Driver": n["Driver"]})
		}
		json.NewEncoder(w).Encode(list)
	case path == "/networks/create":
		var in map[string]any
		json.Unmarshal(body, &in)
		if find(in["Name"].(string)) != nil {
			fail(409, "network with name "+in["Name"].(string)+" already exists")
			return
		}
		id := fmt.Sprintf("%064d", len(f.networks)+1)
		ipam := in["IPAM"].(map[string]any)
		f.networks[id] = map[string]any{"Id": id, "Name": in["Name"], "Driver": in["Driver"], "Scope": "local", "Internal": in["Internal"], "Attachable": in["Attachable"],
			"EnableIPv6": in["EnableIPv6"], "Options": in["Options"], "Labels": in["Labels"], "IPAM": map[string]any{"Config": ipam["Config"]}, "Containers": map[string]any{}}
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q,"Warning":""}`, id)
	case path == "/networks/prune":
		removed := []string{}
		for id, n := range f.networks {
			if len(n["Containers"].(map[string]any)) == 0 && n["Name"] != "bridge" && n["Name"] != "host" && n["Name"] != "none" {
				removed = append(removed, n["Name"].(string))
				delete(f.networks, id)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"NetworksDeleted": removed})
	case len(parts) == 2 && parts[0] == "networks":
		n := find(parts[1])
		if n == nil {
			fail(404, "network "+parts[1]+" not found")
			return
		}
		if r.Method == "DELETE" {
			if len(n["Containers"].(map[string]any)) > 0 {
				fail(403, "error while removing network: network "+n["Name"].(string)+" has active endpoints")
				return
			}
			delete(f.networks, n["Id"].(string))
			w.WriteHeader(204)
			return
		}
		json.NewEncoder(w).Encode(n)
	case len(parts) == 3 && parts[0] == "networks":
		n := find(parts[1])
		var in struct {
			Container      string
			EndpointConfig struct {
				Aliases    []string
				IPAMConfig struct{ IPv4Address string }
			}
		}
		json.Unmarshal(body, &in)
		containers := n["Containers"].(map[string]any)
		if parts[2] == "connect" {
			if in.Container == "ghost" {
				fail(404, "No such container: ghost")
				return
			}
			containers["c-"+in.Container] = map[string]any{"Name": in.Container, "IPv4Address": in.EndpointConfig.IPAMConfig.IPv4Address + "/24"}
		} else {
			delete(containers, "c-"+in.Container)
		}
		w.WriteHeader(200)
	default:
		fail(404, "not found")
	}
}

// TestNetworkManagement lists, creates, inspects, connects, disconnects,
// prunes and removes networks on a TLS engine, with validation and access.
func TestNetworkManagement(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fake := &fakeNetworks{networks: map[string]map[string]any{
		"b": {"Id": "b", "Name": "bridge", "Driver": "bridge", "Scope": "local", "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "172.17.0.0/16", "Gateway": "172.17.0.1"}}}, "Containers": map[string]any{"c-web": map[string]any{"Name": "web", "IPv4Address": "172.17.0.2/16"}}},
		"h": {"Id": "h", "Name": "host", "Driver": "host", "Scope": "local", "Containers": map[string]any{}},
	}}
	engine := httptest.NewTLSServer(fake)
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "networks_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, viewer := client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "net-admin", "password": "net-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "net-viewer", "password": "net-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "net-viewer", "password": "net-viewer-password"}, 200)
	var env struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "engine", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": key}}, 200), &env)
	base := "/api/environments/" + env.ID + "/networks"

	type network struct {
		ID, Name, Driver     string
		Internal, Predefined bool
		Subnets              []struct{ Subnet, Gateway, IPRange string }
		Options, Labels      map[string]string
		Containers           []struct{ Name, IPv4 string }
	}
	list := func() []network {
		var out []network
		json.Unmarshal(call(viewer, "GET", base, nil, 200), &out)
		return out
	}
	if l := list(); len(l) != 2 || !l[0].Predefined || l[0].Name != "bridge" || l[0].Containers[0].Name != "web" || l[0].Subnets[0].Gateway != "172.17.0.1" {
		t.Fatalf("predefined %+v", l)
	}

	// Validation and access.
	for _, bad := range []map[string]any{
		{"name": "bridge"},
		{"name": "bad name"},
		{"name": "app", "subnets": []map[string]string{{"subnet": "10.0.0.0"}}},
		{"name": "app", "subnets": []map[string]string{{"subnet": "10.1.0.0/16", "gateway": "10.2.0.1"}}},
		{"name": "app", "subnets": []map[string]string{{"subnet": "10.1.0.0/16", "ipRange": "10.9.0.0/24"}}},
		{"name": "app", "driver": "Bad Driver"},
		{"name": "app", "options": map[string]string{"bad key": "x"}},
	} {
		call(admin, "POST", base, bad, 400)
	}
	input := map[string]any{"name": "backend", "driver": "bridge", "internal": true, "attachable": true, "subnets": []map[string]string{{"subnet": "10.42.0.0/16", "gateway": "10.42.0.1", "ipRange": "10.42.1.0/24"}},
		"options": map[string]string{"com.docker.network.bridge.name": "br-backend"}, "labels": map[string]string{"team": "web"}}
	call(viewer, "POST", base, input, 403)
	var created struct{ ID string }
	json.Unmarshal(call(admin, "POST", base, input, 201), &created)
	call(admin, "POST", base, input, 409)

	// The created network as Docker received it.
	var backend network
	for _, n := range list() {
		if n.Name == "backend" {
			backend = n
		}
	}
	if backend.ID != created.ID || !backend.Internal || backend.Subnets[0].IPRange != "10.42.1.0/24" || backend.Options["com.docker.network.bridge.name"] != "br-backend" || backend.Labels["team"] != "web" {
		t.Fatalf("created %+v", backend)
	}
	if raw := call(viewer, "GET", base+"/backend", nil, 200); !bytes.Contains(raw, []byte(`"Name":"backend"`)) {
		t.Fatalf("inspect %s", raw)
	}
	call(viewer, "GET", base+"/missing", nil, 404)

	// Connect with an alias and a fixed address, then disconnect.
	call(viewer, "POST", base+"/backend/connect", map[string]any{"container": "web"}, 403)
	call(admin, "POST", base+"/backend/connect", map[string]any{"container": "web", "aliases": []string{"api"}, "ipv4": "10.42.1.10"}, 200)
	call(admin, "POST", base+"/backend/connect", map[string]any{"container": "ghost"}, 404)
	call(admin, "POST", base+"/backend/connect", map[string]any{"container": "web", "ipv4": "not-an-ip"}, 400)
	call(admin, "POST", base+"/backend/rename", map[string]any{"container": "web"}, 404)
	fake.mu.Lock()
	connectBody := ""
	for _, r := range fake.requests {
		if strings.Contains(r, "/connect") && strings.Contains(r, `"api"`) {
			connectBody = r
		}
	}
	fake.mu.Unlock()
	if !strings.Contains(connectBody, `"Aliases":["api"]`) || !strings.Contains(connectBody, `"IPv4Address":"10.42.1.10"`) {
		t.Fatalf("connect request %s", connectBody)
	}
	for _, n := range list() {
		if n.Name == "backend" && (len(n.Containers) != 1 || n.Containers[0].IPv4 != "10.42.1.10/24") {
			t.Fatalf("connected %+v", n)
		}
	}
	// A network in use cannot be removed.
	if msg := string(call(admin, "DELETE", base+"/backend", nil, 409)); !strings.Contains(msg, "Disconnect the containers") {
		t.Fatal(msg)
	}
	call(admin, "POST", base+"/backend/disconnect", map[string]any{"container": "web", "force": true}, 200)
	call(admin, "DELETE", base+"/bridge", nil, 400)
	call(viewer, "DELETE", base+"/backend", nil, 403)
	call(admin, "DELETE", base+"/backend", nil, 200)
	call(admin, "DELETE", base+"/backend", nil, 404)

	// Prune removes unused networks only.
	call(admin, "POST", base, map[string]any{"name": "unused"}, 201)
	var pruned struct{ Removed []string }
	json.Unmarshal(call(admin, "POST", base+"/prune", nil, 200), &pruned)
	if strings.Join(pruned.Removed, ",") != "unused" || len(list()) != 2 {
		t.Fatalf("pruned %+v", pruned)
	}
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'network.%' AND outcome='success'`).Scan(&audits)
	if audits != 6 {
		t.Fatalf("audits %d", audits)
	}
}
