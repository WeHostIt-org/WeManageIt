package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/appmanifest"
	"wemanageit/internal/tenancy/workload"
)

// fakeAgent is an enrolled agent that answers Core's tasks from a Docker it
// keeps in memory, and records every task. On each task that carries a
// tenant it does what the real agent does first: it verifies Core's
// signature, checks the task against the workload policy, and refuses an
// object that is not the tenant's (label and name together). A tenant task
// the policy refuses, or one that names another's object, is a violation:
// Core should never have sent it. Tasks without a tenant may only read.
type fakeAgent struct {
	f        tenancyFixture
	identity agentprotocol.Identity
	key      ed25519.PrivateKey
	pub      ed25519.PublicKey
	images   map[string]bool

	mu         sync.Mutex
	tasks      []agentprotocol.Task
	violations []string
	// registry has the images Core may pull here, as nobody; pulled are
	// those it did.
	registry   map[string]bool
	pulled     []string
	containers map[string]*fakeObject // by ID
	networks   map[string]*fakeObject // by name
	volumes    map[string]*fakeObject // by name
}

type fakeObject struct {
	ID, Name, State, Image string
	Labels                 map[string]string
	Host                   map[string]any
	Ports                  []map[string]any
	Mounts                 []string
}

func newCSRKey(t interface{ Fatal(...any) }) (string, ed25519.PrivateKey) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der), key
}

// startFakeAgent enrols an agent called name, which keeps polling until
// the test ends.
func (f tenancyFixture) startFakeAgent(name string) *fakeAgent {
	var k struct{ ID, Key string }
	f.decode(f.expect(f.admin, "POST", "/api/agent-keys", map[string]any{"name": name, "days": 1, "maxUses": 1, "tags": []string{}, "autoApprove": true}, nil, 201, ""), &k)
	return f.runFakeAgent(name, k.Key)
}

// runFakeAgent enrols with a key and keeps polling until the test ends.
func (f tenancyFixture) runFakeAgent(name, enrolKey string) *fakeAgent {
	t := f.t
	csr, key := newCSRKey(t)
	a := &fakeAgent{f: f, key: key, images: map[string]bool{"nginx:1.27": true, "busybox:1.36": true},
		containers: map[string]*fakeObject{}, networks: map[string]*fakeObject{}, volumes: map[string]*fakeObject{}}
	f.decode(f.expect(anonymous(), "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: enrolKey, Name: name, CSR: csr}, nil, 201, ""), &a.identity)
	raw, _ := base64.StdEncoding.DecodeString(f.app.Agents.TaskKey())
	a.pub = ed25519.PublicKey(raw)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			status, body := a.signed(ctx, "poll", nil)
			if status != 200 {
				if status == 0 {
					time.Sleep(50 * time.Millisecond)
				}
				continue
			}
			var task agentprotocol.Task
			if json.Unmarshal(body, &task) != nil || task.ID == "" {
				continue
			}
			res := a.handle(task)
			res.ID, res.Done = task.ID, true
			a.signed(ctx, "result", res)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	// Until the first poll the agent has not said it enforces the policy.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var policy *int
		_ = f.app.Auth.DB.QueryRow(f.ctx, `SELECT tenancy_policy FROM agents WHERE id::text=$1`, a.identity.ID).Scan(&policy)
		if policy != nil && *policy >= workload.Version {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake agent never reported the workload policy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return a
}

func (a *fakeAgent) signed(ctx context.Context, action string, in any) (int, []byte) {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", a.f.srv.URL+"/agent/v1/"+action, bytes.NewReader(body))
	agentprotocol.Sign(req, body, a.identity.Certificate, a.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

// recorded is how many tasks the agent received.
func (a *fakeAgent) recorded() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.tasks)
}

func (a *fakeAgent) since(n int) []agentprotocol.Task {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]agentprotocol.Task(nil), a.tasks[n:]...)
}

func (a *fakeAgent) violate(format string, args ...any) agentprotocol.Result {
	a.violations = append(a.violations, fmt.Sprintf(format, args...))
	return agentprotocol.Result{Status: 500, Error: "refused by the agent"}
}

func reply(status int, v any) agentprotocol.Result {
	var body []byte
	switch b := v.(type) {
	case nil:
	case string:
		body = []byte(b)
	default:
		body, _ = json.Marshal(b)
	}
	return agentprotocol.Result{Status: status, Body: body}
}

// platformRead is a task without a tenant that only reads Docker: Core's
// own check of the ports in use, made before it refuses a taken port, and
// the platform's background snapshot of the server. The platform's
// compliance scans and drift checks of its own server read too: a "facts"
// task, which names fact families and nothing else.
func platformRead(task agentprotocol.Task) bool {
	if task.Tenant != "" {
		return false
	}
	return task.Kind == "docker" && task.Method == "GET" || factsRead(task)
}

func factsRead(task agentprotocol.Task) bool {
	if task.Kind != "facts" || task.Method != "" || task.Path != "" || task.Action != "" || task.Project != "" || task.Definition != "" || task.Artifact {
		return false
	}
	var in agentprotocol.FactsRequest
	d := json.NewDecoder(bytes.NewReader(task.Body))
	d.DisallowUnknownFields()
	return d.Decode(&in) == nil && len(in.Families) > 0
}

// onlyPortChecks fails unless every task is a platform read, or a read of
// the tenant's own lists (the network count Core checks before a Stack's
// deploy is refused for a taken port): no change of the tenant's reached
// the agent.
func onlyPortChecks(t interface{ Fatalf(string, ...any) }, what string, tasks []agentprotocol.Task) {
	for _, task := range tasks {
		if !platformRead(task) && !(task.Kind == "docker" && task.Method == "GET" && task.Tenant != "") {
			t.Fatalf("%s: a task reached the agent: %+v", what, task)
		}
	}
}

func (a *fakeAgent) handle(task agentprotocol.Task) agentprotocol.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tasks = append(a.tasks, task)
	tenant := int64(0)
	if task.Tenant == "" && a.registry != nil {
		task.Path = strings.TrimPrefix(task.Path, "/v1.47")
	}
	if task.Tenant != "" {
		if err := agentprotocol.VerifyTask(a.identity.ID, task, a.pub, time.Now()); err != nil {
			return a.violate("unsigned tenant task %s %s: %v", task.Method, task.Path, err)
		}
		task = workload.ForceFilters(task)
		need, err := workload.Check(task)
		if err != nil {
			return a.violate("Core sent a task the policy refuses: %s %s %s: %v", task.Kind, task.Method, task.Path, err)
		}
		tenant = need.Tenant
		for _, o := range need.Objects {
			obj := a.find(o.Kind, o.Ref)
			if obj == nil || workload.OwnerOf(obj.Labels[workload.Label], obj.Name) != tenant {
				return a.violate("Core sent a task naming %s %s, which is not tenant %d's", o.Kind, o.Ref, tenant)
			}
		}
	} else if a.registry != nil && task.Method == "GET" && task.Path == "/version" {
		return reply(200, map[string]string{"ApiVersion": "1.47", "Version": "27.0.0"})
	} else if image, ok := a.anonymousPull(task); ok {
		if !a.registry[image] {
			return reply(404, map[string]string{"message": "manifest unknown"})
		}
		a.pulled, a.images[image] = append(a.pulled, image), true
		return reply(200, map[string]string{"status": "Pull complete"})
	} else if !platformRead(task) {
		return a.violate("a platform write during the tenant harness: %s %s %s", task.Kind, task.Method, task.Path)
	} else if task.Kind == "facts" {
		return reply(200, agentprotocol.Facts{Facts: map[string]any{}, Errors: map[string]string{}, Families: []string{}})
	} else if !strings.HasPrefix(task.Path, "/containers/json") {
		// The platform's own background reads (the server snapshot).
		path := strings.SplitN(task.Path, "?", 2)[0]
		if image, ok := strings.CutPrefix(path, "/images/"); ok && image != "json" {
			image = strings.TrimSuffix(image, "/json")
			if !a.images[image] {
				return reply(404, map[string]string{"message": "No such image"})
			}
			return reply(200, map[string]any{"RepoDigests": []string{"x@sha256:" + strings.Repeat("a", 64)}})
		}
		switch path {
		case "/images/json", "/networks", "/plugins":
			return reply(200, []any{})
		case "/system/df":
			// Every tenant volume holds 300 MiB; a volume of the platform
			// that claims a tenant's label counts for nobody.
			vols := []any{map[string]any{"Name": "platform-data", "Labels": map[string]string{workload.Label: "2"}, "UsageData": map[string]any{"Size": 1 << 40}}}
			for _, v := range a.volumes {
				vols = append(vols, map[string]any{"Name": v.Name, "Labels": v.Labels, "UsageData": map[string]any{"Size": 300 << 20}})
			}
			return reply(200, map[string]any{"Containers": []any{}, "Volumes": vols})
		case "/volumes":
			return reply(200, map[string]any{"Volumes": []any{}})
		}
		return reply(200, map[string]any{})
	}
	if task.Kind == "compose" {
		return a.compose(tenant, task)
	}
	return a.docker(tenant, task)
}

