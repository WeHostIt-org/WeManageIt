package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/binary"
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

	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/platform"
)

// fakeEdge is a Docker engine that runs Edge job containers by echoing
// their command.
type fakeEdge struct {
	mu      sync.Mutex
	created []map[string]any
	removed int
}

func (f *fakeEdge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	w.Header().Set("Content-Type", "application/json")
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case strings.HasPrefix(path, "/images/") && strings.HasSuffix(path, "/json"):
		fmt.Fprint(w, `{"Id":"sha256:abc"}`)
	case path == "/containers/create":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.created = append(f.created, in)
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":"c%d"}`, len(f.created))
	case strings.HasSuffix(path, "/start"):
		w.WriteHeader(204)
	case strings.HasSuffix(path, "/logs"):
		in := f.created[len(f.created)-1]
		cmd := in["Cmd"].([]any)
		line := []byte("ran: " + cmd[len(cmd)-1].(string) + "\n")
		header := make([]byte, 8)
		header[0] = 1
		binary.BigEndian.PutUint32(header[4:], uint32(len(line)))
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		w.Write(append(header, line...))
	case strings.HasSuffix(path, "/wait"):
		fmt.Fprint(w, `{"StatusCode":0}`)
	case r.Method == "DELETE":
		f.removed++
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
		fmt.Fprint(w, `{"message":"not found"}`)
	}
}

