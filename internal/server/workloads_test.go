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

	"wemanageit/internal/platform"
)

// fakeWorkloads is a Docker engine with a standalone container (web) and a
// Compose project (shop) with two services, for logs, inspection, commands
// and container creation.
type fakeWorkloads struct {
	mu      sync.Mutex
	created []map[string]any
	exit    int
}

var (
	webID  = strings.Repeat("a", 64)
	apiID  = strings.Repeat("b", 64)
	dbID   = strings.Repeat("c", 64)
	idleID = strings.Repeat("d", 64)
	execID = strings.Repeat("e", 64)
)

func frames(lines ...string) []byte {
	var b bytes.Buffer
	for i, l := range lines {
		h := make([]byte, 8)
		h[0] = byte(1 + i%2)
		binary.BigEndian.PutUint32(h[4:], uint32(len(l)+1))
		b.Write(h)
		b.WriteString(l + "\n")
	}
	return b.Bytes()
}

func (f *fakeWorkloads) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	w.Header().Set("Content-Type", "application/json")
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case path == "/containers/json":
		fmt.Fprintf(w, `[{"Id":%q,"Names":["/web"],"State":"running","Labels":{}},
 {"Id":%q,"Names":["/shop-api-1"],"State":"running","Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"api"}},
 {"Id":%q,"Names":["/shop-db-1"],"State":"running","Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"db"}}]`, webID, apiID, dbID)
	case path == "/containers/"+webID+"/json" || path == "/containers/"+idleID+"/json":
		running := path == "/containers/"+webID+"/json"
		id := strings.Split(path, "/")[2]
		fmt.Fprintf(w, `{"Id":%q,"Name":"/web","Config":{"Image":"nginx:1","Env":["PASSWORD=hunter2","MODE=prod"],"Labels":{}},"HostConfig":{"RestartPolicy":{"Name":"no"},"NetworkMode":"bridge"},"State":{"Running":%t},"NetworkSettings":{"Networks":{"bridge":{}}}}`, id, running)
	case strings.HasSuffix(path, "/logs"):
		q := r.URL.Query()
		if q.Get("timestamps") != "true" || q.Get("tail") == "" {
			w.WriteHeader(400)
			return
		}
		switch strings.Split(path, "/")[2] {
		case webID:
			w.Write(frames("2026-10-08T10:00:01.000000000Z starting", "2026-10-08T10:00:02.000000000Z ERROR disk full", "2026-10-08T10:00:03.000000000Z recovered"))
		case apiID:
			w.Write(frames("2026-10-08T10:00:02.500000000Z api ready", "2026-10-08T10:00:04.000000000Z api error"))
		case dbID:
			w.Write(frames("2026-10-08T10:00:01.500000000Z db ready"))
		}
	case path == "/containers/"+webID+"/exec":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		if in["AttachStdout"] != true || in["Tty"] != false {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q}`, execID)
	case path == "/exec/"+execID+"/start":
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		w.Write(frames("hello from the container", "a warning"))
	case path == "/exec/"+execID+"/json":
		fmt.Fprintf(w, `{"ExitCode":%d,"Running":false}`, f.exit)
	case path == "/containers/create":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.created = append(f.created, in)
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q}`, strings.Repeat("f", 64))
	default:
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"message":"no such route %s"}`, path)
	}
}

func TestWorkloadLogsInspectionAndCommands(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fake := &fakeWorkloads{}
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
	schema := "workloads_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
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
	admin, operator, viewer := client(), client(), client()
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
	finish := func(data []byte) (string, string) {
		t.Helper()
		var j struct{ ID, State, Output, Error string }
		json.Unmarshal(data, &j)
		for i := 0; i < 300; i++ {
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+j.ID, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" {
				return j.State, j.Output + j.Error
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("job did not finish: %+v", j)
		return "", ""
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "work-admin", "password": "work-long-password", "setupToken": "setup"}, 200)
	for name, c := range map[string]*http.Client{"work-operator": operator, "work-viewer": viewer} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": strings.TrimPrefix(name, "work-")}, 201)
		call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
	}
	var env struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "engine", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": key}}, 200), &env)
	base := "/api/environments/" + env.ID + "/containers/"

	type logs struct {
		Logs           string
		Lines, Matched int
		Limited        bool
	}
	read := func(c *http.Client, path string) logs {
		var l logs
		json.Unmarshal(call(c, "GET", path, nil, 200), &l)
		return l
	}
	settings := func(change map[string]any) {
		var s map[string]any
		json.Unmarshal(call(admin, "GET", "/api/settings", nil, 200), &s)
		for k, v := range change {
			s[k] = v
		}
		call(admin, "PUT", "/api/settings", s, 200)
	}

	// Logs: operators by default, searchable, then opened to viewers.
	if l := read(operator, base+webID+"/logs?q=error&ignoreCase=true&timestamps=false"); l.Logs != "ERROR disk full\n" || l.Lines != 3 || l.Matched != 1 {
		t.Fatalf("searched logs %+v", l)
	}
	if l := read(operator, base+webID+"/logs?q=%5Er.%2Ad%24&regex=true"); l.Matched != 1 || !strings.HasPrefix(l.Logs, "2026-10-08T10:00:03.000000000Z recovered") {
		t.Fatalf("regex logs %+v", l)
	}
	call(viewer, "GET", base+webID+"/logs", nil, 403)
	call(operator, "GET", base+webID+"/logs?tail=0", nil, 400)
	call(operator, "GET", base+webID+"/logs?q=(&regex=true", nil, 400)
	settings(map[string]any{"logsRole": "viewer"})
	read(viewer, base+webID+"/logs")
	call(admin, "PUT", "/api/settings", map[string]any{"instanceName": "x", "refreshSeconds": 15, "logsRole": "everyone"}, 400)

	// Compose service logs merge containers in time order.
	stackID := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'shop',$3)`, stackID, env.ID, vault.Seal("services: {}\n")); err != nil {
		t.Fatal(err)
	}
	if l := read(viewer, "/api/stacks/"+stackID+"/logs?timestamps=false"); l.Logs != "shop-db-1 | db ready\nshop-api-1 | api ready\nshop-api-1 | api error\n" || l.Lines != 3 {
		t.Fatalf("stack logs %+v", l)
	}
	if l := read(viewer, "/api/stacks/"+stackID+"/logs?service=api&q=error&timestamps=false"); l.Logs != "shop-api-1 | api error\n" || l.Lines != 2 {
		t.Fatalf("service logs %+v", l)
	}
	if l := read(viewer, "/api/stacks/"+stackID+"/logs?tail=2&timestamps=false"); l.Logs != "shop-api-1 | api ready\nshop-api-1 | api error\n" || !l.Limited {
		t.Fatalf("tail across containers %+v", l)
	}
	call(viewer, "GET", "/api/stacks/"+stackID+"/logs?service=bad%20name", nil, 400)

	// Inspection masks environment values; revealing is for administrators.
	inspect := func(c *http.Client, query string, want int) string {
		return string(call(c, "GET", base+webID+"/inspect"+query, nil, want))
	}
	if body := inspect(admin, "", 200); !strings.Contains(body, `"PASSWORD=••••••"`) || strings.Contains(body, "hunter2") {
		t.Fatalf("masked inspection %s", body)
	}
	inspect(operator, "", 403)
	settings(map[string]any{"inspectRole": "operator"})
	if body := inspect(operator, "", 200); strings.Contains(body, "hunter2") {
		t.Fatal("operator saw an environment value")
	}
	inspect(operator, "?reveal=true", 403)
	if body := inspect(admin, "?reveal=true", 200); !strings.Contains(body, "PASSWORD=hunter2") {
		t.Fatalf("revealed inspection %s", body)
	}
	settings(map[string]any{"maskEnvironment": true})
	inspect(admin, "?reveal=true", 403)
	var reveals int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='container.inspect.reveal'`).Scan(&reveals)
	if reveals != 1 {
		t.Fatalf("reveal audits %d", reveals)
	}

	// Commands run as executions with streamed output and exit status.
	call(operator, "POST", base+webID+"/exec", map[string]any{"command": "echo hi", "shell": true}, 403)
	call(admin, "POST", base+webID+"/exec", map[string]any{"command": ""}, 400)
	call(admin, "POST", base+idleID+"/exec", map[string]any{"command": "true"}, 409)
	state, output := finish(call(admin, "POST", base+webID+"/exec", map[string]any{"command": "echo hi", "shell": true}, 202))
	if state != "succeeded" || !strings.Contains(output, "$ /bin/sh -c echo hi") || !strings.Contains(output, "hello from the container\na warning\n") {
		t.Fatalf("command %s: %s", state, output)
	}
	fake.mu.Lock()
	fake.exit = 3
	fake.mu.Unlock()
	if state, output = finish(call(admin, "POST", base+webID+"/exec", map[string]any{"args": []string{"ls", "/missing"}}, 202)); state != "failed" || !strings.Contains(output, "status 3") {
		t.Fatalf("failing command %s: %s", state, output)
	}
	call(admin, "PUT", "/api/terminals/settings", map[string]any{"serverEnabled": true, "containerEnabled": false, "defaultShell": "/bin/sh", "idleMinutes": 60}, 200)
	call(admin, "POST", base+webID+"/exec", map[string]any{"command": "true"}, 403)

	// Additional docker run options and deployments from a build.
	call(admin, "POST", "/api/environments/"+env.ID+"/containers", map[string]any{"name": "limited", "image": "nginx:1", "restart": "no", "args": []string{"-p", "80:80"}}, 400)
	if state, output = finish(call(admin, "POST", "/api/environments/"+env.ID+"/containers", map[string]any{"name": "limited", "image": "nginx:1", "restart": "no", "args": []string{"--memory", "256m", "--cap-drop", "ALL"}}, 202)); state != "succeeded" {
		t.Fatalf("create with options %s", output)
	}
	var owner string
	db.QueryRow(ctx, `SELECT id FROM users WHERE username='work-admin'`).Scan(&owner)
	built, unbuilt := platform.ID(), platform.ID()
	for id, images := range map[string]string{built: `["registry.example.org/team/app:7"]`, unbuilt: `[]`} {
		if _, err = db.Exec(ctx, `INSERT INTO builds(id,name,environment_id,source,image,owner_id,last_images) VALUES($1,$2,$3,'inline','registry.example.org/team/app',$4,$5)`, id, "app-"+id[:8], env.ID, owner, images); err != nil {
			t.Fatal(err)
		}
	}
	call(admin, "POST", "/api/environments/"+env.ID+"/containers", map[string]any{"name": "app", "image": "", "restart": "no", "build": unbuilt}, 400)
	if state, output = finish(call(admin, "POST", "/api/environments/"+env.ID+"/containers", map[string]any{"name": "app", "image": "", "restart": "no", "build": built}, 202)); state != "succeeded" {
		t.Fatalf("create from build %s", output)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.created) != 2 {
		t.Fatalf("created %d containers", len(fake.created))
	}
	host := fake.created[0]["HostConfig"].(map[string]any)
	labels := fake.created[0]["Labels"].(map[string]any)
	if host["Memory"] != float64(256<<20) || fmt.Sprint(host["CapDrop"]) != "[ALL]" || labels["io.wemanageit.run-args"] != `["--memory","256m","--cap-drop","ALL"]` {
		t.Fatalf("created with options %v", fake.created[0])
	}
	if fake.created[1]["Image"] != "registry.example.org/team/app:7" || fake.created[1]["Labels"].(map[string]any)["io.wemanageit.build"] != built {
		t.Fatalf("created from build %v", fake.created[1])
	}
}