// anonymousPull is the one platform write tenants cause: Core pulling an
// image from the tenant's list, without a credential.
func (a *fakeAgent) anonymousPull(task agentprotocol.Task) (string, bool) {
	u, err := url.Parse(task.Path)
	if err != nil || a.registry == nil || task.Kind != "docker" || task.Method != "POST" || u.Path != "/images/create" || task.Header.Get("X-Registry-Auth") != "" {
		return "", false
	}
	return u.Query().Get("fromImage"), true
}

func (a *fakeAgent) find(kind, ref string) *fakeObject {
	switch kind {
	case "container":
		if c := a.containers[ref]; c != nil {
			return c
		}
		for _, c := range a.containers {
			if c.Name == ref {
				return c
			}
		}
	case "network":
		return a.networks[ref]
	case "volume":
		return a.volumes[ref]
	}
	return nil
}

func labelFilter(q url.Values) string {
	var f map[string][]string
	_ = json.Unmarshal([]byte(q.Get("filters")), &f)
	if len(f["label"]) == 1 {
		return f["label"][0]
	}
	return ""
}

func hasLabel(labels map[string]string, filter string) bool {
	if filter == "" {
		return true
	}
	k, v, _ := strings.Cut(filter, "=")
	return labels[k] == v
}

func fakeID(name string) string {
	s := sha256.Sum256([]byte(name))
	return hex.EncodeToString(s[:])
}

func (a *fakeAgent) docker(tenant int64, task agentprotocol.Task) agentprotocol.Result {
	u, _ := url.Parse(task.Path)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	q := u.Query()
	n := len(parts)
	switch {
	case parts[0] == "containers" && n == 2 && parts[1] == "json":
		out := []any{}
		filter := labelFilter(q)
		for _, c := range a.containers {
			if !hasLabel(c.Labels, filter) || (q.Get("all") == "" && c.State != "running") {
				continue
			}
			out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "Image": c.Image, "State": c.State, "Status": c.State, "Labels": c.Labels, "Ports": c.Ports})
		}
		return reply(200, out)
	case parts[0] == "containers" && n == 2 && parts[1] == "create":
		var body struct {
			Image      string
			Labels     map[string]string
			HostConfig map[string]any
		}
		_ = json.Unmarshal(task.Body, &body)
		name := q.Get("name")
		if !a.images[body.Image] {
			return agentprotocol.Result{Status: 500, Error: "Not allowed inside a tenant: images that are not on the server"}
		}
		for _, c := range a.containers {
			if c.Name == name {
				return reply(409, map[string]string{"message": "Conflict. The container name is already in use"})
			}
		}
		c := &fakeObject{ID: fakeID(name), Name: name, State: "created", Image: body.Image, Labels: body.Labels, Host: body.HostConfig, Ports: []map[string]any{}}
		if pb, ok := body.HostConfig["PortBindings"].(map[string]any); ok {
			for spec, v := range pb {
				port, proto, _ := strings.Cut(spec, "/")
				private, _ := strconv.Atoi(port)
				for _, b := range v.([]any) {
					hp, _ := strconv.Atoi(b.(map[string]any)["HostPort"].(string))
					c.Ports = append(c.Ports, map[string]any{"PrivatePort": private, "PublicPort": hp, "Type": proto})
				}
			}
		}
		if ms, ok := body.HostConfig["Mounts"].([]any); ok {
			for _, m := range ms {
				c.Mounts = append(c.Mounts, m.(map[string]any)["Source"].(string))
			}
		}
		a.containers[c.ID] = c
		return reply(201, map[string]string{"Id": c.ID})
	case parts[0] == "containers" && n == 3 && task.Method == "GET" && parts[2] == "json":
		c := a.find("container", parts[1])
		mounts := []any{}
		for _, m := range c.Mounts {
			mounts = append(mounts, map[string]any{"Type": "volume", "Name": m})
		}
		return reply(200, map[string]any{"Id": c.ID, "Name": "/" + c.Name, "Config": map[string]any{"Labels": c.Labels}, "HostConfig": c.Host, "Mounts": mounts})
	case parts[0] == "containers" && n == 3 && task.Method == "POST":
		c := a.find("container", parts[1])
		switch parts[2] {
		case "start", "restart":
			c.State = "running"
		case "stop":
			c.State = "exited"
		}
		return reply(204, nil)
	case parts[0] == "containers" && n == 2 && task.Method == "DELETE":
		delete(a.containers, a.find("container", parts[1]).ID)
		return reply(204, nil)
	case parts[0] == "networks" && n == 1:
		out := []any{}
		for _, x := range a.networks {
			if hasLabel(x.Labels, labelFilter(q)) {
				out = append(out, map[string]any{"Name": x.Name, "Labels": x.Labels})
			}
		}
		return reply(200, out)
	case (parts[0] == "networks" || parts[0] == "volumes") && n == 2 && parts[1] == "create":
		var body struct {
			Name   string
			Labels map[string]string
		}
		_ = json.Unmarshal(task.Body, &body)
		o := &fakeObject{ID: fakeID(body.Name), Name: body.Name, Labels: body.Labels}
		if parts[0] == "networks" {
			a.networks[o.Name] = o
		} else {
			a.volumes[o.Name] = o
		}
		return reply(201, map[string]string{"Id": o.ID, "Name": o.Name})
	case parts[0] == "volumes" && n == 1:
		out := []any{}
		for _, x := range a.volumes {
			if hasLabel(x.Labels, labelFilter(q)) {
				out = append(out, map[string]any{"Name": x.Name, "Labels": x.Labels})
			}
		}
		return reply(200, map[string]any{"Volumes": out})
	case parts[0] == "volumes" && n == 2 && task.Method == "DELETE":
		for _, c := range a.containers {
			for _, m := range c.Mounts {
				if m == parts[1] {
					return reply(409, map[string]string{"message": "volume is in use"})
				}
			}
		}
		delete(a.volumes, parts[1])
		return reply(204, nil)
	}
	return a.violate("the fake Docker does not know %s %s", task.Method, task.Path)
}