// TestFleets covers environment and Edge groups, group-wide access, fleet
// deployments with per-group and per-device variables, governance policies
// with enforcement, drift and remediation, and Edge jobs.
func TestFleets(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	// Compose deploys fail at once without a docker CLI, instead of running
	// one against the fake engines.
	t.Setenv("PATH", t.TempDir())
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "fleets_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator, outsider, viewer := client(), client(), client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "fleet-admin", "password": "fleet-long-password", "setupToken": "setup"}, 200)
	userID := map[string]string{}
	for name, c := range map[string]*http.Client{"fleet-operator": operator, "fleet-outsider": outsider, "fleet-viewer": viewer} {
		role := "operator"
		if name == "fleet-viewer" {
			role = "viewer"
		}
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": role}, 201)
		call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
		var id string
		db.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id)
		userID[name] = id
	}

	// Three Docker engines: two stores tagged site, one lab. Each has its own
	// address, so their Compose executions do not share a lock.
	fake := &fakeEdge{}
	envs := map[string]string{}
	for _, e := range []struct {
		name string
		tags []string
	}{{"store-1", []string{"site"}}, {"store-2", []string{"site", "eu"}}, {"lab", []string{"lab"}}} {
		engine := httptest.NewTLSServer(fake)
		defer engine.Close()
		cert := engine.TLS.Certificates[0]
		der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
		key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		envs[e.name] = idOf(call(admin, "POST", "/api/environments", map[string]any{"name": e.name, "endpoint": engine.URL, "tags": e.tags, "tls": map[string]string{"ca": ca, "certificate": ca, "key": key}}, 200))
	}

	// Groups: tags select members; Edge groups hold agent servers only.
	call(admin, "POST", "/api/fleets/groups", map[string]any{"name": "edge", "kind": "edge", "environmentIds": []string{envs["lab"]}}, 400)
	call(admin, "POST", "/api/fleets/groups", map[string]any{"name": "bad", "purpose": "planet"}, 400)
	call(operator, "POST", "/api/fleets/groups", map[string]any{"name": "stores"}, 403)
	var preview []fleets.Member
	json.Unmarshal(call(admin, "POST", "/api/fleets/preview", map[string]any{"name": "x", "matchTags": []string{"site", "eu"}, "matchMode": "all"}, 200), &preview)
	if len(preview) != 1 || preview[0].Name != "store-2" {
		t.Fatalf("preview %+v", preview)
	}
	var stores fleets.Group
	json.Unmarshal(call(admin, "POST", "/api/fleets/groups", map[string]any{"name": "stores", "purpose": "site", "matchTags": []string{"site"}, "variables": map[string]string{"REGION": "us"}}, 200), &stores)
	if len(stores.Members) != 2 || stores.Members[0].Name != "store-1" || stores.Members[0].Explicit {
		t.Fatalf("stores %+v", stores)
	}
	stage := idOf(call(admin, "POST", "/api/fleets/groups", map[string]any{"name": "staging", "purpose": "stage", "environmentIds": []string{envs["lab"]}}, 200))
	call(admin, "PUT", "/api/fleets/groups/"+stores.ID, map[string]any{"name": "stores", "purpose": "site", "matchTags": []string{"site"}, "version": 99}, 409)
	call(admin, "PUT", "/api/fleets/devices/"+envs["store-2"]+"/variables", map[string]any{"variables": map[string]string{"TAG": "2.0", "REGION": "eu"}}, 200)
	call(admin, "PUT", "/api/fleets/devices/"+envs["store-2"]+"/variables", map[string]any{"variables": map[string]string{"bad name": "x"}}, 400)

	// Registries can be limited to groups; one scope per address.
	registry := map[string]any{"name": "stores registry", "provider": "custom", "address": "registry.example.org", "username": "bot", "secret": "token", "groupIds": []string{stores.ID}}
	call(admin, "POST", "/api/registries", registry, 200)
	registry["name"], registry["groupIds"] = "missing group", []string{platform.ID()}
	call(admin, "POST", "/api/registries", registry, 400)
	registry["name"], registry["groupIds"] = "same group", []string{stores.ID}
	call(admin, "POST", "/api/registries", registry, 409)
	var regs []struct{ GroupIDs []string }
	json.Unmarshal(call(admin, "GET", "/api/registries", nil, 200), &regs)
	if len(regs) != 1 || len(regs[0].GroupIDs) != 1 {
		t.Fatalf("registries %+v", regs)
	}

	// Group-wide access: operator on stores; viewers never operate.
	call(admin, "PUT", "/api/fleets/groups/"+stores.ID+"/access", map[string]any{"grants": []map[string]string{{"userId": userID["fleet-operator"], "role": "operator"}, {"userId": userID["fleet-viewer"], "role": "operator"}}}, 200)
	call(admin, "PUT", "/api/fleets/groups/"+stores.ID+"/access", map[string]any{"grants": []map[string]string{{"userId": userID["fleet-operator"], "role": "owner"}}}, 400)
	var seen []fleets.Group
	json.Unmarshal(call(operator, "GET", "/api/fleets/groups", nil, 200), &seen)
	if len(seen) != 1 || seen[0].Role != "operator" || len(seen[0].Variables) != 0 {
		t.Fatalf("operator groups %+v", seen)
	}
	json.Unmarshal(call(outsider, "GET", "/api/fleets/groups", nil, 200), &seen)
	if len(seen) != 0 {
		t.Fatalf("outsider groups %+v", seen)
	}

	// A fleet deployment renders per environment.
	compose := "services:\n  web:\n    image: registry.example.org/web:${TAG:-1.0}\n    environment:\n      REGION: ${REGION}\n      SITE: $WMI_ENVIRONMENT\n      RUNTIME: ${LATER}\n"
	call(admin, "POST", "/api/fleets/deployments", map[string]any{"name": "web", "project": "Bad Project", "groupIds": []string{stores.ID}, "compose": compose}, 400)
	call(admin, "POST", "/api/fleets/deployments", map[string]any{"name": "web", "project": "web", "compose": compose}, 400)
	var dep fleets.Deployment
	json.Unmarshal(call(admin, "POST", "/api/fleets/deployments", map[string]any{"name": "web", "project": "web", "groupIds": []string{stores.ID}, "compose": compose}, 200), &dep)
	var plan fleets.FleetPlan
	json.Unmarshal(call(operator, "GET", "/api/fleets/deployments/"+dep.ID+"/plan", nil, 200), &plan)
	if plan.Summary["create"] != 2 || len(plan.Targets) != 2 || plan.Targets[1].Missing[0] != "LATER" {
		t.Fatalf("plan %+v", plan)
	}
	call(outsider, "GET", "/api/fleets/deployments/"+dep.ID+"/plan", nil, 403)
	call(viewer, "POST", "/api/fleets/deployments/"+dep.ID+"/deploy", nil, 403)
	var started fleets.Started
	json.Unmarshal(call(operator, "POST", "/api/fleets/deployments/"+dep.ID+"/deploy", nil, 202), &started)
	if len(started.Jobs) != 2 {
		t.Fatalf("started %+v", started)
	}
	// Compose itself fails without a docker CLI; the stacks are saved.
	for _, j := range started.Jobs {
		waitJob(t, call, admin, j.JobID)
	}
	saved := func(env string) (string, string) {
		var id, sealed string
		if err := db.QueryRow(ctx, `SELECT id::text,definition FROM stacks WHERE environment_id::text=$1 AND name='web'`, env).Scan(&id, &sealed); err != nil {
			t.Fatalf("stack on %s: %v", env, err)
		}
		def, _ := vault.Open(sealed)
		return id, def
	}
	_, one := saved(envs["store-1"])
	two2ID, two := saved(envs["store-2"])
	if !strings.Contains(one, "web:1.0") || !strings.Contains(one, "REGION: us") || !strings.Contains(one, "SITE: store-1") || !strings.Contains(one, "RUNTIME: ${LATER}") {
		t.Fatalf("store-1 definition %s", one)
	}
	if !strings.Contains(two, "web:2.0") || !strings.Contains(two, "REGION: eu") {
		t.Fatalf("store-2 definition %s", two)
	}
	json.Unmarshal(call(admin, "GET", "/api/fleets/deployments/"+dep.ID+"/plan", nil, 200), &plan)
	if plan.Summary["unchanged"] != 2 {
		t.Fatalf("replan %+v", plan)
	}
	// A second deployment of the same project is blocked on these targets.
	other := idOf(call(admin, "POST", "/api/fleets/deployments", map[string]any{"name": "web-copy", "project": "web", "environmentIds": []string{envs["store-1"]}, "compose": compose}, 200))
	json.Unmarshal(call(admin, "GET", "/api/fleets/deployments/"+other+"/plan", nil, 200), &plan)
	if plan.Targets[0].Action != "blocked" || !strings.Contains(plan.Targets[0].Problem, "web") {
		t.Fatalf("claimed %+v", plan)
	}
	call(admin, "DELETE", "/api/fleets/deployments/"+other, nil, 200)

	// Governance: an audit-only policy reports; enforcing it blocks.
	rules := map[string]any{"registries": map[string]any{"allowed": []string{"docker.io"}}, "docker": map[string]any{"requireRestartPolicy": true}}
	var findings []fleets.Finding
	json.Unmarshal(call(admin, "POST", "/api/fleets/policies/test", map[string]any{"rules": rules, "kind": "compose", "text": "services:\n  a:\n    image: nginx\n    restart: always\n    privileged: true\n"}, 200), &findings)
	if len(findings) != 0 {
		t.Fatalf("clean compose %+v", findings)
	}
	json.Unmarshal(call(admin, "POST", "/api/fleets/policies/test", map[string]any{"rules": map[string]any{"kubernetes": map[string]any{"forbidDefaultNamespace": true, "requireResourceLimits": true}}, "kind": "kubernetes",
		"text": "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  template:\n    spec:\n      containers:\n      - name: api\n        image: nginx\n"}, 200), &findings)
	if len(findings) != 2 {
		t.Fatalf("manifest findings %+v", findings)
	}
	policy := fleets.Policy{}
	json.Unmarshal(call(admin, "POST", "/api/fleets/policies", map[string]any{"name": "stores baseline", "groupIds": []string{stores.ID}, "rules": rules}, 200), &policy)
	var report fleets.Report
	json.Unmarshal(call(admin, "POST", "/api/fleets/policies/"+policy.ID+"/check", nil, 200), &report)
	if report.Environments != 2 || len(report.Findings) != 4 || len(report.Drift) != 0 {
		t.Fatalf("audit report %+v", report)
	}
	policy.Enforce = true
	json.Unmarshal(call(admin, "PUT", "/api/fleets/policies/"+policy.ID, policy, 200), &policy)
	json.Unmarshal(call(admin, "GET", "/api/fleets/deployments/"+dep.ID+"/plan", nil, 200), &plan)
	if plan.Summary["blocked"] != 2 || len(plan.Targets[0].Findings) != 2 {
		t.Fatalf("enforced plan %+v", plan)
	}
	// Stack deploys on the group's environments are refused too.
	var job struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/stacks/"+two2ID+"/deploy", nil, 202), &job)
	if j := waitJob(t, call, admin, job.ID); j.State != "failed" || !strings.Contains(j.Output, "Blocked by governance policy") {
		t.Fatalf("enforced stack deploy %+v", j)
	}
	policy.Enforce = false
	json.Unmarshal(call(admin, "PUT", "/api/fleets/policies/"+policy.ID, policy, 200), &policy)

	// Drift: a saved stack edited by hand is detected and remediated.
	var stackVersion int
	db.QueryRow(ctx, `SELECT version FROM stacks WHERE id::text=$1`, two2ID).Scan(&stackVersion)
	call(admin, "PUT", "/api/stacks/"+two2ID, map[string]any{"environmentId": envs["store-2"], "name": "web", "definition": "services:\n  web:\n    image: nginx\n", "version": stackVersion}, 200)
	json.Unmarshal(call(admin, "POST", "/api/fleets/policies/"+policy.ID+"/check", nil, 200), &report)
	if len(report.Drift) != 1 || report.Drift[0].Environment != "store-2" || report.Drift[0].State != "changed" {
		t.Fatalf("drift %+v", report)
	}
	var remediated struct{ Jobs []fleets.Target }
	json.Unmarshal(call(admin, "POST", "/api/fleets/policies/"+policy.ID+"/remediate", nil, 202), &remediated)
	if _, def := saved(envs["store-2"]); len(remediated.Jobs) != 1 || def != two {
		t.Fatalf("remediation %+v %s", remediated, def)
	}

	// Edge jobs run on every targeted server and keep their history.
	call(admin, "POST", "/api/fleets/edge-jobs", map[string]any{"name": "uptime", "script": "uptime", "groupIds": []string{stores.ID}, "schedule": "every day"}, 400)
	call(admin, "POST", "/api/fleets/edge-jobs", map[string]any{"name": "uptime", "script": "uptime", "image": "Not An Image", "groupIds": []string{stores.ID}}, 400)
	var ej fleets.EdgeJob
	json.Unmarshal(call(admin, "POST", "/api/fleets/edge-jobs", map[string]any{"name": "uptime", "script": "uptime", "groupIds": []string{stores.ID}, "schedule": "0 3 * * *", "timezone": "Europe/Paris", "enabled": true}, 200), &ej)
	if ej.NextRun == nil || ej.NextRun.Before(time.Now()) {
		t.Fatalf("next run %+v", ej)
	}
	call(outsider, "POST", "/api/fleets/edge-jobs/"+ej.ID+"/run", nil, 403)
	var run fleets.EdgeRun
	json.Unmarshal(call(operator, "POST", "/api/fleets/edge-jobs/"+ej.ID+"/run", nil, 202), &run)
	if len(run.Targets) != 2 {
		t.Fatalf("run %+v", run)
	}
	for _, target := range run.Targets {
		if j := waitJob(t, call, admin, target.ExecutionID); j.State != "succeeded" || !strings.Contains(j.Output, "ran: uptime") {
			t.Fatalf("edge execution %+v", j)
		}
	}
	// A scheduled run that is due starts once.
	db.Exec(ctx, `UPDATE fleet_edge_jobs SET next_run=now()-interval '1 minute' WHERE id::text=$1`, ej.ID)
	app.Fleets.RunSchedulesNow(ctx)
	var runs []fleets.EdgeRun
	json.Unmarshal(call(operator, "GET", "/api/fleets/edge-jobs/"+ej.ID+"/runs", nil, 200), &runs)
	if len(runs) != 2 || runs[0].Trigger != "schedule" {
		t.Fatalf("runs %+v", runs)
	}
	for _, target := range runs[0].Targets {
		waitJob(t, call, admin, target.ExecutionID)
	}
	fake.mu.Lock()
	host := fake.created[0]["HostConfig"].(map[string]any)
	fake.mu.Unlock()
	if host["Privileged"] == true {
		t.Fatalf("container job ran privileged: %+v", host)
	}

	// Groups in use cannot be deleted; unused ones can.
	call(admin, "DELETE", "/api/fleets/groups/"+stores.ID, nil, 409)
	call(admin, "DELETE", "/api/fleets/groups/"+stage, nil, 200)
}

type jobState struct {
	State  string
	Output string
}

func waitJob(t *testing.T, call func(*http.Client, string, string, any, int) []byte, c *http.Client, id string) jobState {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		var j jobState
		json.Unmarshal(call(c, "GET", "/api/jobs/"+id, nil, 200), &j)
		if j.State != "pending" && j.State != "running" {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still %s", id, j.State)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
