package selfupgrade

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/containers"
)

func composeCore() Core {
	return Core{
		ID: strings.Repeat("a", 64), Name: "wemanageit-app-1",
		Env: []string{"DATABASE_HOST=/var/run/postgresql", "TLS=on"},
		Labels: map[string]string{
			composeProject: "wemanageit", composeService: "app", composeNumber: "1", composeOneoff: "False",
			composeWorkingDir: "/opt/wemanageit", composeConfigFiles: "/opt/wemanageit/compose.yaml", composeVersion: "2.29.1",
			"com.docker.compose.config-hash": "abc",
		},
		NetworkMode: "wemanageit_default",
		Networks:    []string{"wemanageit_runner", "wemanageit_default"},
	}
}

func TestPlanValkeyDecision(t *testing.T) {
	configured := composeCore()
	configured.Env = append(configured.Env, "VALKEY_ADDR=valkey:6379")
	if p, err := PlanValkey(configured); p != nil || err != nil {
		t.Errorf("VALKEY_ADDR set: %v %v", p, err)
	}
	byURL := composeCore()
	byURL.Env = append(byURL.Env, "VALKEY_URL=valkeys://cache:6380")
	if p, err := PlanValkey(byURL); p != nil || err != nil {
		t.Errorf("VALKEY_URL set: %v %v", p, err)
	}
	empty := composeCore()
	empty.Env = append(empty.Env, "VALKEY_ADDR=")
	if p, err := PlanValkey(empty); p == nil || err != nil {
		t.Errorf("empty VALKEY_ADDR should plan: %v %v", p, err)
	}

	refused := map[string]func(*Core){
		"Swarm":      func(c *Core) { c.Labels["com.docker.swarm.service.id"] = "x" },
		"Stack":      func(c *Core) { c.Labels["com.docker.stack.namespace"] = "wmi" },
		"Kubernetes": func(c *Core) { c.Env = append(c.Env, "KUBERNETES_SERVICE_HOST=10.0.0.1") },
		"Pod label":  func(c *Core) { c.Labels["io.kubernetes.pod.name"] = "core-0" },
		"host":       func(c *Core) { c.NetworkMode, c.Networks = "host", []string{"host"} },
		"container":  func(c *Core) { c.NetworkMode = "container:abc" },
		"bridge":     func(c *Core) { c.NetworkMode, c.Networks = "default", []string{"bridge"} },
	}
	for name, change := range refused {
		c := composeCore()
		change(&c)
		p, err := PlanValkey(c)
		if p != nil || err == nil || !strings.Contains(err.Error(), "Core was not changed") || !strings.Contains(err.Error(), "docs/UPGRADES.md") {
			t.Errorf("%s: %v %v", name, p, err)
		}
	}
}

func TestPlanValkeyNamesAndLabels(t *testing.T) {
	p, err := PlanValkey(composeCore())
	if err != nil {
		t.Fatal(err)
	}
	if p.Container != "wemanageit-valkey-1" || p.Volume != "wemanageit_wmi-valkey-secret" || p.Project != "wemanageit" || p.ConfigFiles != "/opt/wemanageit/compose.yaml" {
		t.Errorf("plan %+v", p)
	}
	if len(p.Networks) != 1 || p.Networks[0] != "wemanageit_default" {
		t.Errorf("networks %v: only the project's default network, as in compose.yaml", p.Networks)
	}
	for k, want := range map[string]string{composeProject: "wemanageit", composeService: "valkey", composeNumber: "1", composeOneoff: "False",
		composeWorkingDir: "/opt/wemanageit", composeConfigFiles: "/opt/wemanageit/compose.yaml", composeVersion: "2.29.1", LabelValkey: "server"} {
		if p.Labels[k] != want {
			t.Errorf("label %s = %q, want %q", k, p.Labels[k], want)
		}
	}
	// No config hash: Compose recreates the container from the file's
	// valkey service instead of keeping this one.
	if _, ok := p.Labels["com.docker.compose.config-hash"]; ok {
		t.Error("config hash copied")
	}

	v1 := composeCore()
	v1.Name = "wemanageit_app_1"
	if p, _ := PlanValkey(v1); p.Container != "wemanageit_valkey_1" {
		t.Errorf("Compose v1 name %q", p.Container)
	}

	plain := Core{ID: strings.Repeat("b", 64), Name: "core", Labels: map[string]string{}, NetworkMode: "wmi", Networks: []string{"wmi", "proxy"}}
	p, err = PlanValkey(plain)
	if err != nil || p.Container != "wmi-valkey" || p.Volume != "wmi-valkey-secret" || p.Project != "" || len(p.Networks) != 2 {
		t.Fatalf("plain Docker: %+v %v", p, err)
	}
	if _, ok := p.Labels[composeProject]; ok {
		t.Error("Compose labels outside Compose")
	}
	add := p.Additions()
	env := strings.Join(add.Env, " ")
	if !strings.Contains(env, "VALKEY_ADDR=wmi-valkey:6379") || !strings.Contains(env, "VALKEY_PASSWORD_FILE="+ValkeyPasswordFile) || !strings.Contains(env, ValkeyMarker+"=wmi-valkey") {
		t.Errorf("additions %v", add.Env)
	}
	if add.Mounts[0]["Source"] != "wmi-valkey-secret" || add.Mounts[0]["ReadOnly"] != true {
		t.Errorf("mount %v", add.Mounts)
	}
}

