package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// fakeEngine is a small in-memory Docker (or Podman) engine: it creates,
// starts, inspects, kills and lists containers, and records every request.
// Extra handles other paths first.
type fakeEngine struct {
	mu         sync.Mutex
	containers map[string]map[string]any
	requests   []string
	next       int
	// Version is the /version body; Podman reports a Components entry.
	Version string
	Extra   func(w http.ResponseWriter, r *http.Request, path string, body []byte) bool
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{containers: map[string]map[string]any{}, Version: `{"ApiVersion":"1.47","Version":"27.0.0","Os":"linux","Arch":"amd64"}`}
}

func (f *fakeEngine) seen(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, r := range f.requests {
		if strings.HasPrefix(r, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func (f *fakeEngine) find(ref string) map[string]any {
	for id, c := range f.containers {
		if id == ref || c["Name"] == "/"+ref || strings.HasPrefix(id, ref) && len(ref) >= 12 {
			return c
		}
	}
	return nil
}

func (f *fakeEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	if i := strings.Index(path[1:], "/"); strings.HasPrefix(path, "/v1.") && i > 0 {
		path = path[i+1:]
	}
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, r.Method+" "+path+"?"+r.URL.RawQuery+" "+string(body))
	w.Header().Set("Content-Type", "application/json")
	if f.Extra != nil && f.Extra(w, r, path, body) {
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/version":
		io.WriteString(w, f.Version)
	case path == "/info":
		io.WriteString(w, `{"Name":"fake","NCPU":2,"MemTotal":1073741824,"OperatingSystem":"Fake Linux"}`)
	case path == "/containers/json":
		list := []map[string]any{}
		for id, c := range f.containers {
			state := c["State"].(map[string]any)
			status := "exited"
			if state["Running"] == true {
				status = "running"
			}
			list = append(list, map[string]any{"Id": id, "Names": []string{c["Name"].(string)}, "Image": c["Config"].(map[string]any)["Image"], "State": status, "Status": status, "Labels": c["Config"].(map[string]any)["Labels"]})
		}
		json.NewEncoder(w).Encode(list)
	case path == "/containers/create" && r.Method == "POST":
		var in map[string]any
		json.Unmarshal(body, &in)
		name := r.URL.Query().Get("name")
		if f.find(name) != nil {
			w.WriteHeader(409)
			io.WriteString(w, `{"message":"name in use"}`)
			return
		}
		f.next++
		id := strings.Repeat("0", 60) + strconv.Itoa(1000+f.next)
		host, _ := in["HostConfig"].(map[string]any)
		delete(in, "HostConfig")
		f.containers[id] = map[string]any{"Id": id, "Name": "/" + name, "Config": in, "HostConfig": host, "State": map[string]any{"Running": false, "Status": "created"}, "Mounts": []any{}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}}
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case len(parts) == 3 && parts[0] == "containers":
		c := f.find(parts[1])
		if c == nil {
			w.WriteHeader(404)
			io.WriteString(w, `{"message":"No such container"}`)
			return
		}
		state := c["State"].(map[string]any)
		switch parts[2] {
		case "json":
			json.NewEncoder(w).Encode(c)
		case "start":
			state["Running"], state["Status"] = true, "running"
			w.WriteHeader(204)
		case "stop", "kill":
			if state["Running"] != true {
				w.WriteHeader(409)
				io.WriteString(w, `{"message":"container is not running"}`)
				return
			}
			state["Running"], state["Status"] = false, "exited"
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"message":"unsupported"}`)
		}
	default:
		w.WriteHeader(404)
		io.WriteString(w, `{"message":"unsupported"}`)
	}
}

// infraFixture is a Core on a disposable schema with a signed-in
// administrator and a Docker environment served by engine over mutual TLS.
type infraFixture struct {
	t      *testing.T
	ctx    context.Context
	app    *App
	srv    *httptest.Server
	admin  *http.Client
	env    string
	engine *httptest.Server
	ca     string
	key    string
	// stopJobs stops Core's jobs dispatcher, for a test that reads
	// executions it made up: the dispatcher's watchdog would finish a
	// made-up running one, which nothing in this process runs.
	stopJobs func()
}

func newInfraFixture(t *testing.T, name string, engine http.Handler, before ...func(*App)) *infraFixture {
	t.Helper()
	return newInfraFixtureWith(t, name, engine, Options{StartLeaderLater: true}, before...)
}

// newInfraFixtureWith is newInfraFixture with Core's options, such as a
// Valkey. before sets fields of Core that its background work reads, which
// a test must not change once that work has started.
func newInfraFixtureWith(t *testing.T, name string, engine http.Handler, opts Options, before ...func(*App)) *infraFixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// A bound for the whole test, setup included, which takes minutes on a
	// busy runner; go test's -timeout is the real limit.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	t.Cleanup(cancel)
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rootDB.Close)
	schema := name + "_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	// Hundreds of migrations each waited for the disk, which on a busy one
	// took longer than any limit here. A test survives no crash anyway.
	q.Set("synchronous_commit", "off")
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	workerCtx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	app.Jobs.PollInterval = 20 * time.Millisecond
	for _, set := range before {
		set(app)
	}
	startLeader(t, app)
	go func() { defer close(done); app.Jobs.Run(workerCtx) }()
	stopJobs := func() { stop(); <-done }
	t.Cleanup(stopJobs)
	f := &infraFixture{t: t, ctx: ctx, app: app, srv: httptest.NewServer(app), stopJobs: stopJobs}
	t.Cleanup(f.srv.Close)
	jar, _ := cookiejar.New(nil)
	f.admin = &http.Client{Jar: jar}
	f.call(f.admin, "POST", "/api/auth/setup", map[string]string{"username": "infra-admin", "password": "infra-long-password", "setupToken": "setup"}, 200)
	if engine != nil {
		f.engine = httptest.NewTLSServer(engine)
		t.Cleanup(f.engine.Close)
		cert := f.engine.TLS.Certificates[0]
		der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		f.ca = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
		f.key = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		f.env = f.addEngine("engine", f.engine.URL)
	}
	return f
}

// addEngine adds a Docker environment at endpoint with the fixture's TLS.
func (f *infraFixture) addEngine(name, endpoint string) string {
	var env struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": name, "endpoint": endpoint, "tags": []string{}, "tls": map[string]string{"ca": f.ca, "certificate": f.ca, "key": f.key}}, 200), &env)
	return env.ID
}

// user creates a user with role and returns a signed-in client.
func (f *infraFixture) user(name, role string) *http.Client {
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-long-password", "role": role}, 201)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	f.call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-long-password"}, 200)
	return c
}

func (f *infraFixture) call(c *http.Client, method, path string, body any, want int) []byte {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		f.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	return data
}

func (f *infraFixture) decode(b []byte, v any) {
	f.t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		f.t.Fatalf("%v: %s", err, b)
	}
}

// wait follows an accepted execution until it finishes and returns its
// state and output.
func (f *infraFixture) wait(accepted []byte) (string, string) {
	f.t.Helper()
	var job struct{ ID string }
	f.decode(accepted, &job)
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		var j struct {
			State  string
			Output string
			Error  string
		}
		f.decode(f.call(f.admin, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
		switch j.State {
		case "succeeded", "failed", "cancelled":
			return j.State, j.Output + j.Error
		}
	}
	f.t.Fatal("execution did not finish")
	return "", ""
}
