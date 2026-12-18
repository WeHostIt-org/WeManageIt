package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
)

// backupFixture is Core over TLS with a real enrolled agent that runs real
// restic, and a Docker socket that answers volume lists, for backup and
// recovery tests.
type backupFixture struct {
	t      *testing.T
	ctx    context.Context
	app    *App
	srv    *httptest.Server
	db     *pgxpool.Pool
	dir    string
	restic string
	// server is the agent's environment ID.
	server string
	admin  *http.Client
	mu     sync.Mutex
	vols   []map[string]string
	// containers are the running containers Docker reports.
	containers []any
	// docker, when set, answers every Docker API request instead.
	docker http.HandlerFunc
	// agent is the running agent's configuration and stop function.
	agentConfig agent.Config
	stopAgent   func()
}

// startAgent starts the agent with its saved identity.
func (f *backupFixture) startAgent() {
	worker, err := agent.New(f.agentConfig)
	if err != nil {
		f.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	// Stopping twice (a test that stopped the agent, then its cleanup) is
	// one stop, and a stop that does not end fails the test instead of
	// holding it until go test's own timeout.
	var once sync.Once
	f.stopAgent = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Minute):
				f.t.Error("the agent did not stop within 2 minutes")
			}
		})
	}
}

// tool finds an executable from its WMI_TEST_ variable or PATH, or skips.
func tool(t *testing.T, env, name string) string {
	t.Helper()
	if v := os.Getenv(env); v != "" {
		name = v
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s required (set %s)", name, env)
	}
	return p
}

func newBackupFixture(t *testing.T, configure ...func(*agent.Config)) *backupFixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	f := &backupFixture{t: t, restic: tool(t, "WMI_TEST_RESTIC", "restic"), dir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	t.Cleanup(cancel)
	f.ctx = ctx
	socket := filepath.Join(f.dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	docker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if override := f.docker; override != nil {
			f.mu.Unlock()
			override(w, r)
			return
		}
		defer f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/version") {
			json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.45"})
			return
		}
		if strings.Contains(r.URL.Path, "/containers/json") {
			list := f.containers
			if list == nil {
				list = []any{}
			}
			json.NewEncoder(w).Encode(list)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Volumes": f.vols})
	})}
	go docker.Serve(listener)
	t.Cleanup(func() { docker.Close() })

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "backup_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if f.db, err = platform.OpenDatabase(ctx, u.String()); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{41}, 32))
	if f.app, err = New(f.db, vault, "setup", t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewTLSServer(f.app)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() {
		stopWorker()
		<-workerDone
		f.srv.Close()
		f.app.Close()
		f.db.Close()
		rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		rootDB.Close()
	})
	jar, _ := cookiejar.New(nil)
	c := *f.srv.Client()
	c.Jar = jar
	f.admin = &c
	f.call("POST", "/api/auth/setup", map[string]string{"username": "backup-admin", "password": "backup-long-password", "setupToken": "setup"}, 200)

	var key struct{ Key string }
	json.Unmarshal(f.call("POST", "/api/agent-keys", map[string]any{"name": "backups", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{"storage"}}, 201), &key)
	os.WriteFile(filepath.Join(f.dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(f.dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}), 0600)
	config := agent.Config{Core: f.srv.URL, Name: "storage-01", KeyFile: filepath.Join(f.dir, "key"), StateFile: filepath.Join(f.dir, "agent", "identity.json"),
		Socket: socket, CAFile: filepath.Join(f.dir, "ca.pem"), Backups: true, BackupCommands: true, Restic: f.restic}
	for _, fn := range configure {
		fn(&config)
	}
	f.agentConfig = config
	f.startAgent()
	t.Cleanup(func() { f.stopAgent() })
	for deadline := time.Now().Add(15 * time.Second); f.server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(f.call("GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			f.server = servers[0].ID
		}
	}
	if f.server == "" {
		t.Fatal("agent did not enroll")
	}
	return f
}

func (f *backupFixture) call(method, path string, body any, want int) []byte {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := f.admin.Do(req)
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

func idFrom(b []byte) string {
	var v struct{ ID string }
	json.Unmarshal(b, &v)
	return v.ID
}

// wait follows a queued execution to its end.
func (f *backupFixture) wait(accepted []byte) (string, string) {
	f.t.Helper()
	job := idFrom(accepted)
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var j struct{ State, Output string }
		json.Unmarshal(f.call("GET", "/api/jobs/"+job, nil, 200), &j)
		if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
			return j.State, j.Output
		}
	}
	f.t.Fatal("job did not finish")
	return "", ""
}

// files writes files below the fixture's directory and returns its path.
func (f *backupFixture) files(files map[string]string) string {
	for name, content := range files {
		p := filepath.Join(f.dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0700)
		os.WriteFile(p, []byte(content), 0600)
	}
	return f.dir
}

// policy saves a policy of path sources to repositories, and returns its ID.
func (f *backupFixture) policy(name string, paths []string, repositories ...string) string {
	dests := []map[string]string{}
	for _, r := range repositories {
		dests = append(dests, map[string]string{"repositoryId": r})
	}
	return idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": name, "environmentId": f.server, "enabled": true,
		"sources": []map[string]any{{"name": "files", "kind": "path", "paths": paths}}, "destinations": dests}, 200))
}

// resticCmd runs restic against a repository with env, for checking what
// backups wrote.
func (f *backupFixture) resticCmd(env []string, args ...string) (string, error) {
	cmd := exec.Command(f.restic, args...)
	cmd.Env = append(append(os.Environ(), "RESTIC_CACHE_DIR="+filepath.Join(f.dir, "check-cache")), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// background starts a helper process (a storage server) for the test.
func background(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Logf("%s output:\n%s", filepath.Base(name), out.String())
		}
	})
}

// freePort is a free TCP address on the loopback interface.
func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// waitTCP waits until something listens at addr.
func waitTCP(t *testing.T, addr string) {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
	}
	t.Fatalf("nothing listens at %s", addr)
}