// The Valkey the upgrade adds runs what the Compose files' valkey service
// runs, with the password read from the upgrade's volume.
func TestValkeyMatchesCompose(t *testing.T) {
	for _, file := range []string{"compose.yaml", "compose.backup.yaml", "compose.observe.yaml", "compose.status.yaml", "compose.vulnerabilities.yaml"} {
		b, err := os.ReadFile("../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.Contains(s, "image: "+ValkeyImage+"\n") {
			t.Errorf("%s: valkey image is not %s", file, ValkeyImage)
		}
		m := regexp.MustCompile(`command: \["sh", "-c", "(umask 077 && printf[^\n]*noeviction)"\]`).FindStringSubmatch(s)
		if m == nil {
			t.Fatalf("%s: no valkey command", file)
		}
		var command string
		if err = json.Unmarshal([]byte(`"`+m[1]+`"`), &command); err != nil {
			t.Fatal(err)
		}
		command = strings.NewReplacer("$$", "$", "/run/secrets/valkey_password", ValkeyPasswordFile, "${VALKEY_MEMORY:-256mb}", valkeyMemory).Replace(command)
		if command != valkeyCommand[2] {
			t.Errorf("%s: command\n%s\nwant\n%s", file, command, valkeyCommand[2])
		}
	}
}

// The image smoke test (scripts/smoke-image.sh), which the release job runs
// before publishing, starts Core with the same Valkey.
func TestSmokeImageStartsValkey(t *testing.T) {
	b, err := os.ReadFile("../../scripts/smoke-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"valkey_image=" + ValkeyImage + "\n", "--maxmemory-policy noeviction", "-e VALKEY_ADDR=", "-e VALKEY_PASSWORD_FILE="} {
		if !strings.Contains(s, want) {
			t.Errorf("scripts/smoke-image.sh lacks %q", want)
		}
	}
}

// fakeDocker is a small stateful Docker engine: containers by ID and name,
// volumes, images and the file archive API.
type fakeDocker struct {
	mu         sync.Mutex
	t          *testing.T
	containers map[string]*fakeContainer
	volumes    map[string]string // volume → password ("" when none)
	images     map[string]bool
	calls      []string
	bodies     []string
	pullFails  bool
	newCore    string // health the replacement Core reports
	n          int
}

type fakeContainer struct {
	ID, Name, Image string
	Env             []string
	Labels          map[string]string
	Mounts          []map[string]any
	Networks        map[string][]string
	Running         bool
	Health          string
}

func newFake(t *testing.T, core Core) *fakeDocker {
	f := &fakeDocker{t: t, containers: map[string]*fakeContainer{}, volumes: map[string]string{}, images: map[string]bool{}, newCore: "healthy"}
	c := &fakeContainer{ID: core.ID, Name: core.Name, Image: "registry.example/wmi/server:latest", Env: core.Env, Labels: core.Labels, Networks: map[string][]string{}, Running: true, Health: "healthy"}
	for _, n := range core.Networks {
		c.Networks[n] = []string{"app"}
	}
	f.containers[c.ID] = c
	return f
}

