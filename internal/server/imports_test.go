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

	"wemanageit/internal/modules/backups"
	"wemanageit/internal/platform"
)

const importTOML = `
[[server]]
name = "edge-01"
tags = ["prod"]
[server.config]
address = "https://10.0.0.5:8120"

[[builder]]
name = "local"
[builder.config]
type = "Server"
params = { server_id = "edge-01" }

[[variable]]
name = "DB_PASSWORD"
value = "hunter2"
is_secret = true

[[variable]]
name = "REGION"
value = "eu"

[[repo]]
name = "scripts"
[repo.config]
server = "edge-01"
repo = "team/scripts"
git_account = "bot"
on_clone = { command = "make install" }

[[stack]]
name = "shop"
[stack.config]
server = "edge-01"
file_contents = "services:\n  web:\n    image: nginx:alpine\n"
environment = "MODE=prod"

[[stack]]
name = "blog"
[stack.config]
server = "edge-01"
repo = "team/blog"

[[deployment]]
name = "api"
tags = ["web"]
[deployment.config]
server = "edge-01"
image = { type = "Image", params = { image = "nginx:1" } }
network = "backend"
restart = "always"
ports = "8080:80"
volumes = "data:/data"
extra_args = ["--memory", "256m"]

[[deployment]]
name = "worker"
[deployment.config]
server = "edge-01"
image = { type = "Build", params = { build = "worker-image" } }

[[deployment]]
name = "legacy"
[deployment.config]
server = "edge-01"
image = { type = "Image", params = { image = "busybox" } }

[[build]]
name = "worker-image"
[build.config]
builder = "local"
repo = "team/worker"
image_name = "worker"

[[action]]
name = "cleanup"
[action.config]
file_contents = "console.log(ARGS.target)"
arguments = "target=staging"

[[procedure]]
name = "nightly"
[procedure.config]
schedule = "0 3 * * *"
schedule_timezone = "America/Toronto"
[[procedure.config.stage]]
name = "Build"
executions = [{ execution.type = "RunBuild", execution.params.build = "worker-image", enabled = true }]
[[procedure.config.stage]]
name = "Ship"
executions = [
  { execution.type = "DeployStack", execution.params.stack = "shop", enabled = true },
  { execution.type = "DeployStack", execution.params.stack = "blog", enabled = true },
  { execution.type = "BackupCoreDatabase", execution.params = {}, enabled = true },
]

[[alerter]]
name = "ops"
[alerter.config]
enabled = true
endpoint = { type = "Discord", params = { url = "https://discord.com/api/webhooks/1/x" } }
alert_types = ["ServerUnreachable", "StackStateChange"]
resources = [{ type = "Server", id = "edge-01" }]
except_resources = [{ type = "Stack", id = "shop" }]
`

// fakeTarget is the Docker engine imports deploy to: it already runs the
// legacy container and records what is created.
type fakeTarget struct {
	mu       sync.Mutex
	networks []string
	volumes  []string
	created  []map[string]any
	pulled   []string
	started  int
}

func (f *fakeTarget) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	w.Header().Set("Content-Type", "application/json")
	body, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case path == "/containers/json":
		fmt.Fprint(w, `[{"Id":"`+strings.Repeat("a", 64)+`","Names":["/legacy"],"Image":"busybox","State":"running","Labels":{}}]`)
	case path == "/networks" && r.Method == "GET":
		list := []map[string]any{}
		for _, n := range f.networks {
			list = append(list, map[string]any{"Id": n, "Name": n, "Driver": "bridge"})
		}
		json.NewEncoder(w).Encode(list)
	case strings.HasPrefix(path, "/networks/") && r.Method == "GET":
		fmt.Fprintf(w, `{"Id":%q,"Name":%q,"Driver":"bridge","Containers":{}}`, strings.TrimPrefix(path, "/networks/"), strings.TrimPrefix(path, "/networks/"))
	case path == "/networks/create":
		f.networks = append(f.networks, in["Name"].(string))
		w.WriteHeader(201)
		fmt.Fprint(w, `{"Id":"net1"}`)
	case path == "/volumes" && r.Method == "GET":
		list := []map[string]any{}
		for _, v := range f.volumes {
			list = append(list, map[string]any{"Name": v, "Driver": "local", "Labels": map[string]any{}})
		}
		json.NewEncoder(w).Encode(map[string]any{"Volumes": list})
	case strings.HasPrefix(path, "/volumes/") && r.Method == "GET":
		w.WriteHeader(404)
		fmt.Fprint(w, `{"message":"no such volume"}`)
	case path == "/volumes/create":
		f.volumes = append(f.volumes, in["Name"].(string))
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Name":%q,"Driver":"local"}`, in["Name"])
	case path == "/system/df":
		fmt.Fprint(w, `{"Volumes":[]}`)
	case path == "/images/create":
		f.pulled = append(f.pulled, r.URL.Query().Get("fromImage"))
		fmt.Fprint(w, `{"status":"Downloaded newer image"}`)
	case path == "/containers/create":
		in["name"] = r.URL.Query().Get("name")
		f.created = append(f.created, in)
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q}`, strings.Repeat("c", 64))
	case strings.HasSuffix(path, "/start"):
		f.started++
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"message":"unexpected %s %s"}`, r.Method, path)
	}
}

