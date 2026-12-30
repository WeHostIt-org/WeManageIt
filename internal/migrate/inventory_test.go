package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const komodoExport = `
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
description = "Ops scripts"
[repo.config]
server = "edge-01"
repo = "team/scripts"
git_account = "bot"
branch = "trunk"
on_clone = { path = "tools", command = "make install" }

[[stack]]
name = "shop"
tags = ["web"]
[stack.config]
server = "edge-01"
file_contents = "services:\n  web:\n    image: nginx\n"
environment = "MODE=prod"

[[stack]]
name = "Blog Site"
[stack.config]
server = "edge-01"
repo = "team/blog"
git_provider = "git.example.org"
file_paths = ["compose.yaml", "compose.prod.yaml"]
run_directory = "deploy"
reclone = true
environment = "TAG=1"
env_file_path = "stack.env"
additional_env_files = ["common.env", { path = "secrets.env", track = false }]
links = ["https://blog.example.org", "not a link"]
extra_args = ["--force-recreate", "--abort-on-container-exit"]
ignore_services = ["migrate"]
auto_pull = false
run_build = true
destroy_before_deploy = true
webhook_force_deploy = true
webhook_secret = "own-secret"
auto_update = true
auto_update_all_services = true
auto_update_skip_services = ["db"]
compose_cmd_wrapper = "sops exec-env .env.sops '[[COMPOSE_COMMAND]]'"
registry_provider = "ghcr.io"
registry_account = "bot"
[stack.config.pre_deploy]
command = "./prepare.sh"

[[stack]]
name = "hosted"
[stack.config]
server = "edge-01"
files_on_host = true
run_directory = "/srv/hosted"

[[deployment]]
name = "api"
[deployment.config]
server = "edge-01"
image = { type = "Image", params = { image = "ghcr.io/team/api:1" } }
network = "backend"
restart = "always"
ports = "8080:80\n127.0.0.1:9000:9000/udp"
volumes = "data:/var/lib/api\n/etc/api:/etc/api:ro"
environment = "A=1\n# comment\nB=2"
labels = "team=core"
command = "serve --port 80"
extra_args = ["--memory", "512m"]

[[deployment]]
name = "worker"
[deployment.config]
server = "edge-01"
image = { type = "Build", params = { build = "worker-image" } }

[[build]]
name = "worker-image"
[build.config]
builder = "local"
repo = "team/worker"
branch = "main"
image_name = "worker"
image_registry = [{ domain = "ghcr.io", organization = "Team" }]
build_args = "VERSION=2"
include_commit_tag = false

[[action]]
name = "cleanup"
[action.config]
file_contents = "console.log(ARGS.target)"
arguments = "target=staging"
schedule = "0 * * * *"

[[procedure]]
name = "nightly"
[procedure.config]
schedule = "0 0 3 * * *"
schedule_timezone = "America/Toronto"
[[procedure.config.stage]]
name = "Build"
executions = [
  { execution.type = "RunBuild", execution.params.build = "worker-image", enabled = true },
  { execution.type = "Sleep", execution.params.duration_ms = 1000, enabled = true },
]
[[procedure.config.stage]]
name = "Ship"
executions = [
  { execution.type = "DeployStack", execution.params.stack = "shop", enabled = true },
  { execution.type = "BackupCoreDatabase", execution.params = {}, enabled = true },
  { execution.type = "StopStack", execution.params.stack = "shop", enabled = false },
]

[[alerter]]
name = "ops"
[alerter.config]
enabled = true
endpoint = { type = "Discord", params = { url = "https://discord.com/api/webhooks/1/x" } }
alert_types = ["ServerUnreachable", "ServerCpu", "ServerMem", "StackStateChange", "BuildFailed"]
resources = [{ type = "Server", id = "edge-01" }]
except_resources = [{ type = "Stack", id = "shop" }]

[[alerter]]
name = "phone"
[alerter.config]
endpoint = { type = "Pushover", params = { url = "https://api.pushover.net/1/messages.json?token=x" } }

[[resource_sync]]
name = "sync"
`

