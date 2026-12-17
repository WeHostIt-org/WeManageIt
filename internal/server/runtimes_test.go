package server

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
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

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"wemanageit/internal/platform"
)

// fakeRunner is a Docker engine that "runs" a container by reporting its
// configuration and files, calling the API with the run's token, and
// exiting with the status a script asks for.
type fakeRunner struct {
	mu        sync.Mutex
	api       string
	images    map[string]bool
	pulled    []string
	created   map[string]map[string]any
	files     map[string]map[string]string
	removed   []string
	apiStatus int
	next      int
}

func frame(stream byte, s string) []byte {
	b := make([]byte, 8+len(s))
	b[0] = stream
	binary.BigEndian.PutUint32(b[4:8], uint32(len(s)))
	copy(b[8:], s)
	return b
}

func (f *fakeRunner) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.Split(strings.TrimPrefix(path, "/containers/"), "/")[0]
	switch {
	case path == "/version":
		json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.47"})
	case r.Method == "GET" && strings.HasPrefix(path, "/images/"):
		name, _ := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(r.URL.RawPath, "/v1.47/images/"), "/json"))
		if name == "" {
			name = strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		}
		if !f.images[name] {
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(map[string]string{"message": "No such image: " + name})
			return
		}
		w.Write([]byte(`{}`))
	case path == "/images/create":
		image := r.URL.Query().Get("fromImage")
		f.images[image] = true
		f.pulled = append(f.pulled, image)
		fmt.Fprintf(w, `{"status":"Pulling from %s"}`+"\n"+`{"status":"Downloaded newer image for %s"}`+"\n", image, image)
	case path == "/containers/create":
		var config map[string]any
		json.NewDecoder(r.Body).Decode(&config)
		f.next++
		id := fmt.Sprintf("c%d", f.next)
		f.created[id] = config
		json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case strings.HasSuffix(path, "/archive") && r.Method == "GET":
		if !strings.Contains(f.files[id]["work/action.py"], "RESULT") || r.URL.Query().Get("path") != "/work/result.json" {
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"Could not find the file"}`))
			return
		}
		body := `[{"server":"web1","status":"ok"}]`
		tw := tar.NewWriter(w)
		tw.WriteHeader(&tar.Header{Name: "result.json", Mode: 0o644, Size: int64(len(body))})
		tw.Write([]byte(body))
		tw.Close()
	case strings.HasSuffix(path, "/archive") && r.Method == "PUT":
		files := map[string]string{}
		tr := tar.NewReader(r.Body)
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			if h.Typeflag != tar.TypeDir {
				b, _ := io.ReadAll(tr)
				files[h.Name] = string(b)
			}
		}
		f.files[id] = files
	case strings.HasSuffix(path, "/start"):
		w.WriteHeader(204)
	case strings.HasSuffix(path, "/logs"):
		config, files := f.created[id], f.files[id]
		f.mu.Unlock()
		defer f.mu.Lock()
		env := map[string]string{}
		for _, e := range config["Env"].([]any) {
			k, v, _ := strings.Cut(e.(string), "=")
			env[k] = v
		}
		w.WriteHeader(200)
		w.Write(frame(1, fmt.Sprintf("entrypoint %v cmd %v image %v\n", config["Entrypoint"], config["Cmd"], config["Image"])))
		for _, name := range []string{"work/action.py", "work/args.json", "work/inventory", "work/script"} {
			if body, ok := files[name]; ok {
				w.Write(frame(1, fmt.Sprintf("file %s: %s\n", name, strings.TrimSpace(body))))
			}
		}
		// The script calls the API with its token.
		req, _ := http.NewRequest("GET", env["WMI_API_URL"]+"/api/environments", nil)
		req.Header.Set("Authorization", "Bearer "+env["WMI_TOKEN"])
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
			f.mu.Lock()
			f.apiStatus = res.StatusCode
			f.mu.Unlock()
			w.Write(frame(2, fmt.Sprintf("api %d secret %s\n", res.StatusCode, env["DEPLOY_KEY"])))
		}
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		// A long-running script waits until it is cancelled.
		if strings.Contains(files["work/action.py"], "sleep") {
			<-r.Context().Done()
		}
	case strings.HasSuffix(path, "/wait"):
		status := 0
		if strings.Contains(f.files[id]["work/action.py"], "exit 3") {
			status = 3
		}
		json.NewEncoder(w).Encode(map[string]int{"StatusCode": status})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/containers/"):
		f.removed = append(f.removed, id)
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"message":"unexpected %s %s"}`, r.Method, path)
	}
}