func TestImportFromKomodo(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	komodo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" || r.Header.Get("X-Api-Secret") != "s" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"bad key"}`)
			return
		}
		var req struct{ Type string }
		json.NewDecoder(r.Body).Decode(&req)
		replies := map[string]any{
			"ExportAllResourcesToToml":  map[string]string{"toml": importTOML},
			"GetCoreInfo":               map[string]string{"title": "Komodo Prod"},
			"ListGitProviderAccounts":   []map[string]string{{"domain": "github.com", "username": "bot", "token": "ghp_secret"}},
			"ListImageRegistryAccounts": []map[string]string{{"domain": "ghcr.io", "username": "bot", "token": "ghcr_secret"}},
			"ListUsers":                 []map[string]any{{"username": "alice", "admin": true, "enabled": true}, {"username": "bob", "enabled": true}},
			"ListDeployments":           []map[string]any{{"name": "api", "info": map[string]string{"state": "running"}}},
			"ListStacks":                []map[string]any{{"name": "shop", "info": map[string]string{"state": "down"}}, {"name": "blog", "info": map[string]string{"state": "down"}}},
			"ListNetworks":              []map[string]any{{"name": "backend", "driver": "bridge", "ipam_subnet": "172.31.0.0/16"}},
			"ListVolumes":               []map[string]any{{"name": "data", "driver": "local"}},
			"InspectVolume":             map[string]any{"Options": map[string]string{}, "Labels": map[string]string{}},
		}
		json.NewEncoder(w).Encode(replies[req.Type])
	}))
	defer komodo.Close()
	fake := &fakeTarget{}
	engine := httptest.NewTLSServer(fake)
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "imports_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 20 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "import-admin", "password": "import-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "import-viewer", "password": "import-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "import-viewer", "password": "import-viewer-password"}, 200)
	var env struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "edge-01", "endpoint": engine.URL, "tags": []string{"existing"}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": key}}, 200), &env)
	call(admin, "PUT", "/api/shared-values/REGION", map[string]any{"value": "us", "version": 0}, 200)

	type item struct {
		Key, Kind, Name, Server, Status, Detail string
		Notes                                   []string
		Selected                                bool
		Result                                  *struct{ Status, Message, ID string }
	}
	type plan struct {
		ID, Source, Title string
		Version           int
		Servers           []struct{ Name, EnvironmentID, Environment string }
		Items             []item
		Notes             []string
	}
	source := map[string]any{"source": "komodo", "address": komodo.URL, "key": "k", "secret": "s"}
	call(viewer, "POST", "/api/imports", source, 403)
	call(admin, "POST", "/api/imports", map[string]any{"source": "komodo", "address": komodo.URL, "key": "k", "secret": "wrong"}, 400)
	var p plan
	json.Unmarshal(call(admin, "POST", "/api/imports", source, 200), &p)
	if p.Title != "Komodo Prod" || len(p.Servers) != 1 || p.Servers[0].EnvironmentID != env.ID {
		t.Fatalf("plan %+v", p)
	}
	byKey := func(p plan) map[string]item {
		out := map[string]item{}
		for _, it := range p.Items {
			out[it.Key] = it
		}
		return out
	}
	items := byKey(p)
	for key, want := range map[string]string{
		"setting:title": "new", "environment:edge-01": "new", "git-account:github.com · bot": "new", "registry:ghcr.io · bot": "new",
		"variable:DB_PASSWORD": "new", "variable:REGION": "exists", "repository:scripts": "new", "repository:worker-image": "new", "checkout:scripts": "unsupported",
		"network:edge-01/backend": "new", "volume:edge-01/data": "new", "stack:edge-01/shop": "new", "stack:edge-01/blog": "new",
		"container:edge-01/api": "new", "container:edge-01/worker": "new", "container:edge-01/legacy": "exists", "build:worker-image": "new",
		"action:cleanup": "new", "procedure:nightly": "new", "alerter:ops": "new", "user:alice": "new", "user:bob": "new",
	} {
		if items[key].Status != want {
			t.Errorf("%s: %q, want %q (%+v)", key, items[key].Status, want, items[key])
		}
	}
	if _, listed := items["repository:blog"]; listed {
		t.Error("a Git stack's repository was listed separately")
	}
	if items["user:alice"].Selected || items["setting:title"].Selected || !items["container:edge-01/api"].Selected || items["container:edge-01/legacy"].Selected {
		t.Error("default selection")
	}
	// Unmapping the server makes its items wait for a mapping.
	json.Unmarshal(call(admin, "PUT", "/api/imports/"+p.ID+"/mapping", map[string]any{"servers": map[string]string{"edge-01": ""}, "version": p.Version}, 200), &p)
	if byKey(p)["stack:edge-01/shop"].Status != "unmapped" {
		t.Fatal("unmapped server")
	}
	call(admin, "PUT", "/api/imports/"+p.ID+"/mapping", map[string]any{"servers": map[string]string{"edge-01": ""}, "version": p.Version - 1}, 409)
	call(admin, "PUT", "/api/imports/"+p.ID+"/mapping", map[string]any{"servers": map[string]string{"nowhere": env.ID}, "version": p.Version}, 400)
	json.Unmarshal(call(admin, "PUT", "/api/imports/"+p.ID+"/mapping", map[string]any{"servers": map[string]string{"edge-01": env.ID}, "version": p.Version}, 200), &p)

	keys := []string{"setting:title", "user:alice", "user:bob"}
	for _, it := range p.Items {
		if it.Selected {
			keys = append(keys, it.Key)
		}
	}
	call(admin, "POST", "/api/imports/"+p.ID+"/apply", map[string]any{"items": keys, "deploy": true, "version": p.Version - 1}, 409)
	var j struct{ ID, State, Output, Error string }
	json.Unmarshal(call(admin, "POST", "/api/imports/"+p.ID+"/apply", map[string]any{"items": keys, "deploy": true, "version": p.Version}, 202), &j)
	// The apply pulls an image and starts a container: allow for a slow
	// runner under -race (ten seconds was too few) but stop once it ends.
	for deadline := time.Now().Add(2 * time.Minute); j.State != "failed" && j.State != "succeeded" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		json.Unmarshal(call(admin, "GET", "/api/jobs/"+j.ID, nil, 200), &j)
	}
	// The worker's build has never run, so that container cannot be created.
	if j.State != "failed" || !strings.Contains(j.Output, "✗ container worker: Build worker-image has not produced an image yet") || !strings.Contains(j.Output, "Imported 18 item(s), skipped 0, failed 1") {
		t.Fatalf("apply %s:\n%s %s", j.State, j.Output, j.Error)
	}

	scalar := func(query string, args ...any) string {
		var v string
		if err := db.QueryRow(ctx, query, args...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return v
	}
	if got := scalar(`SELECT value->>'instanceName' FROM settings WHERE key='general'`); got != "Komodo Prod" {
		t.Errorf("instance name %q", got)
	}
	if got := scalar(`SELECT array_to_string(tags,',') FROM environments WHERE id=$1`, env.ID); got != "existing,prod" {
		t.Errorf("environment tags %q", got)
	}
	if got := scalar(`SELECT address||' '||username FROM git_accounts`); got != "https://github.com bot" {
		t.Errorf("git account %q", got)
	}
	if got := scalar(`SELECT provider||' '||address||' '||(secret<>'')::text FROM registries`); got != "ghcr ghcr.io true" {
		t.Errorf("registry %q", got)
	}
	if got := scalar(`SELECT string_agg(name||'='||secret::text,',' ORDER BY name) FROM stack_values`); got != "DB_PASSWORD=true,REGION=false" {
		t.Errorf("values %q", got)
	}
	if got := scalar(`SELECT string_agg(name||' '||url||' '||compose_path||' '||project||' '||(account_id IS NOT NULL)::text,'; ' ORDER BY name) FROM git_repositories`); got !=
		"blog https://github.com/team/blog.git compose.yaml blog false; scripts https://github.com/team/scripts.git   true; worker-image https://github.com/team/worker.git   false" {
		t.Errorf("repositories %q", got)
	}
	if got := scalar(`SELECT count(*)::text FROM checkouts`); got != "0" {
		t.Errorf("checkouts %q", got)
	}
	shop := scalar(`SELECT id::text FROM stacks WHERE name='shop'`)
	build := scalar(`SELECT id::text||' '||source||' '||image FROM builds`)
	if !strings.HasSuffix(build, " git worker") {
		t.Errorf("build %q", build)
	}
	build = strings.Fields(build)[0]
	blog := scalar(`SELECT id::text FROM git_repositories WHERE name='blog'`)
	stages := scalar(`SELECT definition::text FROM procedures WHERE name='nightly'`)
	for _, want := range []string{`"build.run"`, build, `"compose.deploy"`, shop, `"git.deploy"`, blog, `"database.backup"`, backups.TargetID} {
		if !strings.Contains(stages, want) {
			t.Errorf("procedure lacks %s: %s", want, stages)
		}
	}
	if got := scalar(`SELECT expression||' '||timezone FROM schedules WHERE name='nightly'`); got != "0 3 * * * America/Toronto" {
		t.Errorf("schedule %q", got)
	}
	if got := scalar(`SELECT kind||' '||allow::text||' '||block::text FROM alerters`); !strings.Contains(got, env.ID) || !strings.Contains(got, shop) || !strings.HasPrefix(got, "discord") {
		t.Errorf("alerter %q", got)
	}
	if got := scalar(`SELECT string_agg(username||' '||role||' '||status,',' ORDER BY username) FROM users WHERE username IN ('alice','bob')`); got != "alice admin disabled,bob operator disabled" {
		t.Errorf("users %q", got)
	}
	if got := scalar(`SELECT count(*)::text FROM actions WHERE name='cleanup'`); got != "1" {
		t.Errorf("actions %q", got)
	}
	fake.mu.Lock()
	if strings.Join(fake.networks, ",") != "backend" || strings.Join(fake.volumes, ",") != "data" || len(fake.created) != 1 || fake.created[0]["name"] != "api" ||
		fake.created[0]["HostConfig"].(map[string]any)["Memory"] != float64(256<<20) || strings.Join(fake.pulled, ",") != "nginx:1" || fake.started != 1 {
		t.Errorf("engine networks %v volumes %v created %v pulled %v started %d", fake.networks, fake.volumes, fake.created, fake.pulled, fake.started)
	}
	fake.mu.Unlock()

	// Results are kept, and the plan now finds the imported resources.
	json.Unmarshal(call(admin, "GET", "/api/imports/"+p.ID, nil, 200), &p)
	items = byKey(p)
	if r := items["container:edge-01/worker"].Result; r == nil || r.Status != "failed" {
		t.Fatalf("worker result %+v", r)
	}
	if r := items["stack:edge-01/shop"].Result; r == nil || r.Status != "created" || items["stack:edge-01/shop"].Status != "exists" {
		t.Fatalf("shop result %+v", items["stack:edge-01/shop"])
	}
	var list []struct {
		ID    string
		Items int
	}
	json.Unmarshal(call(admin, "GET", "/api/imports", nil, 200), &list)
	if len(list) != 1 || list[0].Items != 19 {
		t.Fatalf("list %+v", list)
	}
	// Secrets never leave the encrypted inventory.
	if strings.Contains(string(call(admin, "GET", "/api/imports/"+p.ID, nil, 200)), "ghp_secret") || strings.Contains(scalar(`SELECT inventory FROM imports`), "ghp_secret") {
		t.Fatal("a token was exposed")
	}
	call(viewer, "DELETE", "/api/imports/"+p.ID, nil, 403)
	call(admin, "DELETE", "/api/imports/"+p.ID, nil, 200)

	// Komodo resource TOML can be uploaded instead.
	json.Unmarshal(call(admin, "POST", "/api/imports", map[string]any{"source": "komodo", "files": []map[string]string{{"name": "sync.toml", "content": importTOML}}}, 200), &p)
	if p.Source != "komodo" || byKey(p)["stack:edge-01/shop"].Status != "exists" || byKey(p)["git-account:github.com · bot"].Status != "exists" {
		t.Fatalf("uploaded plan %+v", byKey(p)["stack:edge-01/shop"])
	}
	call(admin, "POST", "/api/imports", map[string]any{"source": "komodo", "files": []map[string]string{{"name": "bad.toml", "content": "[[stack"}}}, 400)
	// Portainer reads through its API with an access token.
	portainer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "ptr" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/endpoints":
			fmt.Fprint(w, `[{"Id":1,"Name":"EDGE-01","Type":2}]`)
		case "/api/stacks":
			fmt.Fprint(w, `[{"Id":7,"Name":"wiki","Type":2,"EndpointId":1,"Status":1}]`)
		case "/api/stacks/7/file":
			fmt.Fprint(w, `{"StackFileContent":"services: {}\n"}`)
		case "/api/endpoints/1/docker/containers/json", "/api/endpoints/1/docker/networks":
			fmt.Fprint(w, `[]`)
		case "/api/endpoints/1/docker/volumes":
			fmt.Fprint(w, `{"Volumes":[]}`)
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	defer portainer.Close()
	call(admin, "POST", "/api/imports", map[string]any{"source": "portainer", "address": portainer.URL}, 400)
	json.Unmarshal(call(admin, "POST", "/api/imports", map[string]any{"source": "portainer", "address": portainer.URL, "token": "ptr"}, 200), &p)
	if p.Source != "portainer" || len(p.Servers) != 1 || p.Servers[0].EnvironmentID != env.ID || byKey(p)["stack:EDGE-01/wiki"].Status != "new" {
		t.Fatalf("portainer plan %+v %+v", p.Servers, p.Items)
	}
}