// compose deploys a project: one container per service (replicas aside),
// labelled as Compose labels them, and the file's named volumes.
func (a *fakeAgent) compose(tenant int64, task agentprotocol.Task) agentprotocol.Result {
	label := strconv.FormatInt(tenant, 10)
	switch task.Action {
	case "deploy":
		var doc struct {
			Services map[string]map[string]any
			Volumes  map[string]any
		}
		if err := yaml.Unmarshal([]byte(task.Definition), &doc); err != nil {
			return a.violate("an unreadable Compose file reached the agent")
		}
		need, _ := workload.ComposeFootprint(task.Definition)
		out := "deployed " + task.Project + "\n"
		for svc, s := range doc.Services {
			// Careless output repeats the environment; Core must hide it.
			if env, ok := s["environment"].(map[string]any); ok {
				out += fmt.Sprintln(svc, env)
			}
			name := task.Project + "-" + svc + "-1"
			id := fakeID(name)
			mem := need.Memory / max(need.Containers, 1)
			a.containers[id] = &fakeObject{ID: id, Name: name, State: "running", Image: fmt.Sprint(s["image"]), Ports: []map[string]any{},
				Labels: map[string]string{workload.Label: label, "com.docker.compose.project": task.Project, "com.docker.compose.service": svc},
				Host:   map[string]any{"Memory": float64(mem), "NanoCpus": float64(need.MilliCPUs / max(need.Containers, 1) * 1e6)}}
		}
		for v := range doc.Volumes {
			name := task.Project + "_" + v
			a.volumes[name] = &fakeObject{ID: name, Name: name, Labels: map[string]string{workload.Label: label, "com.docker.compose.project": task.Project}}
		}
		return reply(200, out)
	case "down":
		for id, c := range a.containers {
			if c.Labels["com.docker.compose.project"] == task.Project {
				delete(a.containers, id)
			}
		}
		return reply(200, "removed "+task.Project+"\n")
	}
	return reply(200, "")
}

