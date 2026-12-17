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
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
)

// TestScriptIsolation covers sandboxes on Actions: validation, the
// instance default and requirement, hardened container sandboxes for
// container runtimes, Deno run in a container sandbox, and process
// sandboxes refusing to run where they are unavailable.
func TestScriptIsolation(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "isolation_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{13}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase = srv.URL
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	runner := &fakeRunner{images: map[string]bool{"python:3.13-slim": true}, created: map[string]map[string]any{}, files: map[string]map[string]string{}}
	engine := httptest.NewTLSServer(runner)
	defer engine.Close()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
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
	run := func(action string) (string, string) {
		t.Helper()
		var j struct{ ID string }
		json.Unmarshal(call("POST", "/api/actions/"+action+"/run", map[string]any{"version": 1}, 202), &j)
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			var s struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+j.ID, nil, 200), &s)
			if s.State == "succeeded" || s.State == "failed" || s.State == "cancelled" {
				return s.State, s.Output
			}
		}
		t.Fatal("run did not finish")
		return "", ""
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "iso-admin", "password": "iso-admin-password", "setupToken": "setup"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	server := idOf(call("POST", "/api/environments", map[string]any{"name": "runner", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	n := 0
	action := func(runtime string, settings map[string]any, want int) string {
		t.Helper()
		n++
		return idOf(call("POST", "/api/actions", map[string]any{"name": fmt.Sprintf("iso %d", n), "runtime": runtime, "script": "print('hi')", "settings": settings}, want))
	}

	// Validation.
	action("python", map[string]any{"environmentId": server, "sandbox": map[string]any{"mode": "process", "network": "allowlist", "hosts": []string{"api.example.org"}}}, 400)
	action("python", map[string]any{"environmentId": server, "sandbox": map[string]any{"mode": "container", "network": "allowlist", "hosts": []string{"api.example.org"}}}, 400)
	action("python", map[string]any{"tag": "gpu", "sandbox": map[string]any{"mode": "container"}}, 400)
	action("python", map[string]any{"environmentId": server, "sandbox": map[string]any{"mode": "container", "writePaths": []string{"/var/run/docker.sock"}}}, 400)
	action("deno", map[string]any{"sandbox": map[string]any{"mode": "container"}}, 400)
	call("PUT", "/api/stack-values/DB", map[string]any{"value": "postgres://x", "secret": true}, 200)
	action("sql", map[string]any{"connection": "DB", "dialect": "postgresql", "sandbox": map[string]any{"mode": "process"}}, 400)

	// Isolation required: an Action without a sandbox does not run.
	var iso struct {
		Required bool
		Process  string
	}
	json.Unmarshal(call("GET", "/api/actions/isolation", nil, 200), &iso)
	if iso.Process == "" || iso.Required {
		t.Fatalf("isolation %+v", iso)
	}
	call("PUT", "/api/actions/isolation", map[string]any{"required": true, "default": map[string]any{"mode": "vm"}}, 400)
	call("PUT", "/api/actions/isolation", map[string]any{"required": true, "default": map[string]any{}}, 200)
	plain := action("python", map[string]any{"environmentId": server}, 200)
	if state, output := run(plain); state != "failed" || !strings.Contains(output, "Script isolation is required") {
		t.Fatalf("required %s %s", state, output)
	}

	// A container sandbox hardens the container.
	boxed := action("python", map[string]any{"environmentId": server, "sandbox": map[string]any{"mode": "container", "network": "none", "memoryMb": 256, "cpus": 0.5, "pids": 64,
		"readOnlyRoot": true, "runtime": "runsc", "user": "1000:1000", "readPaths": []string{"/srv/data"}}}, 200)
	var saved struct{ Settings map[string]any }
	json.Unmarshal(call("GET", "/api/actions/"+boxed, nil, 200), &saved)
	if s, _ := saved.Settings["sandbox"].(map[string]any); s["mode"] != "container" || s["network"] != "none" {
		t.Fatalf("saved %+v", saved.Settings)
	}
	state, output := run(boxed)
	if state != "succeeded" || !strings.Contains(output, "Isolation: container sandbox, no network, 1 extra path(s), 256 MB memory, 0.5 CPUs, 64 processes, runtime runsc.") {
		t.Fatalf("container sandbox %s %s", state, output)
	}
	runner.mu.Lock()
	config := runner.created[fmt.Sprintf("c%d", runner.next)]
	runner.mu.Unlock()
	host := config["HostConfig"].(map[string]any)
	if host["NetworkMode"] != "none" || host["Memory"] != float64(256<<20) || host["NanoCpus"] != float64(5e8) || host["PidsLimit"] != float64(64) || host["Runtime"] != "runsc" ||
		host["ReadonlyRootfs"] != true || config["User"] != "1000:1000" || fmt.Sprint(host["CapDrop"]) != "[ALL]" || fmt.Sprint(host["SecurityOpt"]) != "[no-new-privileges]" {
		t.Fatalf("host config %+v user %v", host, config["User"])
	}
	mounts := fmt.Sprint(host["Mounts"])
	if !strings.Contains(mounts, "Target:/work Type:volume") || !strings.Contains(mounts, "ReadOnly:true Source:/srv/data Target:/srv/data Type:bind") {
		t.Fatalf("mounts %s", mounts)
	}

	// The default applies to Actions without their own sandbox.
	call("PUT", "/api/actions/isolation", map[string]any{"required": true, "default": map[string]any{"mode": "container", "network": "none"}}, 200)
	if state, output = run(plain); state != "succeeded" || !strings.Contains(output, "Isolation: container sandbox, no network.") {
		t.Fatalf("default %s %s", state, output)
	}

	// Deno runs in a container sandbox without subprocesses.
	deno := idOf(call("POST", "/api/actions", map[string]any{"name": "deno boxed", "runtime": "deno", "script": "export default () => 1", "settings": map[string]any{"environmentId": server, "sandbox": map[string]any{"mode": "container"}}}, 200))
	if state, output = run(deno); state != "succeeded" || !strings.Contains(output, "entrypoint [deno] cmd [run --quiet --no-prompt --no-config --allow-env=") || strings.Contains(output, "--allow-run") ||
		!strings.Contains(output, "--allow-net --deny-net=169.254.169.254,") ||
		!strings.Contains(output, " --allow-read=/work --allow-write=/work /work/main.ts] image denoland/deno:") {
		t.Fatalf("deno container %s %s", state, output)
	}
	runner.mu.Lock()
	files := runner.files[fmt.Sprintf("c%d", runner.next)]
	runner.mu.Unlock()
	if files["work/action.ts"] != "export default () => 1" || files["work/wmi.js"] == "" || files["work/main.ts"] == "" {
		t.Fatalf("deno files %v", len(files))
	}

	// Process sandboxes refuse to run where bubblewrap is unavailable.
	process := idOf(call("POST", "/api/actions", map[string]any{"name": "deno process", "runtime": "deno", "script": "export default () => 1", "settings": map[string]any{"sandbox": map[string]any{"mode": "process", "network": "none"}}}, 200))
	if sandbox.Available() != nil {
		if state, output = run(process); state != "failed" || !strings.Contains(output, "Process sandboxes need") {
			t.Fatalf("process sandbox %s %s", state, output)
		}
	}
}