// TestActionRuntimes covers Actions in other languages: validation,
// container runs on a Docker server (pulls, entrypoints, /work files,
// arguments, shared secrets, the run token, exit status, cancellation and
// cleanup), and SQL on PostgreSQL, BigQuery and Snowflake.
func TestActionRuntimes(t *testing.T) {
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
	schema := "runtimes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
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
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("run did not finish")
		return "", ""
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "rt-admin", "password": "rt-admin-password", "setupToken": "setup"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	server := id(call("POST", "/api/environments", map[string]any{"name": "runner", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	call("PUT", "/api/stack-values/DEPLOY_KEY", map[string]any{"value": "s3cr3t-key", "secret": true}, 200)

	// The editor learns the runtimes and databases.
	var info struct {
		Runtimes []struct{ ID, Kind, Image, Language, Template string }
		Dialects []string
	}
	json.Unmarshal(call("GET", "/api/actions/runtime", nil, 200), &info)
	if len(info.Runtimes) != 23 || info.Runtimes[0].ID != "deno" || len(info.Dialects) != 6 {
		t.Fatalf("runtimes %d dialects %v", len(info.Runtimes), info.Dialects)
	}
	for _, rt := range info.Runtimes {
		if rt.ID != "deno" && rt.Template == "" {
			t.Fatalf("%s has no template", rt.ID)
		}
		if rt.Kind == "container" && rt.ID != "container" && (rt.Image == "" || strings.HasSuffix(rt.Image, ":latest")) {
			t.Fatalf("%s needs a pinned image: %q", rt.ID, rt.Image)
		}
	}

	// Validation.
	action := func(body map[string]any, want int) string {
		t.Helper()
		body["name"] = fmt.Sprint(body["name"])
		if body["script"] == nil {
			body["script"] = "print('hello')"
		}
		return id(call("POST", "/api/actions", body, want))
	}
	action(map[string]any{"name": "bad runtime", "runtime": "cobol"}, 400)
	action(map[string]any{"name": "container without a server", "runtime": "python", "settings": map[string]any{"placement": "container"}}, 400)
	action(map[string]any{"name": "on hosts", "runtime": "python", "settings": map[string]any{"placement": "host"}}, 400)
	action(map[string]any{"name": "bad placement", "runtime": "python", "settings": map[string]any{"placement": "moon"}}, 400)
	// Any image and the browser need a real container: on WeManageIt only
	// with a default Docker server.
	action(map[string]any{"name": "any image on core", "runtime": "container", "settings": map[string]any{"image": "alpine:3"}}, 400)
	// A script with no Server runs from WeManageIt; with no runner and no
	// default Docker server its run says what to set up.
	onCore := action(map[string]any{"name": "no server", "runtime": "python", "script": "print('core')"}, 200)
	var placed struct{ Settings map[string]any }
	json.Unmarshal(call("GET", "/api/actions/"+onCore, nil, 200), &placed)
	if placed.Settings["placement"] != "core" || placed.Settings["environmentId"] != nil {
		t.Fatalf("placed %+v", placed.Settings)
	}
	if state, output := wait(id(call("POST", "/api/actions/"+onCore+"/run", map[string]any{"version": 1}, 202))); state != "failed" ||
		!strings.Contains(output, "No runner offers Python") || !strings.Contains(output, "Default Docker Server for Container Runtimes") {
		t.Fatalf("core run without a runner: %s\n%s", state, output)
	}
	call("PUT", "/api/actions/placement", map[string]any{"defaultEnvironmentId": "not-a-server"}, 400)
	var placement struct {
		DefaultEnvironmentID string
		Runner               struct {
			Tag     string
			Workers int
		}
	}
	json.Unmarshal(call("PUT", "/api/actions/placement", map[string]any{"defaultEnvironmentId": server}, 200), &placement)
	if placement.DefaultEnvironmentID != server || placement.Runner.Tag != "wmi-runner" || placement.Runner.Workers != 0 {
		t.Fatalf("placement %+v", placement)
	}
	// With a default Docker server, the same script runs there.
	if state, output := wait(id(call("POST", "/api/actions/"+onCore+"/run", map[string]any{"version": 1}, 202))); state != "succeeded" ||
		!strings.Contains(output, "Default Docker Server for Container Runtimes") || !strings.Contains(output, "file work/action.py: print('core')") {
		t.Fatalf("core run on the default server: %s\n%s", state, output)
	}
	action(map[string]any{"name": "any image on core", "runtime": "container", "settings": map[string]any{"image": "alpine:3"}}, 200)
	call("PUT", "/api/actions/placement", map[string]any{"defaultEnvironmentId": ""}, 200)
	// The checks below count the engine's containers from the start.
	runner.mu.Lock()
	runner.removed, runner.created, runner.files, runner.next = nil, map[string]map[string]any{}, map[string]map[string]string{}, 0
	runner.mu.Unlock()
	action(map[string]any{"name": "bad image", "runtime": "python", "settings": map[string]any{"environmentId": server, "image": "bad image"}}, 400)
	action(map[string]any{"name": "no image", "runtime": "container", "settings": map[string]any{"environmentId": server}}, 400)
	action(map[string]any{"name": "no dialect", "runtime": "sql", "settings": map[string]any{"connection": "DEPLOY_KEY"}}, 400)
	action(map[string]any{"name": "no secret", "runtime": "sql", "settings": map[string]any{"connection": "MISSING", "dialect": "postgresql"}}, 400)
	action(map[string]any{"name": "bad binding", "runtime": "python", "settings": map[string]any{"environmentId": server, "env": map[string]string{"1BAD": "DEPLOY_KEY"}}}, 400)

	// A Python run on the server.
	python := action(map[string]any{"name": "report", "runtime": "python", "script": "print('report')", "arguments": map[string]any{"target": "staging"},
		"settings": map[string]any{"environmentId": server, "env": map[string]string{"DEPLOY_KEY": "DEPLOY_KEY"}, "connection": "ignored"}}, 200)
	var saved struct {
		Runtime  string
		Settings map[string]any
	}
	json.Unmarshal(call("GET", "/api/actions/"+python, nil, 200), &saved)
	if saved.Runtime != "python" || saved.Settings["environmentId"] != server || saved.Settings["connection"] != nil {
		t.Fatalf("saved %+v", saved)
	}
	state, output := wait(id(call("POST", "/api/actions/"+python+"/run", map[string]any{"version": 1, "arguments": map[string]any{"dryRun": true}}, 202)))
	for _, want := range []string{"with Python", "entrypoint [python] cmd [-u /work/main.py] image python:3.13-slim", "file work/action.py: print('report')",
		`file work/args.json: {"dryRun":true,"target":"staging"}`, "api 200 secret [REDACTED]"} {
		if !strings.Contains(output, want) {
			t.Fatalf("%s lacks %q:\n%s", state, want, output)
		}
	}
	// The bound secret reached the run but is masked in its output.
	if strings.Contains(output, "s3cr3t-key") {
		t.Fatalf("output shows the secret:\n%s", output)
	}
	if state != "succeeded" || len(runner.pulled) != 0 || len(runner.removed) != 1 {
		t.Fatalf("state %s pulled %v removed %v", state, runner.pulled, runner.removed)
	}
	config := runner.created["c1"]
	if labels := config["Labels"].(map[string]any); labels["wemanageit.action"] != python || config["WorkingDir"] != "/work" {
		t.Fatalf("container %+v", config)
	}
	// The token stops working when the run ends.
	var token string
	for _, e := range config["Env"].([]any) {
		if v, ok := strings.CutPrefix(e.(string), "WMI_TOKEN="); ok {
			token = v
		}
	}
	req, _ := http.NewRequest("GET", srv.URL+"/api/environments", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("token after the run: %v %v", res.StatusCode, err)
	}

	// A result written to /work/result.json is kept.
	withResult := action(map[string]any{"name": "with result", "runtime": "python", "script": "# writes RESULT\nprint('done')", "settings": map[string]any{"environmentId": server}}, 200)
	job := id(call("POST", "/api/actions/"+withResult+"/run", map[string]any{"version": 1}, 202))
	if state, _ = wait(job); state != "succeeded" {
		t.Fatalf("result run %s", state)
	}
	var kept struct{ Result []map[string]string }
	json.Unmarshal(call("GET", "/api/actions/"+withResult+"/runs/"+job+"/result", nil, 200), &kept)
	if len(kept.Result) != 1 || kept.Result[0]["server"] != "web1" {
		t.Fatalf("container result %+v", kept)
	}
	// A failing script, a missing image and the other runtimes' commands.
	failing := action(map[string]any{"name": "failing", "runtime": "python", "script": "import sys\nsys.exit(3) # exit 3", "settings": map[string]any{"environmentId": server}}, 200)
	if state, output = wait(id(call("POST", "/api/actions/"+failing+"/run", map[string]any{"version": 1}, 202))); state != "failed" || !strings.Contains(output, "exited with status 3") {
		t.Fatalf("failing: %s\n%s", state, output)
	}
	playbook := action(map[string]any{"name": "playbook", "runtime": "ansible", "script": "- hosts: all\n  tasks: []\n", "settings": map[string]any{"environmentId": server, "inventory": "web1 ansible_host=10.0.0.5"}}, 200)
	state, output = wait(id(call("POST", "/api/actions/"+playbook+"/run", map[string]any{"version": 1}, 202)))
	if state != "succeeded" || !strings.Contains(output, "Pulling alpine/ansible:2.21.0") || !strings.Contains(output, "file work/inventory: web1 ansible_host=10.0.0.5") ||
		!strings.Contains(output, "entrypoint [ansible-playbook] cmd [-i /work/inventory /work/playbook.yml -e @/work/args.json]") {
		t.Fatalf("ansible: %s\n%s", state, output)
	}
	custom := action(map[string]any{"name": "custom", "runtime": "container", "script": "echo hi", "settings": map[string]any{"environmentId": server, "image": "alpine:3", "command": "sh /work/script"}}, 200)
	state, output = wait(id(call("POST", "/api/actions/"+custom+"/run", map[string]any{"version": 1}, 202)))
	if state != "succeeded" || !strings.Contains(output, "entrypoint [sh] cmd [-c sh /work/script] image alpine:3") || !strings.Contains(output, "file work/script: echo hi") {
		t.Fatalf("container: %s\n%s", state, output)
	}
	// Cancelling stops the run and removes the container.
	long := action(map[string]any{"name": "long", "runtime": "python", "script": "import time\ntime.sleep(600)", "settings": map[string]any{"environmentId": server}}, 200)
	job = id(call("POST", "/api/actions/"+long+"/run", map[string]any{"version": 1}, 202))
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		runner.mu.Lock()
		started := len(runner.created) == 6
		runner.mu.Unlock()
		if started || time.Now().After(deadline) {
			break
		}
	}
	time.Sleep(300 * time.Millisecond)
	call("POST", "/api/jobs/"+job+"/cancel", nil, 200)
	if state, _ = wait(job); state != "cancelled" {
		t.Fatalf("cancelled run %s", state)
	}
	runner.mu.Lock()
	removed := len(runner.removed)
	runner.mu.Unlock()
	if removed != 6 {
		t.Fatalf("every container is removed: %v", runner.removed)
	}

	// SQL on PostgreSQL: several statements, then parameters.
	call("PUT", "/api/stack-values/PG", map[string]any{"value": u.String(), "secret": true}, 200)
	pg := action(map[string]any{"name": "pg", "runtime": "sql", "settings": map[string]any{"connection": "PG", "dialect": "postgresql", "environmentId": server},
		"script": "CREATE TEMP TABLE t(n int, label text);\nINSERT INTO t VALUES (1,'one'),(2,NULL);\nSELECT n, label FROM t ORDER BY n;"}, 200)
	saved.Settings = nil
	json.Unmarshal(call("GET", "/api/actions/"+pg, nil, 200), &saved)
	if saved.Settings["environmentId"] != nil {
		t.Fatalf("SQL runs on Core: %+v", saved.Settings)
	}
	state, output = wait(id(call("POST", "/api/actions/"+pg+"/run", map[string]any{"version": 1}, 202)))
	for _, want := range []string{"OK, 2 rows affected", "n | label", "1 | one", "2 | NULL", "(2 rows)"} {
		if !strings.Contains(output, want) {
			t.Fatalf("postgres %s lacks %q:\n%s", state, want, output)
		}
	}
	param := action(map[string]any{"name": "pg param", "runtime": "sql", "settings": map[string]any{"connection": "PG", "dialect": "postgresql"}, "script": "SELECT $1::int * 2 AS doubled"}, 200)
	if state, output = wait(id(call("POST", "/api/actions/"+param+"/run", map[string]any{"version": 1, "arguments": map[string]any{"params": []any{21}}}, 202))); !strings.Contains(output, "42") {
		t.Fatalf("parameters: %s\n%s", state, output)
	}
	broken := action(map[string]any{"name": "pg broken", "runtime": "sql", "settings": map[string]any{"connection": "PG", "dialect": "postgresql"}, "script": "SELECT * FROM missing_table"}, 200)
	if state, output = wait(id(call("POST", "/api/actions/"+broken+"/run", map[string]any{"version": 1}, 202))); state != "failed" || !strings.Contains(output, "missing_table") {
		t.Fatalf("broken SQL: %s\n%s", state, output)
	}

	// BigQuery and Snowflake through their HTTP APIs.
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(key)
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	var bqQuery, sfStatement, sfIssuer string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			r.ParseForm()
			assertion, err := jwt.ParseSigned(r.Form.Get("assertion"), []jose.SignatureAlgorithm{jose.RS256})
			var claims jwt.Claims
			if err != nil || assertion.Claims(&key.PublicKey, &claims) != nil {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "bq-token", "token_type": "Bearer", "expires_in": 3600})
		case strings.HasPrefix(r.URL.Path, "/bigquery/v2/projects/acme/queries"):
			if r.Header.Get("Authorization") != "Bearer bq-token" {
				w.WriteHeader(401)
				return
			}
			var body struct{ Query string }
			json.NewDecoder(r.Body).Decode(&body)
			bqQuery = body.Query
			w.Write([]byte(`{"jobComplete":true,"schema":{"fields":[{"name":"region"},{"name":"total"}]},"rows":[{"f":[{"v":"eu"},{"v":"12"}]},{"f":[{"v":"us"},{"v":null}]}],"totalRows":"2"}`))
		case r.URL.Path == "/api/v2/statements":
			token, err := jwt.ParseSigned(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), []jose.SignatureAlgorithm{jose.RS256})
			var claims jwt.Claims
			if err != nil || token.Claims(&key.PublicKey, &claims) != nil || r.Header.Get("X-Snowflake-Authorization-Token-Type") != "KEYPAIR_JWT" {
				w.WriteHeader(401)
				w.Write([]byte(`{"message":"bad token"}`))
				return
			}
			sfIssuer = claims.Issuer
			var body struct{ Statement string }
			json.NewDecoder(r.Body).Decode(&body)
			sfStatement = body.Statement
			w.Write([]byte(`{"statementHandle":"h1","resultSetMetaData":{"numRows":1,"rowType":[{"name":"WAREHOUSE"}]},"data":[["COMPUTE_WH"]]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer cloud.Close()
	serviceAccount, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "acme", "private_key_id": "k1", "private_key": keyPEM,
		"client_email": "runner@acme.iam.gserviceaccount.com", "token_uri": cloud.URL + "/token", "endpoint": cloud.URL})
	call("PUT", "/api/stack-values/BQ", map[string]any{"value": string(serviceAccount), "secret": true}, 200)
	bq := action(map[string]any{"name": "bq", "runtime": "sql", "settings": map[string]any{"connection": "BQ", "dialect": "bigquery"}, "script": "SELECT region, SUM(n) AS total FROM sales GROUP BY 1"}, 200)
	state, output = wait(id(call("POST", "/api/actions/"+bq+"/run", map[string]any{"version": 1}, 202)))
	if state != "succeeded" || bqQuery != "SELECT region, SUM(n) AS total FROM sales GROUP BY 1" || !strings.Contains(output, "eu     | 12") || !strings.Contains(output, "us     | NULL") {
		t.Fatalf("bigquery: %s %q\n%s", state, bqQuery, output)
	}
	snowflake, _ := json.Marshal(map[string]string{"account": "xy12345.eu-west-1", "user": "runner", "privateKey": keyPEM, "warehouse": "COMPUTE_WH", "endpoint": cloud.URL})
	call("PUT", "/api/stack-values/SF", map[string]any{"value": string(snowflake), "secret": true}, 200)
	sf := action(map[string]any{"name": "sf", "runtime": "sql", "settings": map[string]any{"connection": "SF", "dialect": "snowflake"}, "script": "SELECT CURRENT_WAREHOUSE() AS warehouse"}, 200)
	state, output = wait(id(call("POST", "/api/actions/"+sf+"/run", map[string]any{"version": 1}, 202)))
	public, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	sum := sha256.Sum256(public)
	if state != "succeeded" || sfStatement != "SELECT CURRENT_WAREHOUSE() AS warehouse" || sfIssuer != "XY12345.RUNNER.SHA256:"+base64.StdEncoding.EncodeToString(sum[:]) || !strings.Contains(output, "COMPUTE_WH") {
		t.Fatalf("snowflake: %s issuer %q\n%s", state, sfIssuer, output)
	}

	// MySQL, SQL Server and Oracle against real servers when provided.
	for dialect, variable := range map[string]string{"mysql": "WMI_TEST_MYSQL_DSN", "mssql": "WMI_TEST_MSSQL_DSN", "oracle": "WMI_TEST_ORACLE_DSN"} {
		dsn := os.Getenv(variable)
		if dsn == "" {
			t.Logf("%s skipped: set %s", dialect, variable)
			continue
		}
		name := strings.ToUpper(dialect) + "_DSN"
		call("PUT", "/api/stack-values/"+name, map[string]any{"value": dsn, "secret": true}, 200)
		query := map[string]string{"mysql": "SELECT 41 + 1 AS answer", "mssql": "SELECT 41 + 1 AS answer", "oracle": "SELECT 41 + 1 AS answer FROM dual;"}[dialect]
		a := action(map[string]any{"name": dialect, "runtime": "sql", "settings": map[string]any{"connection": name, "dialect": dialect}, "script": query}, 200)
		if state, output = wait(id(call("POST", "/api/actions/"+a+"/run", map[string]any{"version": 1}, 202))); state != "succeeded" || !strings.Contains(output, "42") {
			t.Fatalf("%s: %s\n%s", dialect, state, output)
		}
	}
}