func (f *fakeDocker) find(ref string) *fakeContainer {
	if c, ok := f.containers[ref]; ok {
		return c
	}
	for _, c := range f.containers {
		if c.Name == ref {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) byName(name string) *fakeContainer {
	for _, c := range f.containers {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	f.calls = append(f.calls, r.Method+" "+path)
	if r.Header.Get("Content-Type") != "application/x-tar" {
		f.bodies = append(f.bodies, string(body))
	}
	notFound := func() { w.WriteHeader(404); _, _ = w.Write([]byte(`{"message":"No such object"}`)) }
	switch {
	case r.Method == "GET" && strings.HasPrefix(path, "/images/"):
		ref := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		if ref == ValkeyImage && !f.images[ref] {
			notFound()
			return
		}
		_, _ = w.Write([]byte(`{"Id":"sha256:img","Config":{}}`))
	case r.Method == "POST" && path == "/images/create":
		if f.pullFails {
			_, _ = w.Write([]byte(`{"error":"network unreachable"}` + "\n"))
			return
		}
		f.images[r.URL.Query().Get("fromImage")] = true
		_, _ = w.Write([]byte(`{"status":"Downloaded newer image"}` + "\n"))
	case strings.HasPrefix(path, "/volumes/"):
		if r.Method == "POST" {
			var in struct{ Name string }
			_ = json.Unmarshal(body, &in)
			f.volumes[in.Name] = ""
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if _, ok := f.volumes[strings.TrimPrefix(path, "/volumes/")]; !ok {
			notFound()
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case r.Method == "POST" && path == "/containers/create":
		var in struct {
			Image, Name string
			Env         []string
			Labels      map[string]string
			HostConfig  struct {
				NetworkMode string
				Mounts      []map[string]any
			}
			NetworkingConfig struct {
				EndpointsConfig map[string]struct{ Aliases []string }
			}
		}
		_ = json.Unmarshal(body, &in)
		name := r.URL.Query().Get("name")
		if name != "" && f.byName(name) != nil {
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"message":"Conflict"}`))
			return
		}
		f.n++
		c := &fakeContainer{ID: fmt.Sprintf("%064x", f.n), Name: name, Image: in.Image, Env: in.Env, Labels: in.Labels, Mounts: in.HostConfig.Mounts, Networks: map[string][]string{}}
		if c.Name == "" {
			c.Name = "anonymous" + c.ID[:6]
		}
		for n, ep := range in.NetworkingConfig.EndpointsConfig {
			c.Networks[n] = ep.Aliases
		}
		f.containers[c.ID] = c
		_, _ = w.Write([]byte(`{"Id":"` + c.ID + `"}`))
	case strings.HasPrefix(path, "/networks/") && strings.HasSuffix(path, "/connect"):
		var in struct {
			Container      string
			EndpointConfig struct{ Aliases []string }
		}
		_ = json.Unmarshal(body, &in)
		f.find(in.Container).Networks[strings.TrimSuffix(strings.TrimPrefix(path, "/networks/"), "/connect")] = in.EndpointConfig.Aliases
	case strings.HasPrefix(path, "/containers/"):
		rest := strings.TrimPrefix(path, "/containers/")
		ref, op, _ := strings.Cut(rest, "/")
		c := f.find(ref)
		if c == nil {
			notFound()
			return
		}
		switch {
		case r.Method == "GET" && op == "json":
			networks := map[string]any{}
			for n, a := range c.Networks {
				networks[n] = map[string]any{"Aliases": a}
			}
			state := map[string]any{"Running": c.Running, "Status": map[bool]string{true: "running", false: "exited"}[c.Running]}
			if c.Running && c.Health != "" {
				state["Health"] = map[string]string{"Status": c.Health}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Id": c.ID, "Name": "/" + c.Name, "Image": "sha256:old",
				"Config": map[string]any{"Image": c.Image, "Env": c.Env, "Labels": c.Labels}, "HostConfig": map[string]any{"NetworkMode": "default", "RestartPolicy": map[string]any{"Name": "unless-stopped"}},
				"NetworkSettings": map[string]any{"Networks": networks}, "State": state})
		case op == "start":
			c.Running = true
			switch {
			case c.Labels[LabelValkey] == "server":
				c.Health = "healthy"
			case c.Image != ValkeyImage:
				if c.ID != strings.Repeat("a", 64) {
					c.Health = f.newCore
				}
			}
		case op == "stop":
			c.Running = false
		case op == "rename":
			c.Name = r.URL.Query().Get("name")
		case r.Method == "DELETE":
			delete(f.containers, c.ID)
		case op == "archive" && r.Method == "HEAD":
			if f.volumes[volumeOf(c)] == "" {
				notFound()
			}
		case op == "archive" && r.Method == "PUT":
			tr := tar.NewReader(bytes.NewReader(body))
			h, err := tr.Next()
			if err != nil || h.Name != "password" || h.Mode != 0o400 {
				f.t.Errorf("archive header %+v %v", h, err)
			}
			b, _ := io.ReadAll(tr)
			f.volumes[volumeOf(c)] = string(b)
		}
	}
}

func volumeOf(c *fakeContainer) string {
	for _, m := range c.Mounts {
		if m["Target"] == ValkeySecretDir {
			s, _ := m["Source"].(string)
			return s
		}
	}
	return ""
}

func run(t *testing.T, f *fakeDocker) (string, error) {
	t.Helper()
	srv := httptest.NewServer(f)
	defer srv.Close()
	Settle, poll, SteadyFor, HealthTimeout, ValkeyTimeout = 0, time.Millisecond, time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	isServerBinary = true
	defer func() { isServerBinary = false }()
	var out bytes.Buffer
	err := Run(context.Background(), &containers.Engine{HTTP: srv.Client(), Base: srv.URL}, strings.Repeat("a", 64), "registry.example/wmi/server:latest", &out)
	return out.String(), err
}

func (f *fakeDocker) called(prefix string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestUpgradeAddsValkey(t *testing.T) {
	f := newFake(t, composeCore())
	out, err := run(t, f)
	if err != nil {
		t.Fatal(err, out)
	}
	v := f.byName("wemanageit-valkey-1")
	if v == nil || !v.Running || v.Labels[composeService] != "valkey" || v.Image != ValkeyImage {
		t.Fatalf("Valkey container %+v", v)
	}
	if aliases := v.Networks["wemanageit_default"]; len(aliases) != 1 || aliases[0] != "valkey" || len(v.Networks) != 1 {
		t.Errorf("Valkey networks %v", v.Networks)
	}
	password := f.volumes["wemanageit_wmi-valkey-secret"]
	if len(password) != 64 {
		t.Fatalf("password of %d characters", len(password))
	}
	core := f.byName("wemanageit-app-1")
	if core == nil || core.ID == strings.Repeat("a", 64) || !core.Running {
		t.Fatalf("new Core %+v", core)
	}
	env := strings.Join(core.Env, " ")
	for _, want := range []string{"DATABASE_HOST=/var/run/postgresql", "VALKEY_ADDR=wemanageit-valkey-1:6379", "VALKEY_PASSWORD_FILE=" + ValkeyPasswordFile, ValkeyMarker + "=wemanageit-valkey-1"} {
		if !strings.Contains(env, want) {
			t.Errorf("new Core env lacks %s: %v", want, core.Env)
		}
	}
	if volumeOf(core) != "wemanageit_wmi-valkey-secret" {
		t.Errorf("new Core mounts %v", core.Mounts)
	}
	// The password never appears in output, requests other than the
	// archive, or any container's environment and labels.
	for _, s := range append([]string{out}, f.bodies...) {
		if strings.Contains(s, password) {
			t.Fatalf("password leaked: %s", s)
		}
	}
	for _, c := range f.containers {
		if strings.Contains(fmt.Sprint(c.Env, c.Labels), password) {
			t.Fatal("password in a container's configuration")
		}
		if c.Labels[LabelValkey] == "init" {
			t.Error("the password container was not removed")
		}
	}
	// Valkey was healthy before Core was touched.
	healthy, swapped := strings.Index(out, "is healthy"), strings.Index(out, "Replacing")
	if healthy < 0 || swapped < healthy {
		t.Errorf("order:\n%s", out)
	}
	if !strings.Contains(out, "/opt/wemanageit/compose.yaml does not have the valkey service") {
		t.Errorf("no Compose follow-up:\n%s", out)
	}

	// A second upgrade: Core now names Valkey, so nothing more is added.
	f2 := f
	f2.calls = nil
	core.ID = strings.Repeat("a", 64)
	delete(f2.containers, findID(f2, "wemanageit-app-1"))
	f2.containers[core.ID] = core
	out, err = run(t, f2)
	if err != nil {
		t.Fatal(err, out)
	}
	if f2.called("POST /containers/create") != 1 || f2.called("POST /volumes/create") != 0 || f2.called("PUT ") != 0 || strings.Contains(out, "Valkey") {
		t.Errorf("second upgrade changed Valkey: %v\n%s", f2.calls, out)
	}
}

func findID(f *fakeDocker, name string) string {
	if c := f.byName(name); c != nil {
		return c.ID
	}
	return ""
}

// A retry after a rollback reuses the container and password it left.
func TestUpgradeReusesValkeyAfterRollback(t *testing.T) {
	f := newFake(t, composeCore())
	f.newCore = "unhealthy"
	out, err := run(t, f)
	if err == nil || !strings.Contains(err.Error(), "previous version was restored") {
		t.Fatalf("want rollback, got %v\n%s", err, out)
	}
	old := f.containers[strings.Repeat("a", 64)]
	if old == nil || old.Name != "wemanageit-app-1" || !old.Running || strings.Contains(strings.Join(old.Env, " "), "VALKEY") {
		t.Fatalf("old Core not restored as it was: %+v", old)
	}
	if !strings.Contains(out, "were left in place") || f.byName("wemanageit-valkey-1") == nil {
		t.Errorf("Valkey should stay and the log say so:\n%s", out)
	}
	password := f.volumes["wemanageit_wmi-valkey-secret"]

	f.calls, f.newCore = nil, "healthy"
	out, err = run(t, f)
	if err != nil {
		t.Fatal(err, out)
	}
	if f.called("POST /volumes/create") != 0 || f.called("PUT ") != 0 || f.called("POST /images/create") != 0 || f.called("POST /containers/create") != 1 {
		t.Errorf("retry recreated Valkey: %v", f.calls)
	}
	if f.volumes["wemanageit_wmi-valkey-secret"] != password || !strings.Contains(out, "Reusing the Valkey container") {
		t.Errorf("password changed or not reused:\n%s", out)
	}
}

// When Valkey cannot be added, Core is not touched.
func TestUpgradeStopsBeforeCoreWhenValkeyFails(t *testing.T) {
	f := newFake(t, composeCore())
	f.pullFails = true
	out, err := run(t, f)
	if err == nil || !strings.Contains(err.Error(), "Core was not changed") || !strings.Contains(err.Error(), "docs/UPGRADES.md") || strings.Contains(err.Error(), "previous version was restored") {
		t.Fatalf("error %v", err)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "POST /containers/"+strings.Repeat("a", 64)) || strings.HasPrefix(c, "DELETE /containers/"+strings.Repeat("a", 64)) {
			t.Fatalf("Core was touched: %s\n%s", c, out)
		}
	}
	if f.called("POST /containers/create") != 0 {
		t.Errorf("created containers: %v", f.calls)
	}

	// A container of the same name that the upgrade did not add.
	f = newFake(t, composeCore())
	f.containers["x"] = &fakeContainer{ID: "x", Name: "wemanageit-valkey-1", Labels: map[string]string{}, Networks: map[string][]string{}}
	if _, err = run(t, f); err == nil || !strings.Contains(err.Error(), "was not added by an upgrade") {
		t.Fatalf("foreign container: %v", err)
	}

	// Swarm: refused up front.
	c := composeCore()
	c.Labels["com.docker.swarm.service.id"] = "svc"
	f = newFake(t, c)
	if _, err = run(t, f); err == nil || !strings.Contains(err.Error(), "Swarm") || len(f.calls) != 1 {
		t.Fatalf("Swarm: %v %v", err, f.calls)
	}
}

// The agent's helper never adds Valkey.
func TestAgentHelperIgnoresValkey(t *testing.T) {
	p, add, err := prepareValkey(context.Background(), nil, "x", io.Discard)
	if p != nil || err != nil || len(add.Env) != 0 {
		t.Fatal(p, add, err)
	}
}