func TestKomodoFiles(t *testing.T) {
	inv, err := KomodoFiles(map[string][]byte{"export.toml": []byte(komodoExport)})
	if err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(inv.Notes, "\n")
	if len(inv.Servers) != 1 || inv.Servers[0].Connection != "Komodo Periphery at https://10.0.0.5:8120" || inv.Servers[0].Tags[0] != "prod" {
		t.Fatalf("servers %+v", inv.Servers)
	}
	if len(inv.Variables) != 2 || !inv.Variables[0].Secret || inv.Variables[0].Value != "hunter2" {
		t.Fatalf("variables %+v", inv.Variables)
	}
	repos := map[string]Repo{}
	for _, r := range inv.Repositories {
		repos[r.Name] = r
	}
	if r := repos["scripts"]; !r.Standalone || r.URL != "https://github.com/team/scripts.git" || r.Branch != "trunk" || r.OnClone != "cd tools && make install" || r.Account != "github.com · bot" || r.Server != "edge-01" || r.Description != "Ops scripts" {
		t.Fatalf("repo %+v", r)
	}
	if r := repos["Blog Site"]; r.URL != "https://git.example.org/team/blog.git" || r.Provider != "generic" || r.Standalone {
		t.Fatalf("stack repo %+v", r)
	}
	if r := repos["worker-image"]; r.URL != "https://github.com/team/worker.git" {
		t.Fatalf("build repo %+v", repos)
	}
	stacks := map[string]InvStack{}
	for _, s := range inv.Stacks {
		stacks[s.Name] = s
	}
	if s := stacks["shop"]; s.Compose == "" || s.EnvFile != "MODE=prod\n" || s.Project != "shop" || s.Tags[0] != "web" || !s.Running {
		t.Fatalf("shop %+v", s)
	}
	// A repository stack keeps every Komodo Stack setting WeManageIt has.
	blog := stacks["Blog Site"]
	if blog.Repo != "Blog Site" || blog.File != "deploy/compose.yaml" || blog.RunDirectory != "deploy" || !reflect.DeepEqual(blog.Files, []string{"compose.yaml", "compose.prod.yaml"}) ||
		!blog.Reclone || blog.EnvFile != "TAG=1\n" || blog.EnvFilePath != "stack.env" ||
		!reflect.DeepEqual(blog.AdditionalEnvFiles, []InvEnvFile{{"common.env", true}, {"secrets.env", false}}) ||
		!reflect.DeepEqual(blog.Links, []string{"https://blog.example.org", "not a link"}) ||
		!reflect.DeepEqual(blog.ExtraArgs, []string{"--force-recreate", "--abort-on-container-exit"}) || !reflect.DeepEqual(blog.IgnoredServices, []string{"migrate"}) ||
		blog.PrePull || !blog.PreBuild || !blog.Destroy || !blog.Webhook || !blog.ForceDeploy ||
		!blog.AutoUpdate || !blog.FullStack || !reflect.DeepEqual(blog.SkipServices, []string{"db"}) {
		t.Fatalf("blog %+v", blog)
	}
	for _, want := range []string{"Stack Blog Site has its own webhook secret", "Stack Blog Site runs a pre-deploy command", "Stack Blog Site wraps Compose commands", "Stack Blog Site logs in to ghcr.io as bot"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("notes lack %q:\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "combines 2 Compose files") {
		t.Fatalf("every Compose file is imported now:\n%s", notes)
	}
	if s := stacks["hosted"]; !reflect.DeepEqual(s.HostFiles, []string{"/srv/hosted/compose.yaml"}) {
		t.Fatalf("hosted %+v", s)
	}
	var api, worker Container
	for _, c := range inv.Containers {
		if c.Name == "api" {
			api = c
		} else {
			worker = c
		}
	}
	if api.Image != "ghcr.io/team/api:1" || api.Network != "backend" || api.Restart != "always" || !reflect.DeepEqual(api.Env, []string{"A=1", "B=2"}) ||
		!reflect.DeepEqual(api.Ports, []ContainerPort{{8080, 80, "tcp", "0.0.0.0"}, {9000, 9000, "udp", "127.0.0.1"}}) ||
		!reflect.DeepEqual(api.Mounts, []ContainerMount{{"volume", "data", "/var/lib/api", false}, {"bind", "/etc/api", "/etc/api", true}}) ||
		api.Labels["team"] != "core" || !reflect.DeepEqual(api.Command, []string{"serve", "--port", "80"}) || !reflect.DeepEqual(api.Args, []string{"--memory", "512m"}) {
		t.Fatalf("api %+v", api)
	}
	if worker.Build != "worker-image" || worker.Image != "" || worker.Network != "" || !strings.Contains(notes, "Deployment worker uses host networking") {
		t.Fatalf("worker %+v", worker)
	}
	if b := inv.Builds[0]; b.Server != "edge-01" || b.Image != "ghcr.io/team/worker" || !b.Push || b.Repo != "worker-image" || b.Args["VERSION"] != "2" || !reflect.DeepEqual(b.Tags, []string{"latest", "{number}"}) {
		t.Fatalf("build %+v", b)
	}
	if a := inv.Actions[0]; a.Arguments["target"] != "staging" || !strings.Contains(a.Script, "Imported from Komodo") || !strings.Contains(notes, "Action cleanup runs on the schedule") {
		t.Fatalf("action %+v", a)
	}
	p := inv.Procedures[0]
	if len(p.Stages) != 2 || !reflect.DeepEqual(p.Stages[0].Steps, []Step{{Action: "build.run", Targets: []string{"worker-image"}}}) ||
		!reflect.DeepEqual(p.Stages[1].Steps, []Step{{Action: "compose.deploy", Targets: []string{"shop"}}, {Action: "database.backup"}}) ||
		p.Schedule == nil || p.Schedule.Expression != "0 3 * * *" || p.Schedule.Timezone != "America/Toronto" || len(p.Notes) != 1 || !strings.Contains(p.Notes[0], "Sleep") {
		t.Fatalf("procedure %+v", p)
	}
	if len(inv.Alerters) != 1 || inv.Alerters[0].Kind != "discord" || !reflect.DeepEqual(inv.Alerters[0].Types, []string{"server_unreachable", "server_usage_cpu", "server_usage_memory", "stack_state"}) ||
		!reflect.DeepEqual(inv.Alerters[0].Allow, []Ref{{Kind: "server", Name: "edge-01"}}) || !reflect.DeepEqual(inv.Alerters[0].Block, []Ref{{Kind: "stack", Name: "shop"}}) {
		t.Fatalf("alerters %+v", inv.Alerters)
	}
	for _, want := range []string{"Alerter phone sends to Pushover", "1 Komodo resource sync(s)"} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing note %q in\n%s", want, notes)
		}
	}
	if len(inv.GitAccounts) != 1 || inv.GitAccounts[0].Token != "" {
		t.Fatalf("accounts %+v", inv.GitAccounts)
	}
}

func TestKomodoAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/read" || r.Header.Get("X-Api-Key") != "key" || r.Header.Get("X-Api-Secret") != "secret" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid api key"}`)
			return
		}
		var req struct {
			Type   string         `json:"type"`
			Params map[string]any `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		reply := func(v any) { json.NewEncoder(w).Encode(v) }
		switch req.Type {
		case "ExportAllResourcesToToml":
			if req.Params["include_variables"] != true {
				w.WriteHeader(400)
				return
			}
			reply(map[string]string{"toml": komodoExport})
		case "GetCoreInfo":
			reply(map[string]string{"title": "Komodo Prod"})
		case "ListGitProviderAccounts":
			reply([]map[string]any{{"domain": "github.com", "username": "bot", "token": "ghp_x"}})
		case "ListImageRegistryAccounts":
			reply([]map[string]any{{"domain": "ghcr.io", "username": "bot", "token": "ghcr_x"}})
		case "ListUsers":
			reply([]map[string]any{{"username": "alice", "enabled": true, "admin": true, "config": map[string]any{"type": "Local"}}, {"username": "svc", "config": map[string]any{"type": "Service"}}, {"username": "bob", "enabled": false}})
		case "ListDeployments":
			reply([]map[string]any{{"name": "api", "info": map[string]any{"state": "running"}}, {"name": "worker", "info": map[string]any{"state": "exited"}}})
		case "ListStacks":
			reply([]map[string]any{{"name": "shop", "info": map[string]any{"state": "down"}}})
		case "ListNetworks":
			reply([]map[string]any{{"name": "bridge", "driver": "bridge"}, {"name": "shop_default", "driver": "bridge"}, {"name": "backend", "driver": "bridge", "ipam_subnet": "172.30.0.0/16", "ipam_gateway": "172.30.0.1", "attachable": true}})
		case "ListVolumes":
			reply([]map[string]any{{"name": strings.Repeat("a", 64), "driver": "local"}, {"name": "shop_db", "driver": "local"}, {"name": "data", "driver": "local"}, {"name": "labelled", "driver": "local"}})
		case "InspectVolume":
			if req.Params["volume"] == "labelled" {
				reply(map[string]any{"Labels": map[string]string{"com.docker.compose.project": "x"}})
				return
			}
			reply(map[string]any{"Options": map[string]string{"type": "nfs"}, "Labels": map[string]string{}})
		default:
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"error":"unknown %s"}`, req.Type)
		}
	}))
	defer srv.Close()
	if _, err := (KomodoClient{HTTP: srv.Client(), Address: srv.URL, Key: "key", Secret: "wrong"}).Inventory(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("bad secret: %v", err)
	}
	inv, err := KomodoClient{HTTP: srv.Client(), Address: srv.URL + "/", Key: "key", Secret: "secret"}.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inv.Title != "Komodo Prod" || inv.GitAccounts[0].Token != "ghp_x" || len(inv.Registries) != 1 || inv.Registries[0].Provider != "ghcr" || inv.Registries[0].Secret != "ghcr_x" {
		t.Fatalf("accounts %+v %+v", inv.GitAccounts, inv.Registries)
	}
	if len(inv.Users) != 2 || !inv.Users[0].Admin || inv.Users[1].Enabled {
		t.Fatalf("users %+v", inv.Users)
	}
	running := map[string]bool{}
	for _, c := range inv.Containers {
		running[c.Name] = c.Running
	}
	for _, s := range inv.Stacks {
		running["stack "+s.Name] = s.Running
	}
	if !running["api"] || running["worker"] || running["stack shop"] || !running["stack hosted"] {
		t.Fatalf("running %v", running)
	}
	if len(inv.Networks) != 1 || inv.Networks[0].Name != "backend" || inv.Networks[0].Subnet != "172.30.0.0/16" || !inv.Networks[0].Attachable {
		t.Fatalf("networks %+v", inv.Networks)
	}
	if len(inv.Volumes) != 1 || inv.Volumes[0].Name != "data" || inv.Volumes[0].Options["type"] != "nfs" {
		t.Fatalf("volumes %+v", inv.Volumes)
	}
}

func TestPortainerAPI(t *testing.T) {
	webID, appID := strings.Repeat("1", 64), strings.Repeat("2", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "ptr_token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"Unauthorized","details":"invalid token"}`)
			return
		}
		reply := func(body string) { io.WriteString(w, body) }
		switch r.URL.Path {
		case "/api/endpoints":
			reply(`[{"Id":1,"Name":"local","Type":1,"URL":"unix:///var/run/docker.sock","GroupId":2,"TagIds":[5]},{"Id":2,"Name":"cluster","Type":6},{"Id":3,"Name":"edge","Type":4}]`)
		case "/api/tags":
			reply(`[{"ID":5,"Name":"prod"}]`)
		case "/api/endpoint_groups":
			reply(`[{"Id":1,"Name":"Unassigned"},{"Id":2,"Name":"Toronto"}]`)
		case "/api/registries":
			reply(`[{"Name":"Harbor","Type":3,"URL":"harbor.example.org","Authentication":true,"Username":"robot"},{"Name":"Public","Type":6,"URL":"docker.io","Authentication":false}]`)
		case "/api/users":
			reply(`[{"Username":"admin","Role":1},{"Username":"dev","Role":2}]`)
		case "/api/settings":
			reply(`{"AuthenticationMethod":3,"OAuthSettings":{"ClientID":"wmi","AuthorizationURI":"https://sso.example.org/auth"}}`)
		case "/api/stacks":
			reply(`[{"Id":1,"Name":"shop","Type":2,"EndpointId":1,"Status":1,"Env":[{"name":"MODE","value":"prod"}]},
 {"Id":2,"Name":"blog","Type":2,"EndpointId":1,"Status":2,"GitConfig":{"URL":"https://git.example.org/team/blog.git","ReferenceName":"refs/heads/release","ConfigFilePath":"deploy/compose.yml","Authentication":{"Username":"bot"}},"AutoUpdate":{"Interval":"5m"}},
 {"Id":3,"Name":"swarmy","Type":1,"EndpointId":1}]`)
		case "/api/stacks/1/file":
			reply(`{"StackFileContent":"services:\n  web:\n    image: nginx\n"}`)
		case "/api/custom_templates":
			reply(`[{"Id":1}]`)
		case "/api/endpoints/1/docker/networks":
			reply(`[{"Name":"bridge","Driver":"bridge"},{"Name":"shop_default","Driver":"bridge","Labels":{"com.docker.compose.network":"default"}},{"Name":"proxy","Driver":"bridge","Attachable":true,"IPAM":{"Config":[{"Subnet":"10.9.0.0/24","Gateway":"10.9.0.1"}]}}]`)
		case "/api/endpoints/1/docker/volumes":
			reply(`{"Volumes":[{"Name":"media","Driver":"local","Options":{"device":"/mnt/media"}},{"Name":"shop_data","Driver":"local","Labels":{"com.docker.compose.volume":"data"}},{"Name":"` + strings.Repeat("f", 64) + `","Driver":"local"}]}`)
		case "/api/endpoints/1/docker/containers/json":
			reply(`[{"Id":"` + webID + `","Labels":{}},{"Id":"` + appID + `","Labels":{"com.docker.compose.project":"shop"}},{"Id":"` + strings.Repeat("3", 64) + `","Labels":{"io.portainer.agent":"true"}}]`)
		case "/api/endpoints/1/docker/containers/" + webID + "/json":
			reply(`{"Name":"/web","Config":{"Image":"nginx:1","Env":["A=1"],"Cmd":["nginx"],"Labels":{"app":"web","org.opencontainers.image.title":"x"},"User":"101"},
 "HostConfig":{"RestartPolicy":{"Name":"unless-stopped"},"NetworkMode":"proxy","PortBindings":{"80/tcp":[{"HostIp":"","HostPort":"8080"}]},"Memory":268435456,"NanoCpus":1500000000,"CapAdd":["NET_ADMIN"],"LogConfig":{"Type":"json-file","Config":{"max-size":"10m"}}},
 "Mounts":[{"Type":"volume","Name":"media","Destination":"/media","RW":false},{"Type":"volume","Name":"` + strings.Repeat("e", 64) + `","Destination":"/cache","RW":true}],"State":{"Running":true}}`)
		case "/api/endpoints/3/docker/networks":
			w.WriteHeader(502)
			reply(`{"message":"edge agent unreachable"}`)
		default:
			w.WriteHeader(404)
			reply(`{"message":"not found"}`)
		}
	}))
	defer srv.Close()
	if _, err := (PortainerClient{HTTP: srv.Client(), Address: srv.URL, Token: "nope"}).Inventory(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid token") {
		t.Fatalf("bad token: %v", err)
	}
	inv, err := PortainerClient{HTTP: srv.Client(), Address: srv.URL, Token: "ptr_token"}.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(inv.Notes, "\n")
	if len(inv.Servers) != 3 || inv.Servers[1].Name != "edge" || inv.Servers[2].Kind != "docker" || !reflect.DeepEqual(inv.Servers[2].Tags, []string{"prod", "Toronto"}) || inv.Servers[0].Kind != "kubernetes" {
		t.Fatalf("servers %+v", inv.Servers)
	}
	if len(inv.Registries) != 1 || inv.Registries[0].Provider != "custom" || inv.Registries[0].Address != "harbor.example.org" {
		t.Fatalf("registries %+v", inv.Registries)
	}
	if len(inv.Users) != 2 || !inv.Users[0].Admin || inv.Users[1].Admin {
		t.Fatalf("users %+v", inv.Users)
	}
	if len(inv.Stacks) != 2 || inv.Stacks[1].EnvFile != "MODE=prod\n" || !inv.Stacks[1].Running || inv.Stacks[0].Running || inv.Stacks[0].File != "deploy/compose.yml" {
		t.Fatalf("stacks %+v", inv.Stacks)
	}
	if r := inv.Repositories[0]; r.Branch != "release" || r.Account != "git.example.org · bot" || r.Provider != "generic" {
		t.Fatalf("repo %+v", r)
	}
	if len(inv.Networks) != 1 || inv.Networks[0].Name != "proxy" || inv.Networks[0].Gateway != "10.9.0.1" {
		t.Fatalf("networks %+v", inv.Networks)
	}
	if len(inv.Volumes) != 1 || inv.Volumes[0].Options["device"] != "/mnt/media" {
		t.Fatalf("volumes %+v", inv.Volumes)
	}
	if len(inv.Containers) != 1 {
		t.Fatalf("containers %+v", inv.Containers)
	}
	c := inv.Containers[0]
	if c.Name != "web" || c.Network != "proxy" || c.Restart != "unless-stopped" || !c.Running || c.Labels["app"] != "web" || c.Labels["org.opencontainers.image.title"] != "" ||
		!reflect.DeepEqual(c.Ports, []ContainerPort{{8080, 80, "tcp", "0.0.0.0"}}) || !reflect.DeepEqual(c.Mounts, []ContainerMount{{"volume", "media", "/media", true}}) ||
		!reflect.DeepEqual(c.Args, []string{"--memory", "268435456", "--cpus", "1.5", "--cap-add", "NET_ADMIN", "--log-opt", "max-size=10m", "--user", "101"}) {
		t.Fatalf("container %+v", c)
	}
	for _, want := range []string{"swarmy is a Swarm stack", "Public has no credentials", "OAuth (client wmi", "1 Portainer custom template", "updates automatically from Git", "anonymous volume at /cache", "on edge could not be read"} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing note %q in\n%s", want, notes)
		}
	}
}
