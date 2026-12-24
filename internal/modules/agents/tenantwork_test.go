package agents

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// queued counts the tasks waiting for or delivered to agents: the fake
// agent's record of what Core sent.
func (m *Module) pending() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tasks)
}

const tenantA, tenantB tenant.ID = 7, 8

// tenantHarness enrols four servers: one shared with every tenant, one
// dedicated to tenant A, one the platform keeps, and one shared whose agent
// predates tenant work.
type tenantHarness struct {
	m                         *Module
	mux                       *http.ServeMux
	shared, dedicated, closed agentprotocol.Identity
	old                       agentprotocol.Identity
	sharedKey                 ed25519.PrivateKey
}

func newTenantHarness(t *testing.T) *tenantHarness {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	h := &tenantHarness{m: m, mux: mux}
	var dedicatedKey, closedKey, oldKey ed25519.PrivateKey
	h.shared, h.sharedKey = enroll(t, mux, token, "shared")
	h.dedicated, dedicatedKey = enroll(t, mux, token, "dedicated-a")
	h.closed, closedKey = enroll(t, mux, token, "platform-only")
	h.old, oldKey = enroll(t, mux, token, "old-agent")
	saved := agentprotocol.Tenancy
	t.Cleanup(func() { agentprotocol.Tenancy = saved })
	agentprotocol.Tenancy = strconv.Itoa(workload.Version)
	for _, a := range []struct {
		id  agentprotocol.Identity
		key ed25519.PrivateKey
	}{{h.shared, h.sharedKey}, {h.dedicated, dedicatedKey}, {h.closed, closedKey}} {
		signed(t, mux, a.id, a.key, "lease", map[string]string{"ID": "missing"}, 410)
	}
	// The old agent enforces the policy before this one.
	agentprotocol.Tenancy = strconv.Itoa(workload.Version - 1)
	signed(t, mux, h.old, oldKey, "lease", map[string]string{"ID": "missing"}, 410)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS tenant_nodes(environment_id uuid PRIMARY KEY,mode text NOT NULL,tenant_id bigint,version integer NOT NULL DEFAULT 1,changed_at timestamptz,changed_by text NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO tenant_nodes(environment_id,mode,tenant_id) VALUES($1,'shared',NULL),($2,'dedicated',7),($3,'shared',NULL)`, h.shared.ID, h.dedicated.ID, h.old.ID); err != nil {
		t.Fatal(err)
	}
	// The platform's tenants table, as much of it as the gate reads.
	if _, err := m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS tenants(id bigint PRIMARY KEY,status text NOT NULL DEFAULT 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO tenants(id) VALUES(1),(7),(8) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	return h
}

func as(t tenant.ID) context.Context { return tenant.With(context.Background(), t) }

// TestTenantWorkRefused: every forbidden command a hostile tenant could make
// a module send, through every helper that reaches an agent, is refused
// before it is queued: nothing reaches the agent.
func TestTenantWorkRefused(t *testing.T) {
	h := newTenantHarness(t)
	m := h.m
	limits := `"Memory":1000000,"NanoCpus":1000,"PidsLimit":10,"NetworkMode":"t7-net"`
	forbidden := map[string]agentprotocol.Task{
		"privileged":      {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{` + limits + `,"Privileged":true}}`)},
		"docker socket":   {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{` + limits + `,"Binds":["/var/run/docker.sock:/s"]}}`)},
		"host network":    {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{"Memory":1,"NanoCpus":1,"PidsLimit":1,"NetworkMode":"host"}}`)},
		"capabilities":    {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{` + limits + `,"CapAdd":["SYS_ADMIN"]}}`)},
		"devices":         {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{` + limits + `,"Devices":[{"PathOnHost":"/dev/kvm"}]}}`)},
		"no limits":       {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{"NetworkMode":"t7-net"}}`)},
		"other network":   {Kind: "docker", Method: "POST", Path: "/containers/create?name=x", Body: []byte(`{"Image":"a","HostConfig":{"Memory":1,"NanoCpus":1,"PidsLimit":1,"NetworkMode":"t8-net"}}`)},
		"node info":       {Kind: "docker", Method: "GET", Path: "/info"},
		"events":          {Kind: "docker", Method: "GET", Path: "/events"},
		"images":          {Kind: "docker", Method: "GET", Path: "/images/json"},
		"exec":            {Kind: "docker", Method: "POST", Path: "/containers/c/exec", Body: []byte(`{"Cmd":["sh"]}`)},
		"swarm":           {Kind: "docker", Method: "POST", Path: "/services/create", Body: []byte(`{}`)},
		"terminal":        {Kind: "terminal"},
		"host file":       {Kind: "host", Action: "read", Path: "etc/shadow"},
		"host script":     {Kind: agentprotocol.HostScriptTask},
		"backup":          {Kind: "backup"},
		"build":           {Kind: "build"},
		"git stack":       {Kind: "compose-tree-v3", Project: "app"},
		"bundle":          {Kind: "compose-v2", Project: "app", Definition: "services: {}"},
		"relay":           {Kind: "http", Method: "GET", Path: "http://169.254.169.254/"},
		"kubernetes":      {Kind: "kubernetes", Method: "GET", Path: "/api/v1/secrets"},
		"compose hostile": {Kind: "compose", Action: "deploy", Project: "app", Definition: "services:\n  x:\n    image: a\n    privileged: true\n    volumes: [\"/:/host\"]\n"},
		"compose extends": {Kind: "compose", Action: "deploy", Project: "app", Definition: "services:\n  x:\n    extends: {file: /etc/x.yml, service: y}\n"},
		"compose vars":    {Kind: "compose", Action: "deploy", Project: "app", Definition: "services:\n  x:\n    image: ${IMAGE}\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n"},
		"compose anchor":  {Kind: "compose", Action: "deploy", Project: "app", Definition: "x: &a {privileged: true}\nservices:\n  y:\n    <<: *a\n"},
		"other tenant":    {Kind: "docker", Method: "GET", Path: "/containers/json", Tenant: "8"},
	}
	for name, task := range forbidden {
		if _, err := m.start(as(tenantA), h.shared.ID, task); err == nil {
			t.Errorf("%s: Core queued a forbidden tenant task", name)
		}
		if n := m.pending(); n != 0 {
			t.Fatalf("%s: %d tasks reached the agent", name, n)
		}
	}
	// The helpers modules call all pass through the same gate.
	ctx := as(tenantA)
	if err := m.Compose(ctx, h.shared.ID, "deploy", "app", "services:\n  x:\n    image: a\n    privileged: true\n", nil); err == nil {
		t.Error("Compose sent a privileged service")
	}
	if err := m.ComposeV2(ctx, h.shared.ID, "deploy", "app", "services: {}", nil, nil); err == nil {
		t.Error("ComposeV2 sent a bundle for a tenant")
	}
	if _, err := m.Host(ctx, h.shared.ID, "read", "etc/shadow"); err == nil {
		t.Error("Host read the server for a tenant")
	}
	if _, err := m.Relay(ctx, h.shared.ID, "GET", "http://10.0.0.1/", nil, nil); err == nil {
		t.Error("Relay reached the server's network for a tenant")
	}
	if _, err := m.Stats(ctx, h.shared.ID); err == nil {
		t.Error("Stats read the server's usage for a tenant")
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://"+h.shared.ID+"/v1.45/containers/create?name=x", strings.NewReader(`{"Image":"a","HostConfig":{"Privileged":true}}`))
	if _, err := m.RoundTrip(req); err == nil {
		t.Error("the Docker proxy sent a privileged container")
	}
	if n := m.pending(); n != 0 {
		t.Fatalf("%d tasks reached the agent through the helpers", n)
	}
	// A platform context cannot send a task marked for a tenant.
	if _, err := m.start(context.Background(), h.shared.ID, agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json", Tenant: "7"}); err == nil {
		t.Fatal("a platform task marked for a tenant was queued")
	}
	// Snapshots are the whole server's: never served to a tenant.
	if _, ok := m.fromSnapshot(ctx, h.shared.ID, "docker", "/containers/json?all=true"); ok {
		t.Fatal("a snapshot answered a tenant")
	}
}

// TestTenantWorkServers: a server dedicated to tenant A, one the platform
// keeps and one that does not exist answer tenant B (and A, for the
// platform's) exactly alike; an agent that predates tenant work never
// receives it.
func TestTenantWorkServers(t *testing.T) {
	h := newTenantHarness(t)
	m := h.m
	list := agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json"}
	answers := map[string]error{}
	for name, c := range map[string]struct {
		t  tenant.ID
		id string
	}{
		"dedicated to another": {tenantB, h.dedicated.ID},
		"platform only":        {tenantA, h.closed.ID},
		"missing":              {tenantA, "00000000-0000-0000-0000-000000000000"},
		"malformed":            {tenantA, "x' OR true --"},
	} {
		_, err := m.start(as(c.t), c.id, list)
		if err == nil {
			t.Fatalf("%s: queued", name)
		}
		answers[name] = err
	}
	for name, err := range answers {
		if err.Error() != errNoServer.Error() {
			t.Fatalf("%s answered %q, not as a missing server", name, err)
		}
	}
	if _, err := m.start(as(tenantA), h.old.ID, list); !errors.Is(err, errOldAgent) {
		t.Fatalf("an older agent was offered tenant work: %v", err)
	}
	if m.pending() != 0 {
		t.Fatal("a refused task reached an agent")
	}
	// The dedicated server takes its own tenant's work.
	p, err := m.start(as(tenantA), h.dedicated.ID, list)
	if err != nil {
		t.Fatalf("dedicated server refused its tenant: %v", err)
	}
	if p.task.Tenant != "7" || !strings.Contains(p.task.Path, "io.wemanageit.tenant%3D7") {
		t.Fatalf("task not prepared for the tenant: %+v", p.task)
	}
	p.cancel()
	// An archived tenant's work is refused whatever asks for it, on every
	// server, before anything is queued.
	if _, err := m.DB.Exec(context.Background(), `UPDATE tenants SET status='archived' WHERE id=7`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{h.dedicated.ID, h.shared.ID} {
		if _, err := m.start(as(tenantA), id, list); !errors.Is(err, errArchived) {
			t.Fatalf("an archived tenant's task was not refused: %v", err)
		}
		if err := m.TenantNode(context.Background(), id, tenantA); !errors.Is(err, errArchived) {
			t.Fatalf("the tenant gate let an archived tenant through: %v", err)
		}
	}
	if m.pending() != 0 {
		t.Fatal("an archived tenant's task reached an agent")
	}
}

// TestTenantWorkDelivered: an allowed tenant task reaches the agent signed
// with its tenant, named and labelled by Core, and a host port another
// tenant publishes is refused after Core asks the agent.
func TestTenantWorkDelivered(t *testing.T) {
	h := newTenantHarness(t)
	m := h.m
	// The shared server's agent keeps saying it enforces the policy (an
	// agent that stops saying so stops receiving tenant work).
	agentprotocol.Tenancy = strconv.Itoa(workload.Version)
	ctx, cancel := context.WithTimeout(as(tenantA), 10*time.Second)
	defer cancel()
	body := `{"Image":"nginx","HostConfig":{"Memory":1000000,"NanoCpus":1000,"PidsLimit":10,"NetworkMode":"t7-net"}}`
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://"+h.shared.ID+"/v1.45/containers/create?name=web", strings.NewReader(body))
	done := make(chan error, 1)
	go func() {
		res, err := m.RoundTrip(req)
		if err == nil {
			res.Body.Close()
		}
		done <- err
	}()
	var task agentprotocol.Task
	if err := json.Unmarshal(signed(t, h.mux, h.shared, h.sharedKey, "poll", nil, 200), &task); err != nil {
		t.Fatal(err)
	}
	if task.Tenant != "7" || !strings.Contains(task.Path, "name=t7-web") || !strings.Contains(string(task.Body), `"io.wemanageit.tenant":"7"`) {
		t.Fatalf("delivered task not prepared: %s %s %s", task.Tenant, task.Path, task.Body)
	}
	pub, _ := base64.StdEncoding.DecodeString(m.TaskKey())
	if err := agentprotocol.VerifyTask(h.shared.ID, task, ed25519.PublicKey(pub), time.Now()); err != nil {
		t.Fatalf("tenant task does not verify: %v", err)
	}
	stripped := task
	stripped.Tenant = ""
	if agentprotocol.VerifyTask(h.shared.ID, stripped, ed25519.PublicKey(pub), time.Now()) == nil {
		t.Fatal("the tenant can be stripped from a delivered task")
	}
	if _, err := workload.Check(task); err != nil {
		t.Fatalf("the agent's check refuses what Core sent: %v", err)
	}
	signed(t, h.mux, h.shared, h.sharedKey, "result", agentprotocol.Result{ID: task.ID, Status: 201, Body: []byte(`{}`), Done: true}, 200)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// The operator's deploy policies see the prepared task and can refuse it.
	m.TenantRules = func(_ context.Context, id string, t tenant.ID, task agentprotocol.Task) error {
		if id != h.shared.ID || t != tenantA || !strings.Contains(task.Path, "name=t7-web") {
			return errors.New("not the prepared task")
		}
		return &workload.Refused{What: "an image without a version"}
	}
	if _, err := m.start(ctx, h.shared.ID, agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/create?name=web", Body: []byte(body)}); !workload.IsRefused(err) || !strings.Contains(err.Error(), "an image without a version") {
		t.Fatalf("deploy policies were not asked: %v", err)
	}

	// The supply chain rules come after them: not asked once the policies
	// refuse, able to refuse by themselves, and able to pin the image, but
	// not to turn the task into something the workload policy refuses.
	create := agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/create?name=web", Body: []byte(body)}
	asked, become := 0, ""
	m.TenantAdmit = func(_ context.Context, id string, t tenant.ID, task agentprotocol.Task) (agentprotocol.Task, error) {
		asked++
		if id != h.shared.ID || t != tenantA || !strings.Contains(task.Path, "name=t7-web") {
			return task, errors.New("not the prepared task")
		}
		if become == "" {
			return task, &workload.Refused{What: "an unsigned image"}
		}
		task.Body = []byte(strings.Replace(string(task.Body), `"nginx"`, become, 1))
		return task, nil
	}
	if _, err := m.start(ctx, h.shared.ID, create); err == nil || asked != 0 {
		t.Fatalf("the supply chain rules replaced the deploy policies: asked %d, %v", asked, err)
	}
	m.TenantRules = func(context.Context, string, tenant.ID, agentprotocol.Task) error { return nil }
	if _, err := m.start(ctx, h.shared.ID, create); !workload.IsRefused(err) || !strings.Contains(err.Error(), "an unsigned image") || asked != 1 {
		t.Fatalf("the supply chain rules were not asked: asked %d, %v", asked, err)
	}
	become = `"sha256:checked"`
	if sent, err := m.tenantTask(ctx, h.shared.ID, tenantA, create); err != nil || !strings.Contains(string(sent.Body), become) {
		t.Fatalf("the pinned image was not sent: %v %s", err, sent.Body)
	}
	become = `"nginx","HostConfig":{"Privileged":true}`
	if _, err := m.tenantTask(ctx, h.shared.ID, tenantA, create); err == nil {
		t.Fatal("a task changed after the check was not checked again")
	}
	m.TenantRules, m.TenantAdmit = nil, nil

	// A port another tenant publishes: Core asks the agent (as the
	// platform), then refuses without sending the create.
	withPort := `{"Image":"nginx","HostConfig":{"Memory":1000000,"NanoCpus":1000,"PidsLimit":10,"NetworkMode":"t7-net","PortBindings":{"80/tcp":[{"HostPort":"8080"}]}}}`
	go func() {
		_, err := m.start(ctx, h.shared.ID, agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/create?name=web2", Body: []byte(withPort)})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Core answered before asking the agent: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	var ask agentprotocol.Task
	json.Unmarshal(signed(t, h.mux, h.shared, h.sharedKey, "poll", nil, 200), &ask)
	if ask.Tenant != "" || ask.Method != "GET" || !strings.HasPrefix(ask.Path, "/containers/json") {
		t.Fatalf("expected Core's own port check, got %+v", ask)
	}
	others, _ := json.Marshal([]any{map[string]any{"Labels": map[string]string{workload.Label: "8"}, "Ports": []any{map[string]any{"PublicPort": 8080, "Type": "tcp"}}}})
	signed(t, h.mux, h.shared, h.sharedKey, "result", agentprotocol.Result{ID: ask.ID, Status: 200, Body: others, Done: true}, 200)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "8080") {
		t.Fatalf("a port in use by another tenant was not refused: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := m.pending(); n != 0 {
		t.Fatalf("%d tasks left queued after the refusal", n)
	}
}

// TestTenantContainers: a tenant's container list is asked of the agent as
// the tenant (filtered to its label), and what comes back is filtered again
// by ownership: another tenant's container, a platform container that
// carries the tenant's label, and one named like the tenant's without it
// never show. Servers not offered to the tenant answer as missing ones.
func TestTenantContainers(t *testing.T) {
	h := newTenantHarness(t)
	m := h.m
	agentprotocol.Tenancy = strconv.Itoa(workload.Version)
	ctx, cancel := context.WithTimeout(as(tenantA), 10*time.Second)
	defer cancel()
	type result struct {
		list []TenantContainer
		err  error
	}
	done := make(chan result, 1)
	go func() {
		l, err := m.TenantContainers(ctx, h.shared.ID)
		done <- result{l, err}
	}()
	var task agentprotocol.Task
	if err := json.Unmarshal(signed(t, h.mux, h.shared, h.sharedKey, "poll", nil, 200), &task); err != nil {
		t.Fatal(err)
	}
	if task.Tenant != "7" || !strings.Contains(task.Path, "io.wemanageit.tenant%3D7") {
		t.Fatalf("the list was not asked as the tenant: %s %s", task.Tenant, task.Path)
	}
	answer, _ := json.Marshal([]any{
		map[string]any{"Id": "a1", "Names": []string{"/t7-web"}, "Image": "nginx", "State": "running", "Labels": map[string]string{workload.Label: "7", "com.docker.compose.project": "t7-shop"},
			"Ports": []any{map[string]any{"PrivatePort": 80, "PublicPort": 8080, "Type": "tcp", "IP": "10.0.0.5"}}, "Mounts": []any{map[string]any{"Source": "/srv/secret"}}},
		map[string]any{"Id": "b1", "Names": []string{"/t8-db"}, "Labels": map[string]string{workload.Label: "8"}},
		map[string]any{"Id": "p1", "Names": []string{"/proxy"}, "Labels": map[string]string{workload.Label: "7"}},
		map[string]any{"Id": "p2", "Names": []string{"/t7-squat"}},
	})
	signed(t, h.mux, h.shared, h.sharedKey, "result", agentprotocol.Result{ID: task.ID, Status: 200, Body: answer, Done: true}, 200)
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if len(r.list) != 1 || r.list[0].ID != "a1" || r.list[0].Name != "web" || r.list[0].Project != "shop" || len(r.list[0].Ports) != 1 {
		t.Fatalf("tenant containers %+v", r.list)
	}
	if b, _ := json.Marshal(r.list); strings.Contains(string(b), "10.0.0.5") || strings.Contains(string(b), "/srv/secret") {
		t.Fatalf("a host fact reached the tenant: %s", b)
	}
	for name, c := range map[string]struct {
		ctx context.Context
		id  string
	}{
		"dedicated to another": {as(tenantB), h.dedicated.ID},
		"platform only":        {as(tenantA), h.closed.ID},
		"missing":              {as(tenantA), "00000000-0000-0000-0000-000000000000"},
		"the platform":         {context.Background(), h.shared.ID},
	} {
		if _, err := m.TenantContainers(c.ctx, c.id); err == nil || err.Error() != errNoServer.Error() {
			t.Errorf("%s: %v", name, err)
		}
	}
	if m.pending() != 0 {
		t.Fatal("a refused list reached an agent")
	}
}

// BenchmarkPlatformTaskGate is what the gate costs a single-tenant
// installation per agent task: one context lookup, no query.
func BenchmarkPlatformTaskGate(b *testing.B) {
	ctx := context.Background()
	for i := 0; i < b.N; i++ {
		if _, ok := tenantWork(ctx); ok {
			b.Fatal("platform work taken for tenant work")
		}
	}
}