// tenantWorkloads is the part of TestTenancyOpenModules for a tenant's
// Stacks and its writes on its own containers (TN5 part four). alpha and
// bravo share one server whose fake agent records every task. Every opened
// write is tried by a hostile owner with every field class the policy
// refuses, against the other tenant's objects, while suspended, through
// support access and from a viewer; nothing outside the policy reaches the
// agent, and caps from the plan hold.
func (f tenancyFixture) tenantWorkloads(cover func(...string), clean func(string, string, []byte), alphaID, bravoID int64, ann, otto, vera, ben *http.Client, annKey string) {
	t := f.t
	db := f.app.Auth.DB
	cover("POST /api/tenant/servers/{id}/containers", "POST /api/tenant/servers/{id}/containers/{container}/{action}", "DELETE /api/tenant/servers/{id}/containers/{container}",
		"GET /api/tenant/stacks", "POST /api/tenant/stacks", "GET /api/tenant/stacks/{id}", "PUT /api/tenant/stacks/{id}", "POST /api/tenant/stacks/{id}/{action}", "DELETE /api/tenant/stacks/{id}",
		"GET /api/tenant/apps", "POST /api/tenant/apps/{source}/{app}/install", "GET /api/tenant/start", "PUT /api/tenant/start")
	saved := agentprotocol.Tenancy
	agentprotocol.Tenancy = strconv.Itoa(workload.Version)
	t.Cleanup(func() { agentprotocol.Tenancy = saved })
	agent := f.startFakeAgent("tn5c-shared")
	server := agent.identity.ID
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_nodes(environment_id,mode) VALUES($1::uuid,'shared')`, server); err != nil {
		t.Fatal(err)
	}
	// Dedicated is the default way to offer a server (stage 8): sharing it
	// needs the explicit Share Between Tenants choice.
	f.expect(f.admin, "PUT", "/api/tenancy/nodes/"+server, map[string]any{"mode": "shared", "version": 1}, nil, 400, "A server is dedicated to one tenant unless you choose Share Between Tenants")
	f.expect(f.admin, "PUT", "/api/tenancy/nodes/"+server, map[string]any{"mode": "shared", "share": true, "version": 1}, nil, 200, "")
	// A server the platform keeps, with no offer.
	var closed string
	if err := db.QueryRow(f.ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),'platform-secret workloads','agent://x','{}') RETURNING id::text`).Scan(&closed); err != nil {
		t.Fatal(err)
	}
	base := "/api/tenant/servers/" + server + "/containers"
	if strings.TrimSpace(string(f.expect(ann, "GET", "/api/tenant/stacks", nil, nil, 200, ""))) != "[]" {
		t.Fatal("an empty Stack list is not []")
	}

	// A viewer and a viewer's key cannot write.
	simple := func(name string, host int) map[string]any {
		return map[string]any{"name": name, "image": "nginx:1.27", "memoryMb": 256, "cpus": 0.5, "pids": 100,
			"ports": []any{map[string]any{"host": host, "container": 80}}, "volumes": []any{map[string]any{"name": "data", "target": "/data"}}}
	}
	before := agent.recorded()
	f.expect(vera, "POST", base, simple("web", 18080), nil, 403, "Your role in this tenant does not allow this")
	onlyPortChecks(t, "a viewer's write", agent.since(before))

	// ann creates a container; Core makes her network and volume first.
	var made struct{ ID string }
	f.decode(f.expect(ann, "POST", base, simple("web", 18080), nil, 201, ""), &made)
	agent.mu.Lock()
	web := agent.containers[made.ID]
	agent.mu.Unlock()
	if web == nil || web.Name != fmt.Sprintf("t%d-web", alphaID) || web.Labels[workload.Label] != strconv.FormatInt(alphaID, 10) || web.State != "running" ||
		web.Host["NetworkMode"] != fmt.Sprintf("t%d-default", alphaID) || agent.volumes[fmt.Sprintf("t%d-data", alphaID)] == nil {
		t.Fatalf("alpha's container %+v", web)
	}
	// bravo cannot take alpha's port, and gets its own container.
	f.expect(ben, "POST", base, simple("db", 18080), nil, 400, "Not allowed inside a tenant: host port 18080/tcp, which is in use on this server")
	var bravoMade struct{ ID string }
	f.decode(f.expect(ben, "POST", base, simple("db", 18081), nil, 201, ""), &bravoMade)
	// An operator's key and an operator write too.
	f.expect(anonymous(), "POST", base+"/"+made.ID+"/restart", nil, map[string]string{"Authorization": "Bearer " + annKey}, 200, "")
	f.expect(otto, "POST", base+"/"+made.ID+"/stop", nil, nil, 200, "")
	f.expect(otto, "POST", base+"/"+made.ID+"/start", nil, nil, 200, "")
	body := f.expect(ann, "GET", base, nil, nil, 200, "")
	clean("alpha", "GET "+base, body)
	if strings.Contains(string(body), bravoMade.ID) || !strings.Contains(string(body), made.ID) {
		t.Fatalf("alpha's containers %s", body)
	}

	// Hostile Engine configurations: every field class the policy refuses
	// is refused before anything reaches the agent.
	limits := fmt.Sprintf(`"Memory":268435456,"NanoCpus":500000000,"PidsLimit":10,"NetworkMode":"t%d-default"`, alphaID)
	hostile := map[string]string{
		"privileged":         `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Privileged":true}}`,
		"capabilities":       `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"CapAdd":["SYS_ADMIN"]}}`,
		"all capabilities":   `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"CapAdd":"ALL"}}`,
		"devices":            `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Devices":[{"PathOnHost":"/dev/kvm","PathInContainer":"/dev/kvm"}]}}`,
		"gpus":               `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"DeviceRequests":[{"Count":-1}]}}`,
		"pid namespace":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"PidMode":"host"}}`,
		"ipc namespace":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"IpcMode":"host"}}`,
		"uts namespace":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"UTSMode":"host"}}`,
		"user namespace":     `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"UsernsMode":"host"}}`,
		"cgroup namespace":   `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"CgroupnsMode":"host"}}`,
		"host network":       `{"Image":"nginx:1.27","HostConfig":{"Memory":1048576,"NanoCpus":1000,"PidsLimit":1,"NetworkMode":"host"}}`,
		"default bridge":     `{"Image":"nginx:1.27","HostConfig":{"Memory":1048576,"NanoCpus":1000,"PidsLimit":1,"NetworkMode":"bridge"}}`,
		"another's network":  fmt.Sprintf(`{"Image":"nginx:1.27","HostConfig":{"Memory":1048576,"NanoCpus":1000,"PidsLimit":1,"NetworkMode":"t%d-default"}}`, bravoID),
		"container network":  `{"Image":"nginx:1.27","HostConfig":{"Memory":1048576,"NanoCpus":1000,"PidsLimit":1,"NetworkMode":"container:` + bravoMade.ID + `"}}`,
		"host path":          `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Binds":["/etc:/host-etc"]}}`,
		"docker socket":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Binds":["/var/run/docker.sock:/var/run/docker.sock"]}}`,
		"bind mount":         `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Mounts":[{"Type":"bind","Source":"/","Target":"/host"}]}}`,
		"another's volume":   fmt.Sprintf(`{"Image":"nginx:1.27","HostConfig":{%s,"Mounts":[{"Type":"volume","Source":"t%d-data","Target":"/d"}]}}`, limits, bravoID),
		"volumes from":       `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"VolumesFrom":["` + bravoMade.ID + `"]}}`,
		"seccomp":            `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"SecurityOpt":["seccomp=unconfined"]}}`,
		"apparmor":           `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"SecurityOpt":["apparmor=unconfined"]}}`,
		"sysctls":            `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Sysctls":{"net.ipv4.ip_forward":"1"}}}`,
		"ulimits":            `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Ulimits":[{"Name":"nofile","Soft":1,"Hard":1}]}}`,
		"runtime":            `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Runtime":"runsc-debug"}}`,
		"cgroup parent":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"CgroupParent":"/system.slice"}}`,
		"masked paths":       `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"MaskedPaths":[]}}`,
		"oom killer":         `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"OomKillDisable":true}}`,
		"publish all":        `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"PublishAllPorts":true}}`,
		"reserved port":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"PortBindings":{"80/tcp":[{"HostPort":"80"}]}}}`,
		"server address":     `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"PortBindings":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"18090"}]}}}`,
		"taken port":         `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"PortBindings":{"80/tcp":[{"HostPort":"18081"}]}}}`,
		"tenant label":       fmt.Sprintf(`{"Image":"nginx:1.27","Labels":{"io.wemanageit.tenant":"%d"},"HostConfig":{%s}}`, bravoID, limits),
		"compose label":      `{"Image":"nginx:1.27","Labels":{"com.docker.compose.project":"t` + strconv.FormatInt(bravoID, 10) + `-shop"},"HostConfig":{` + limits + `}}`,
		"no limits":          fmt.Sprintf(`{"Image":"nginx:1.27","HostConfig":{"NetworkMode":"t%d-default"}}`, alphaID),
		"unlimited swap":     `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"MemorySwap":-1}}`,
		"proxy label":        `{"Image":"nginx:1.27","Labels":{"traefik.http.routers.x.rule":"Host(admin.example.com)"},"HostConfig":{` + limits + `}}`,
		"cpu quota lifted":   `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"CpuQuota":-1}}`,
		"tight health check": `{"Image":"nginx:1.27","Healthcheck":{"Test":["CMD","true"],"Interval":1000000},"HostConfig":{` + limits + `}}`,
		"field by case":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"privileged":true}}`,
		"unknown field":      `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Shenanigans":1}}`,
		"log driver":         `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"LogConfig":{"Type":"syslog","Config":{"syslog-address":"udp://10.0.0.1:514"}}}}`,
		"mac address":        `{"Image":"nginx:1.27","MacAddress":"02:42:ac:11:00:02","HostConfig":{` + limits + `}}`,
		"links":              `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"Links":["` + bravoMade.ID + `:db"]}}`,
		"storage options":    `{"Image":"nginx:1.27","HostConfig":{` + limits + `,"StorageOpt":{"size":"1T"}}}`,
		"another's endpoint": fmt.Sprintf(`{"Image":"nginx:1.27","HostConfig":{%s},"NetworkingConfig":{"EndpointsConfig":{"t%d-default":{}}}}`, limits, bravoID),
	}
	before = agent.recorded()
	for name, cfg := range hostile {
		code, data := f.do(ann, "POST", base, map[string]any{"name": "evil", "engine": json.RawMessage(cfg)}, nil)
		if code != 400 {
			t.Errorf("hostile %s: %d %s", name, code, data)
		}
	}
	for name, in := range map[string]map[string]any{
		"network outside":  {"name": "evil", "image": "nginx:1.27", "memoryMb": 64, "cpus": 1, "pids": 10, "network": "../host"},
		"volume path":      {"name": "evil", "image": "nginx:1.27", "memoryMb": 64, "cpus": 1, "pids": 10, "volumes": []any{map[string]any{"name": "/etc", "target": "/x"}}},
		"volume target":    {"name": "evil", "image": "nginx:1.27", "memoryMb": 64, "cpus": 1, "pids": 10, "volumes": []any{map[string]any{"name": "x", "target": "../../etc"}}},
		"low port":         {"name": "evil", "image": "nginx:1.27", "memoryMb": 64, "cpus": 1, "pids": 10, "ports": []any{map[string]any{"host": 22, "container": 22}}},
		"no memory":        {"name": "evil", "image": "nginx:1.27", "cpus": 1, "pids": 10},
		"image injection":  {"name": "evil", "image": "nginx --privileged", "memoryMb": 64, "cpus": 1, "pids": 10},
		"environment":      {"name": "evil", "image": "nginx:1.27", "memoryMb": 64, "cpus": 1, "pids": 10, "env": []string{"=x"}},
		"both forms":       {"name": "evil", "image": "nginx:1.27", "engine": json.RawMessage(`{}`)},
		"name with prefix": {"name": fmt.Sprintf("../t%d-db", bravoID), "image": "nginx:1.27", "memoryMb": 64, "cpus": 1, "pids": 10},
	} {
		if code, data := f.do(ann, "POST", base, in, nil); code != 400 {
			t.Errorf("hostile %s: %d %s", name, code, data)
		}
	}
	onlyPortChecks(t, "hostile containers", agent.since(before))
	// An image not on the server is not pulled: the agent refuses it.
	f.expect(ann, "POST", base, map[string]any{"name": "nopull", "image": "evil.example/miner:latest", "memoryMb": 64, "cpus": 1, "pids": 10}, nil, 400, "")

	// Hostile Compose files: refused before anything is saved or sent.
	svc := func(extra string) string {
		return "services:\n  web:\n    image: nginx:1.27\n    mem_limit: 128m\n    cpus: 0.25\n    pids_limit: 50\n" + extra
	}
	composes := map[string]string{
		"privileged":         svc("    privileged: true\n"),
		"capabilities":       svc("    cap_add: [SYS_ADMIN]\n"),
		"devices":            svc("    devices: [\"/dev/kvm:/dev/kvm\"]\n"),
		"gpus":               svc("    gpus: all\n"),
		"network mode":       svc("    network_mode: host\n"),
		"pid":                svc("    pid: host\n"),
		"ipc":                svc("    ipc: host\n"),
		"uts":                svc("    uts: host\n"),
		"userns":             svc("    userns_mode: host\n"),
		"cgroup":             svc("    cgroup: host\n"),
		"host mount":         svc("    volumes: [\"/:/host\"]\n"),
		"docker socket":      svc("    volumes: [\"/var/run/docker.sock:/var/run/docker.sock\"]\n"),
		"security options":   svc("    security_opt: [\"seccomp:unconfined\"]\n"),
		"sysctls":            svc("    sysctls: {net.ipv4.ip_forward: 1}\n"),
		"ulimits":            svc("    ulimits: {nofile: 1}\n"),
		"runtime":            svc("    runtime: runsc\n"),
		"cgroup parent":      svc("    cgroup_parent: /system.slice\n"),
		"another's network":  svc("    networks: [other]\nnetworks:\n  other:\n    external: true\n    name: t" + strconv.FormatInt(bravoID, 10) + "-default\n"),
		"external volume":    svc("    volumes: [\"v:/v\"]\nvolumes:\n  v:\n    external: true\n"),
		"reserved port":      svc("    ports: [\"80:80\"]\n"),
		"taken port":         svc("    ports: [\"18081:80\"]\n"),
		"server address":     svc("    ports: [\"127.0.0.1:18095:80\"]\n"),
		"labels":             svc("    labels: {io.wemanageit.tenant: \"" + strconv.FormatInt(bravoID, 10) + "\"}\n"),
		"extends":            "services:\n  web:\n    extends: {file: /etc/compose.yml, service: x}\n",
		"include":            "include: [/etc/compose.yml]\n" + svc(""),
		"env_file":           svc("    env_file: /etc/shadow\n"),
		"secrets":            svc("    secrets: [s]\nsecrets:\n  s:\n    file: /etc/shadow\n"),
		"configs":            svc("    configs: [c]\nconfigs:\n  c:\n    file: /etc/passwd\n"),
		"anchors":            "x: &a {privileged: true}\n" + svc("    <<: *a\n"),
		"merge key":          svc("    <<: {privileged: true}\n"),
		"duplicate keys":     svc("    privileged: false\n    privileged: true\n"),
		"interpolation":      svc("    environment: [\"A=${HOME}\"]\n"),
		"build":              svc("    build: /\n"),
		"pull":               svc("    pull_policy: always\n"),
		"no limits":          "services:\n  web:\n    image: nginx:1.27\n",
		"project name":       "name: t" + strconv.FormatInt(bravoID, 10) + "-shop\n" + svc(""),
		"two documents":      svc("") + "---\n" + svc(""),
		"tags":               svc("    image: !!binary aGVsbG8=\n"),
		"volumes from":       svc("    volumes_from: [\"container:" + bravoMade.ID + "\"]\n"),
		"logging off server": svc("    logging: {driver: syslog, options: {syslog-address: \"udp://10.0.0.1:514\"}}\n"),
		"proxy route":        svc("    labels: [\"traefik.http.routers.x.rule=Host(`admin.example.com`)\"]\n"),
		"agent environment":  svc("    environment: [DOCKER_HOST]\n"),
		"tight health check": svc("    healthcheck: {test: [CMD, \"true\"], interval: 1ms}\n"),
		"volume subpath":     svc("    volumes: [{type: volume, source: v, target: /v, volume: {subpath: x}}]\nvolumes:\n  v: {}\n"),
	}
	var stackRows int
	before = agent.recorded()
	for name, def := range composes {
		code, data := f.do(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": server, "name": "evil", "definition": def}, nil)
		if code != 400 {
			t.Errorf("hostile Compose %s: %d %s", name, code, data)
		}
	}
	onlyPortChecks(t, "hostile Compose files", agent.since(before))
	_ = db.QueryRow(f.ctx, `SELECT count(*) FROM stacks WHERE tenant_id=$1`, alphaID).Scan(&stackRows)
	if stackRows != 0 {
		t.Fatalf("a refused Compose file was saved (%d rows)", stackRows)
	}

	f.tenantSecrets(cover, clean, agent, server, alphaID, ann, otto, vera, ben, annKey, svc)

	// A Stack.
	shop := svc("    volumes: [\"data:/data\"]\nvolumes:\n  data: {}\n")
	var created struct {
		ID       string
		Version  int
		Deployed bool
		Error    string
	}
	f.decode(f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": server, "name": "shop", "definition": shop}, nil, 201, ""), &created)
	if !created.Deployed {
		t.Fatalf("the Stack did not deploy: %s", created.Error)
	}
	f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": server, "name": "shop", "definition": shop}, nil, 409, "")
	f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": closed, "name": "elsewhere", "definition": shop}, nil, 404, "Server not found")
	// The tenant's own Start page: its Admins keep it, its members read it,
	// no other tenant sees it, and it never reaches the platform's.
	start := map[string]any{"version": 0, "definition": map[string]any{"widgets": []any{map[string]any{"kind": "announcement", "text": "alpha-only notice"}},
		"groups": []any{map[string]any{"name": "Team", "tiles": []any{map[string]any{"title": "Wiki", "url": "https://wiki.example.com"}}}}}}
	f.expect(vera, "PUT", "/api/tenant/start", start, nil, 403, "Your role in this tenant does not allow this")
	f.expect(ann, "PUT", "/api/tenant/start", start, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/start", start, nil, 409, "The Start page changed since you opened it; load it again")
	f.expect(ann, "PUT", "/api/tenant/start", map[string]any{"version": 1, "definition": map[string]any{"widgets": []any{map[string]any{"kind": "services"}}}}, nil, 400, "Choose a widget from the list")
	if body = f.expect(vera, "GET", "/api/tenant/start", nil, nil, 200, ""); !strings.Contains(string(body), "alpha-only notice") {
		t.Fatalf("alpha's Start page: %s", body)
	}
	clean("alpha", "GET /api/tenant/start", body)
	if s := string(f.expect(ben, "GET", "/api/tenant/start", nil, nil, 200, "")); strings.Contains(s, "alpha-only") {
		t.Fatalf("bravo reads alpha's Start page: %s", s)
	}
	f.expect(ann, "GET", "/api/start", nil, nil, 404, "")
	// Catalog apps: none until the platform offers some, only the offered
	// ones after, on the tenant's own servers, and as a Stack the policy
	// checks like any other.
	app := map[string]any{"serverId": server, "name": "links", "address": "apps.example.com", "values": map[string]string{"HTTP_PORT": "18190"}}
	if s := strings.TrimSpace(string(f.expect(ann, "GET", "/api/tenant/apps", nil, nil, 200, ""))); s != "[]" {
		t.Fatalf("apps before any were offered: %s", s)
	}
	f.expect(ann, "POST", "/api/tenant/apps/official/linkding/install", app, nil, 404, "App not found")
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": 0, "mode": "official"}, nil, 200, "")
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": alphaID, "mode": "listed", "apps": []string{"official/linkding"}}, nil, 200, "")
	// One nobody signed stays out until the platform allows those.
	f.expect(f.admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("1.0.0", "")}, nil, 200, "")
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": alphaID, "mode": "listed", "apps": []string{"official/linkding", "imported/notes"}}, nil, 200, "")
	var offered []struct {
		ID, SHA256 string
		Signed     bool
	}
	notes := map[string]any{"serverId": server, "name": "notes", "address": "apps.example.com", "values": map[string]string{}, "sha256": appmanifest.Digest([]byte(notesApp("1.0.0", "")))}
	f.expect(ann, "POST", "/api/tenant/apps/imported/notes/install", notes, nil, 404, "App not found")
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": alphaID, "mode": "none", "allowUnsigned": true}, nil, 400, "Whether tenants may install unsigned apps is one choice for every tenant")
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": 0, "mode": "official", "allowUnsigned": true}, nil, 200, "")
	f.decode(f.expect(ann, "GET", "/api/tenant/apps", nil, nil, 200, ""), &offered)
	if len(offered) != 2 {
		t.Fatalf("with unsigned apps allowed: %+v", offered)
	}
	// Left out, the choice stays; false takes it back.
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": 0, "mode": "official"}, nil, 200, "")
	if f.decode(f.expect(ann, "GET", "/api/tenant/apps", nil, nil, 200, ""), &offered); len(offered) != 2 {
		t.Fatalf("saving the default changed the choice: %+v", offered)
	}
	f.expect(f.admin, "PUT", "/api/app-catalog/tenants", map[string]any{"tenantId": 0, "mode": "official", "allowUnsigned": false}, nil, 200, "")
	offered = nil
	body = f.expect(vera, "GET", "/api/tenant/apps", nil, nil, 200, "")
	clean("alpha", "GET /api/tenant/apps", body)
	f.decode(body, &offered)
	if len(offered) != 1 || offered[0].ID != "linkding" || !offered[0].Signed {
		t.Fatalf("offered to alpha: %+v", offered)
	}
	app["sha256"] = strings.Repeat("0", 64)
	f.expect(ann, "POST", "/api/tenant/apps/official/linkding/install", app, nil, 409, "The app changed since you reviewed it. Review it again")
	app["sha256"] = offered[0].SHA256
	f.decode(f.expect(ben, "GET", "/api/tenant/apps", nil, nil, 200, ""), &offered)
	if len(offered) != 22 {
		t.Fatalf("offered to bravo: %d apps", len(offered))
	}
	f.expect(vera, "POST", "/api/tenant/apps/official/linkding/install", app, nil, 403, "Your role in this tenant does not allow this")
	f.expect(ann, "POST", "/api/tenant/apps/official/ghost/install", app, nil, 404, "App not found")
	app["serverId"] = closed
	f.expect(ann, "POST", "/api/tenant/apps/official/linkding/install", app, nil, 404, "Server not found")
	app["serverId"] = server
	f.expect(ann, "GET", "/api/app-catalog", nil, nil, 404, "")
	var made2 struct {
		ID, Error string
	}
	f.decode(f.expect(ann, "POST", "/api/tenant/apps/official/linkding/install", app, nil, 201, ""), &made2)
	var links struct{ Definition string }
	f.decode(f.expect(ann, "GET", "/api/tenant/stacks/"+made2.ID, nil, nil, 200, ""), &links)
	if !strings.Contains(links.Definition, "http://apps.example.com:18190") || !strings.Contains(links.Definition, "mem_limit") || strings.Contains(links.Definition, "wemanageit.app") {
		t.Fatalf("the app's Stack (%s): %s", made2.Error, links.Definition)
	}
	f.expect(ben, "GET", "/api/tenant/stacks/"+made2.ID, nil, nil, 404, "")
	f.expect(ann, "DELETE", "/api/tenant/stacks/"+made2.ID, map[string]any{"volumes": true, "confirm": "links"}, nil, 200, "")
	var stacks []struct {
		ID, Name, ServerID string
		Services           []string
		Definition         string
	}
	body = f.expect(vera, "GET", "/api/tenant/stacks", nil, nil, 200, "")
	clean("alpha", "GET /api/tenant/stacks", body)
	f.decode(body, &stacks)
	if len(stacks) != 1 || stacks[0].Name != "shop" || stacks[0].ServerID != server || len(stacks[0].Services) != 1 || stacks[0].Definition != "" {
		t.Fatalf("alpha's Stacks %s", body)
	}
	var one struct{ Definition string }
	f.decode(f.expect(vera, "GET", "/api/tenant/stacks/"+created.ID, nil, nil, 200, ""), &one)
	if one.Definition != shop {
		t.Fatalf("the Stack's file %q", one.Definition)
	}
	f.expect(vera, "POST", "/api/tenant/stacks/"+created.ID+"/stop", nil, nil, 403, "")
	for _, a := range []string{"stop", "start", "restart", "deploy"} {
		f.expect(otto, "POST", "/api/tenant/stacks/"+created.ID+"/"+a, nil, nil, 200, "")
	}
	f.expect(ann, "POST", "/api/tenant/stacks/"+created.ID+"/exec", nil, nil, 404, "")
	f.expect(ann, "PUT", "/api/tenant/stacks/"+created.ID, map[string]any{"definition": svc("    privileged: true\n"), "version": created.Version}, nil, 400, "")
	var updated struct{ Version int }
	f.decode(f.expect(ann, "PUT", "/api/tenant/stacks/"+created.ID, map[string]any{"definition": shop, "version": created.Version}, nil, 200, ""), &updated)
	f.expect(ann, "PUT", "/api/tenant/stacks/"+created.ID, map[string]any{"definition": shop, "version": created.Version}, nil, 409, "")

	// bravo's view of alpha's Stack and containers: as missing ones, and
	// nothing reaches the agent.
	var bravoStacks []any
	f.decode(f.expect(ben, "GET", "/api/tenant/stacks", nil, nil, 200, ""), &bravoStacks)
	if len(bravoStacks) != 0 {
		t.Fatalf("bravo sees %v", bravoStacks)
	}
	before = agent.recorded()
	for _, id := range []string{created.ID, "00000000-0000-4000-8000-000000000000", "not-an-id"} {
		f.expect(ben, "GET", "/api/tenant/stacks/"+id, nil, nil, 404, "Stack not found")
		f.expect(ben, "POST", "/api/tenant/stacks/"+id+"/stop", nil, nil, 404, "Stack not found")
		f.expect(ben, "PUT", "/api/tenant/stacks/"+id, map[string]any{"definition": shop, "version": updated.Version}, nil, 404, "Stack not found")
		f.expect(ben, "DELETE", "/api/tenant/stacks/"+id, map[string]any{"confirm": "shop"}, nil, 404, "Stack not found")
	}
	onlyPortChecks(t, "bravo's tries on alpha's Stack", agent.since(before))
	for _, c := range []string{made.ID, strings.Repeat("0", 64), "web", fmt.Sprintf("t%d-web", alphaID)} {
		f.expect(ben, "POST", base+"/"+c+"/stop", nil, nil, 404, "Container not found")
		f.expect(ben, "DELETE", base+"/"+c, map[string]any{"confirm": "web"}, nil, 404, "Container not found")
	}
	f.expect(ann, "POST", base+"/"+bravoMade.ID+"/stop", nil, nil, 404, "Container not found")
	// The platform's own scan of its server during those tries is not one of
	// them: it carries no tenant and only reads.
	f.expect(f.admin, "POST", "/api/compliance/scans", map[string]any{"asset": "server:" + server}, nil, 202, "")
	for deadline := time.Now().Add(2 * time.Minute); !slices.ContainsFunc(agent.since(before), factsRead); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the platform's compliance scan never read the server")
		}
	}
	for _, task := range agent.since(before) {
		if !platformRead(task) && (task.Method != "GET" || !strings.HasPrefix(task.Path, "/containers/json")) {
			t.Fatalf("a cross-tenant try sent kind %q method %q path %q action %q project %q tenant %q", task.Kind, task.Method, task.Path, task.Action, task.Project, task.Tenant)
		}
	}
	f.expect(ann, "POST", "/api/tenant/servers/"+closed+"/containers/"+made.ID+"/stop", nil, nil, 404, "Server not found")

	// Caps from the plan, per server. alpha has web (256 MiB, 0.5 CPU) and
	// the Stack's one service (128 MiB, 0.25 CPU).
	var q struct{ Version int }
	quota := fmt.Sprintf("/api/tenants/%d/quota", alphaID)
	setCaps := func(over map[string]any) {
		f.decode(f.expect(f.admin, "GET", quota, nil, nil, 200, ""), &q)
		f.expect(f.admin, "PUT", quota, map[string]any{"planId": nil, "overrides": over, "version": q.Version}, nil, 200, "")
	}
	f.decode(f.expect(f.admin, "GET", quota, nil, nil, 200, ""), &q)
	f.expect(f.admin, "PUT", quota, map[string]any{"planId": nil, "overrides": map[string]any{"containers": map[string]any{"soft": 1, "hard": 2}}, "version": q.Version}, nil, 400, "")
	setCaps(map[string]any{"containers": map[string]any{"hard": 2}})
	extra := map[string]any{"name": "extra", "image": "busybox:1.36", "memoryMb": 64, "cpus": 0.1, "pids": 10}
	body = f.expect(ann, "POST", base, extra, nil, 409, "")
	if !strings.Contains(string(body), `"kind":"containers"`) {
		t.Fatalf("the containers cap: %s", body)
	}
	f.expect(ben, "POST", base, map[string]any{"name": "extra", "image": "busybox:1.36", "memoryMb": 64, "cpus": 0.1, "pids": 10}, nil, 201, "") // bravo has no caps
	setCaps(map[string]any{"container_memory": map[string]any{"hard": 400 << 20}, "container_cpus": map[string]any{"hard": 1000}})
	body = f.expect(ann, "POST", base, extra, nil, 409, "")
	if !strings.Contains(string(body), `"kind":"container_memory"`) {
		t.Fatalf("the memory cap: %s", body)
	}
	f.expect(ann, "POST", "/api/tenant/stacks/"+created.ID+"/deploy", nil, nil, 200, "") // a redeploy replaces its own containers
	setCaps(map[string]any{"container_cpus": map[string]any{"hard": 800}})
	body = f.expect(ann, "POST", base, extra, nil, 409, "")
	if !strings.Contains(string(body), `"kind":"container_cpus"`) {
		t.Fatalf("the CPU cap: %s", body)
	}
	// Disk (stage 8): each of alpha's volumes takes 300 MiB on the server.
	setCaps(map[string]any{"container_disk": map[string]any{"hard": 200 << 20}})
	body = f.expect(ann, "POST", base, extra, nil, 409, "")
	if !strings.Contains(string(body), `"kind":"container_disk"`) || !strings.Contains(string(body), "of its 200 MiB of disk") {
		t.Fatalf("the disk cap: %s", body)
	}
	setCaps(map[string]any{"container_disk": map[string]any{"hard": 1 << 30}})
	f.expect(ann, "POST", base, map[string]any{"name": "roomy", "image": "busybox:1.36", "memoryMb": 8, "cpus": 0.01, "pids": 1}, nil, 201, "")
	// Shares of the shared server (stage 8): the lower of the plan's cap and
	// the tenant's share applies, and bravo, without a share, is not held.
	shares := "/api/tenancy/nodes/" + server + "/shares"
	setCaps(map[string]any{"containers": map[string]any{"hard": 50}})
	f.expect(f.admin, "PUT", fmt.Sprintf("%s/%d", shares, alphaID), map[string]any{"containers": -1, "version": 0}, nil, 400, "containers is 0 to 10000, or empty for no share")
	f.expect(f.admin, "PUT", fmt.Sprintf("%s/%d", shares, 1), map[string]any{"containers": 2, "version": 0}, nil, 404, "Tenant not found")
	f.expect(f.admin, "PUT", fmt.Sprintf("%s/%d", shares, alphaID), map[string]any{"containers": 2, "memory": 1 << 30, "version": 0}, nil, 200, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("%s/%d", shares, alphaID), map[string]any{"containers": 2, "version": 0}, nil, 409, "This share changed since you opened it; reload and try again")
	body = f.expect(ann, "POST", base, extra, nil, 409, "")
	if !strings.Contains(string(body), `"kind":"containers"`) || !strings.Contains(string(body), "limit of 2 containers") {
		t.Fatalf("the share's containers cap: %s", body)
	}
	var listed struct {
		Mode   string
		Shares []struct {
			TenantID   int64
			Containers *int64
			Memory     *int64
			Version    int
		}
	}
	f.decode(f.expect(f.admin, "GET", shares, nil, nil, 200, ""), &listed)
	if listed.Mode != "shared" || len(listed.Shares) != 1 || listed.Shares[0].TenantID != alphaID || *listed.Shares[0].Containers != 2 || listed.Shares[0].Version != 1 {
		t.Fatalf("shares: %+v", listed)
	}
	f.expect(ann, "GET", shares, nil, nil, 404, "")
	f.expect(ann, "PUT", fmt.Sprintf("%s/%d", shares, alphaID), map[string]any{"version": 1}, nil, 404, "")
	// Clearing every value ends the share's effect; the row stays.
	f.expect(f.admin, "PUT", fmt.Sprintf("%s/%d", shares, alphaID), map[string]any{"version": 1}, nil, 200, "")
	var shareRows int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM tenant_node_shares WHERE environment_id=$1::uuid AND containers IS NULL`, server).Scan(&shareRows); err != nil || shareRows != 1 {
		t.Fatalf("the cleared share: %d %v", shareRows, err)
	}
	setCaps(map[string]any{})
	if got := f.expect(ann, "GET", "/api/tenant/usage", nil, nil, 200, ""); strings.Contains(string(got), "container_memory") {
		t.Fatalf("per-server caps on the usage page: %s", got)
	}

	// Networks: at most eight of alpha's on the server, since every bridge
	// takes a subnet from the daemon's shared address pools. alpha has its
	// default network; seven more fit, and the ninth is refused with
	// nothing created.
	for i := 1; i <= 7; i++ {
		f.expect(ann, "POST", base, map[string]any{"name": fmt.Sprintf("net%d", i), "image": "busybox:1.36", "memoryMb": 8, "cpus": 0.01, "pids": 1, "network": fmt.Sprintf("n%d", i)}, nil, 201, "")
	}
	before = agent.recorded()
	f.expect(ann, "POST", base, map[string]any{"name": "net8", "image": "busybox:1.36", "memoryMb": 8, "cpus": 0.01, "pids": 1, "network": "n8"}, nil, 400, "Not allowed inside a tenant: more than 8 networks on one server (remove a Stack or a network first)")
	f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": server, "name": "wide", "definition": svc("")}, nil, 400, "Not allowed inside a tenant: more than 8 networks on one server (remove a Stack or a network first)")
	for _, task := range agent.since(before) {
		if task.Method != "GET" {
			t.Fatalf("a refused network reached the agent: %s %s", task.Method, task.Path)
		}
	}

	// A freeze on the server blocks every tenant write there with 423, and
	// nothing reaches the agent; archiving the freeze lifts it.
	now := time.Now().UTC()
	var freeze struct{ ID string }
	f.decode(f.expect(f.admin, "POST", "/api/changes/freezes", map[string]any{"title": "Tenant freeze", "mode": "block",
		"schedule": map[string]any{"strategy": "single", "active": true, "starts": now.Add(-time.Hour), "ends": now.Add(time.Hour)},
		"scope":    map[string]any{"servers": []string{server}}}, nil, 201, ""), &freeze)
	before = agent.recorded()
	f.expect(ann, "POST", base, map[string]any{"name": "frozen", "image": "busybox:1.36", "memoryMb": 8, "cpus": 0.01, "pids": 1}, nil, 423, "Changes on this server are paused by your provider right now. Try again later.")
	f.expect(otto, "POST", "/api/tenant/stacks/"+created.ID+"/deploy", nil, nil, 423, "Changes on this server are paused by your provider right now. Try again later.")
	f.expect(otto, "POST", base+"/"+made.ID+"/stop", nil, nil, 423, "Changes on this server are paused by your provider right now. Try again later.")
	f.expect(ann, "DELETE", "/api/tenant/stacks/"+created.ID, map[string]any{"confirm": "shop"}, nil, 423, "Changes on this server are paused by your provider right now. Try again later.")
	for _, task := range agent.since(before) {
		if task.Method != "GET" {
			t.Fatalf("a frozen write reached the agent: %s %s", task.Method, task.Path)
		}
	}
	f.expect(f.admin, "POST", "/api/changes/freezes/"+freeze.ID+"/archive", nil, nil, 200, "")
	f.expect(otto, "POST", base+"/"+made.ID+"/start", nil, nil, 200, "")

	// Suspended: reads go on, writes are refused, nothing reaches the agent.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", alphaID), map[string]string{"reason": "Invoice overdue"}, nil, 200, "")
	before = agent.recorded()
	f.expect(ann, "GET", "/api/tenant/stacks", nil, nil, 200, "")
	for _, w := range []struct{ method, path string }{{"POST", base + "/" + made.ID + "/stop"}, {"POST", "/api/tenant/stacks/" + created.ID + "/stop"}, {"POST", base}, {"DELETE", "/api/tenant/stacks/" + created.ID}} {
		f.expect(ann, w.method, w.path, map[string]any{}, nil, 403, "This tenant is suspended, so it is read-only. Its servers keep running. Contact your provider to restore it.")
	}
	onlyPortChecks(t, "a suspended tenant's write", agent.since(before))
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", alphaID), nil, nil, 200, "")

	// Support access reads and writes nothing.
	staff := anonymous()
	f.expect(staff, "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, nil, 200, "")
	var grant struct{ ID string }
	f.decode(f.expect(staff, "POST", fmt.Sprintf("/api/tenants/%d/support", alphaID), map[string]any{"reason": "Ticket 80: Stacks", "minutes": 15}, nil, 201, ""), &grant)
	f.expect(staff, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	f.expect(staff, "GET", "/api/tenant/stacks/"+created.ID, nil, nil, 200, "")
	// Support access acts as a viewer, so the role minimum refuses first.
	before = agent.recorded()
	f.expect(staff, "POST", "/api/tenant/stacks/"+created.ID+"/stop", nil, nil, 403, "")
	f.expect(staff, "POST", base+"/"+made.ID+"/stop", nil, nil, 403, "")
	f.expect(staff, "DELETE", base+"/"+made.ID, map[string]any{"confirm": "web"}, nil, 403, "")
	onlyPortChecks(t, "support access", agent.since(before))
	f.expect(staff, "POST", "/api/tenancy/support/"+grant.ID+"/end", nil, nil, 200, "")

	f.tenantMCP(cover, clean, ann, vera, server, made.ID, bravoMade.ID, agent)

	// Removal: typed confirmation, and only the tenant's own named volumes.
	f.expect(ann, "DELETE", base+"/"+made.ID, map[string]any{"confirm": "wrong", "volumes": true}, nil, 400, "Type the container's name to confirm")
	var removed struct{ RemovedVolumes, KeptVolumes []string }
	f.decode(f.expect(ann, "DELETE", base+"/"+made.ID, map[string]any{"confirm": "web", "volumes": true}, nil, 200, ""), &removed)
	if len(removed.RemovedVolumes) != 1 || removed.RemovedVolumes[0] != "data" {
		t.Fatalf("removed volumes %+v", removed)
	}
	f.expect(ann, "DELETE", "/api/tenant/stacks/"+created.ID, map[string]any{"confirm": "Shop"}, nil, 400, "Type the Stack's name to confirm")
	f.decode(f.expect(otto, "DELETE", "/api/tenant/stacks/"+created.ID, map[string]any{"confirm": "shop", "volumes": true}, nil, 200, ""), &removed)
	if len(removed.RemovedVolumes) != 1 || removed.RemovedVolumes[0] != "shop_data" {
		t.Fatalf("the Stack's removed volumes %+v", removed)
	}
	f.expect(ann, "GET", "/api/tenant/stacks/"+created.ID, nil, nil, 404, "Stack not found")
	agent.mu.Lock()
	bravoLeft := agent.containers[bravoMade.ID] != nil && agent.volumes[fmt.Sprintf("t%d-data", bravoID)] != nil
	agent.mu.Unlock()
	if !bravoLeft {
		t.Fatal("alpha's removals touched bravo's container or volume")
	}

	// Audited in alpha's Activity, and not in bravo's.
	activity := string(f.expect(ann, "GET", "/api/tenant/activity", nil, nil, 200, ""))
	for _, want := range []string{"tenancy.container.create", "tenancy.container.stop", "tenancy.stack.create", "tenancy.stack.update", "tenancy.stack.remove", "tenancy.container.remove"} {
		if !strings.Contains(activity, want) {
			t.Errorf("alpha's Activity lacks %s", want)
		}
	}
	if b := string(f.expect(ben, "GET", "/api/tenant/activity", nil, nil, 200, "")); strings.Contains(b, "tenancy.stack.") {
		t.Fatalf("bravo's Activity shows alpha's Stack: %s", b)
	}

	// Let the live events of alpha's last writes arrive before the caller
	// opens its own streams, which expect only what it writes next.
	time.Sleep(2 * time.Second)
	agent.mu.Lock()
	defer agent.mu.Unlock()
	if len(agent.violations) > 0 {
		t.Fatalf("tasks outside the policy reached the agent:\n%s", strings.Join(agent.violations, "\n"))
	}
	for _, task := range agent.tasks {
		if task.Tenant == "" && !platformRead(task) {
			t.Fatalf("a platform task reached the agent: %+v", task)
		}
	}
	t.Logf("the fake agent received %d tasks, all within the policy", len(agent.tasks))
}
