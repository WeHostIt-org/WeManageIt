package migrate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/modules/gitops"
)

// valid checks that the output is accepted by the Resource Sync parser.
func valid(t *testing.T, r Result, source string) string {
	t.Helper()
	out, err := Encode(r.Document, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gitops.Parse([]gitops.File{{Path: "import.toml", Content: out}}); err != nil {
		t.Fatalf("output rejected by the Resource Sync parser: %v\n%s", err, out)
	}
	return out
}

func notes(r Result) string { return strings.Join(r.Notes, "\n") }

const komodo = `
[[server]]
name = "server-01"
[server.config]
address = "https://10.0.0.5:8120"

[[stack]]
name = "Web App"
[stack.config]
server = "server-01"
file_contents = """
services:
  web:
    image: nginx:alpine
"""
environment = "MODE=prod"

[[stack]]
name = "monitoring"
[stack.config]
server = "server-02"
git_provider = "git.example.org"
git_account = "ops-bot"
repo = "ops/monitoring"
branch = "stable"
run_directory = "compose"
file_paths = ["base.yaml", "override.yaml"]

[[stack]]
name = "orphan"
[stack.config]
file_contents = "services: {}"

[[deployment]]
name = "db"
[deployment.config]
server = "server-01"
image = { type = "Image", params = { image = "postgres:16" } }
restart = "unless-stopped"
network = "bridge"
ports = """
127.0.0.1:5432:5432
8125:8125/udp
bogus
"""
volumes = "pgdata:/var/lib/postgresql/data, /srv/backup:/backup:ro"
environment = """
# comment
POSTGRES_DB=app
"""
labels = "team=data"
command = "postgres -c max_connections=200"

[[deployment]]
name = "builder-app"
[deployment.config]
server = "server-01"
image = { type = "Build", params = { build = "app-build" } }

[[repo]]
name = "scripts"
[repo.config]
server = "server-01"
repo = "ops/scripts"
on_pull = { command = "make install" }

[[variable]]
name = "TOKEN"
value = "secret"
is_secret = true

[[procedure]]
name = "nightly"

[[alerter]]
name = "slack"
`

func TestKomodo(t *testing.T) {
	r, err := Komodo(map[string][]byte{"komodo.toml": []byte(komodo)}, map[string]string{"server-01": "production"})
	if err != nil {
		t.Fatal(err)
	}
	out := valid(t, r, "Komodo")
	d := r.Document
	if len(d.Stacks) != 2 || d.Stacks[0].Name != "web-app" || d.Stacks[0].Environment != "production" || !strings.Contains(d.Stacks[0].Compose, "nginx:alpine") {
		t.Fatalf("inline stack %+v", d.Stacks)
	}
	if s := d.Stacks[1]; s.Environment != "server-02" || s.Repository != "monitoring" || s.File != "compose/base.yaml" {
		t.Fatalf("git stack %+v", s)
	}
	repos := map[string]Repository{}
	for _, repo := range d.Repositories {
		repos[repo.Name] = repo
	}
	if m, sc := repos["monitoring"], repos["scripts"]; len(repos) != 2 || m.URL != "https://git.example.org/ops/monitoring.git" || m.Provider != "generic" || m.Account != "ops-bot" || m.Branch != "stable" || sc.URL != "https://github.com/ops/scripts.git" || sc.Provider != "github" {
		t.Fatalf("repositories %+v", d.Repositories)
	}
	if len(d.Deployments) != 1 {
		t.Fatalf("deployments %+v", d.Deployments)
	}
	db := d.Deployments[0]
	if db.Image != "postgres:16" || db.Restart != "unless-stopped" || db.Network != "bridge" || len(db.Ports) != 2 || db.Ports[0].Bind != "127.0.0.1" || db.Ports[1].Protocol != "udp" ||
		len(db.Mounts) != 2 || db.Mounts[1].Type != "bind" || !db.Mounts[1].ReadOnly || strings.Join(db.Env, ",") != "POSTGRES_DB=app" || db.Labels["team"] != "data" || strings.Join(db.Command, " ") != "postgres -c max_connections=200" {
		t.Fatalf("deployment %+v", db)
	}
	for _, want := range []string{
		`stack "Web App" is named "web-app"`,
		"stack web-app has environment variables",
		"combines 2 Compose files",
		"stack orphan has no server",
		`port "bogus" was not understood`,
		"builder-app runs an image built by Komodo",
		"create a checkout of it on production under Checkouts with on-pull: make install",
		"variable TOKEN is secret",
		`Git account "ops-bot"`,
		"server server-01: install the WeManageIt agent",
		"1 procedure resource(s)",
		"1 alerter resource(s)",
	} {
		if !strings.Contains(notes(r), want) {
			t.Fatalf("notes lack %q:\n%s", want, notes(r))
		}
	}
	if strings.Contains(out, "secret") && !strings.Contains(out, "TOKEN") {
		t.Fatal("secret value written")
	}
	if strings.Contains(out, `value = "secret"`) {
		t.Fatal("variable value copied")
	}
	if _, err := Komodo(map[string][]byte{"bad.toml": []byte("[[stack]\n")}, nil); err == nil {
		t.Fatal("invalid TOML accepted")
	}
}

func TestPortainer(t *testing.T) {
	portainer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "ptr_token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"Unauthorized","details":"A valid authorisation token is missing"}`)
			return
		}
		switch r.URL.Path {
		case "/api/endpoints":
			fmt.Fprint(w, `[{"Id":1,"Name":"local","Type":1},{"Id":2,"Name":"edge-02","Type":4}]`)
		case "/api/stacks":
			fmt.Fprint(w, `[
{"Id":10,"Name":"shop","Type":2,"EndpointId":1,"Status":1,"Env":[{"name":"API_KEY","value":"x"}]},
{"Id":11,"Name":"Blog","Type":2,"EndpointId":2,"Status":2,"GitConfig":{"URL":"https://github.com/acme/blog.git","ReferenceName":"refs/heads/release","ConfigFilePath":"deploy/compose.yml","Authentication":{"Username":"bot"}}},
{"Id":12,"Name":"swarm-app","Type":1,"EndpointId":1},
{"Id":13,"Name":"k8s-app","Type":3,"EndpointId":1}]`)
		case "/api/stacks/10/file":
			fmt.Fprint(w, `{"StackFileContent":"services:\n  shop:\n    image: shop:1\n"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer portainer.Close()
	r, err := Portainer(context.Background(), portainer.Client(), portainer.URL+"/", "ptr_token", map[string]string{"local": "production"})
	if err != nil {
		t.Fatal(err)
	}
	valid(t, r, "Portainer")
	d := r.Document
	if len(d.Stacks) != 2 || d.Stacks[0].Name != "blog" || d.Stacks[1].Name != "shop" {
		t.Fatalf("stacks %+v", d.Stacks)
	}
	blog, shop := d.Stacks[0], d.Stacks[1]
	if blog.Environment != "edge-02" || blog.Deploy == nil || *blog.Deploy || blog.Repository != "blog" || blog.File != "deploy/compose.yml" || d.Repositories[0].Branch != "release" || d.Repositories[0].Account != "github.com" {
		t.Fatalf("blog %+v %+v", blog, d.Repositories)
	}
	if shop.Environment != "production" || shop.Deploy != nil || !strings.Contains(shop.Compose, "shop:1") {
		t.Fatalf("shop %+v", shop)
	}
	for _, want := range []string{"swarm-app is a Swarm stack", "k8s-app is a Kubernetes stack", "stack shop sets API_KEY", `connect it to WeManageIt as the environment "production"`} {
		if !strings.Contains(notes(r), want) {
			t.Fatalf("notes lack %q:\n%s", want, notes(r))
		}
	}
	if strings.Contains(notes(r), `"x"`) {
		t.Fatal("variable value reported")
	}
	if _, err := Portainer(context.Background(), portainer.Client(), portainer.URL, "wrong", nil); err == nil || !strings.Contains(err.Error(), "authorisation token is missing") {
		t.Fatalf("bad token: %v", err)
	}
	if _, err := Portainer(context.Background(), portainer.Client(), "ftp://x", "t", nil); err == nil {
		t.Fatal("bad address accepted")
	}
}
