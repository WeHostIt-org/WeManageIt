package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"wemanageit/internal/platform"
)

// Each run creates an isolated PostgreSQL schema and removes only that schema.
func TestWorkspaceLifecycle(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set TEST_DATABASE_URL for real PostgreSQL integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	app, err := NewWithOptions(db, vault, "setup-token", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 20 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		if err := <-workerDone; err != nil {
			t.Error(err)
		}
	}()
	srv := httptest.NewServer(app)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(client *http.Client, method, path string, body any, want int) map[string]any {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, r)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-WMI-Request", "1")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: wanted %d got %d: %s", method, path, want, res.StatusCode, b)
		}
		var result map[string]any
		_ = json.Unmarshal(b, &result)
		return result
	}
	call(admin, "GET", "/api/me", nil, 401)
	status := call(admin, "GET", "/api/auth/status", nil, 200)
	if status["setupRequired"] != true {
		t.Fatal("setup not required")
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "long-test-password", "setupToken": "wrong"}, 403)
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "long-test-password", "setupToken": "setup-token"}, 200)
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "another", "password": "long-test-password", "setupToken": "setup-token"}, 409)
	me := call(admin, "GET", "/api/me", nil, 200)
	if me["role"] != "admin" {
		t.Fatal("not admin")
	}
	var stored string
	if err = db.QueryRow(ctx, "SELECT password_hash FROM users WHERE username='admin'").Scan(&stored); err != nil || strings.Contains(stored, "long-test-password") {
		t.Fatal("password storage unsafe")
	}
	env := call(admin, "POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{"test"}}, 200)
	id := env["id"].(string)
	call(admin, "POST", "/api/environments", map[string]any{"name": "insecure", "endpoint": "http://127.0.0.1:2375"}, 400)
	var configurationChanged atomic.Bool
	engine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/version":
			fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
		case r.URL.Path == "/v1.47/info":
			fmt.Fprint(w, `{"Name":"fixture","ServerVersion":"28","NCPU":4,"MemTotal":4294967296,"Containers":1,"ContainersRunning":1}`)
		case r.URL.Path == "/v1.47/containers/json":
			fmt.Fprint(w, `[{"Id":"aaaaaaaaaaaa","Names":["/fixture"],"Image":"nginx:alpine","State":"running"}]`)
		case r.URL.Path == "/v1.47/containers/aaaaaaaaaaaa/json":
			image := "nginx:alpine"
			if configurationChanged.Load() {
				image = "nginx:changed"
			}
			fmt.Fprintf(w, `{"Id":"aaaaaaaaaaaa","Name":"/fixture","Image":"sha256:old","Config":{"Image":%q,"Env":["SECRET=fixture-secret"],"Labels":{}},"HostConfig":{"RestartPolicy":{"Name":"no"},"NetworkMode":"bridge"},"State":{"Running":false},"NetworkSettings":{"Networks":{"bridge":{}}}}`, image)
		case strings.HasSuffix(r.URL.Path, "/logs"):
			fmt.Fprint(w, "fixture log line")
		case r.URL.Path == "/v1.47/containers/create":
			w.WriteHeader(201)
			fmt.Fprint(w, `{"Id":"aaaaaaaaaaaa"}`)
		case r.URL.Path == "/v1.47/images/create":
			if r.URL.Query().Get("fromImage") == "bad:image" {
				fmt.Fprint(w, `{"error":"registry denied"}`)
			} else {
				fmt.Fprint(w, `{"status":"Downloaded"}`)
			}
		case strings.HasSuffix(r.URL.Path, "/start"), strings.HasSuffix(r.URL.Path, "/stop"), strings.HasSuffix(r.URL.Path, "/restart"), strings.HasSuffix(r.URL.Path, "/pause"), strings.HasSuffix(r.URL.Path, "/unpause"):
			w.WriteHeader(204)
		case r.URL.Path == "/v1.47/plugins":
			// Engine health reads the cached host facts, which list plugins.
			fmt.Fprint(w, `[]`)
		default:
			t.Errorf("unexpected Docker operation: %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	}))
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	remote := call(admin, "POST", "/api/environments", map[string]any{"name": "fixture", "endpoint": engine.URL, "tls": map[string]string{"ca": certPEM, "certificate": certPEM, "key": keyPEM}}, 200)
	remoteID := remote["id"].(string)
	base := "/api/environments/" + remoteID
	if _, leak := remote["tls"]; leak {
		t.Fatal("credentials returned to client")
	}
	if err = db.QueryRow(ctx, "SELECT tls_secret FROM environments WHERE id=$1", remoteID).Scan(&stored); err != nil || strings.Contains(stored, "PRIVATE KEY") {
		t.Fatal("credentials were not encrypted")
	}
	info := call(admin, "GET", base+"/health", nil, 200)
	if info["running"] != float64(1) {
		t.Fatal("incorrect engine health")
	}
	call(admin, "GET", base+"/containers", nil, 200)
	logs := call(admin, "GET", base+"/containers/aaaaaaaaaaaa/logs", nil, 200)
	if logs["logs"] != "fixture log line\n" || logs["matched"] != float64(1) {
		t.Fatal("missing log output")
	}
	creation := call(admin, "POST", base+"/containers", map[string]any{"name": "example", "image": "nginx:alpine", "restart": "unless-stopped"}, 202)
	for deadline := time.Now().Add(5 * time.Second); ; {
		result := call(admin, "GET", "/api/jobs/"+creation["id"].(string), nil, 200)
		if result["state"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("create did not succeed: %v", result)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, action := range []string{"start", "stop", "restart", "pause", "unpause"} {
		call(admin, "POST", base+"/containers/aaaaaaaaaaaa/"+action, nil, 200)
	}
	call(admin, "POST", base+"/containers/aaaaaaaaaaaa/remove", nil, 403)
	call(admin, "PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 30, "paused": true}, 200)
	reviewed := call(admin, "GET", base+"/containers/aaaaaaaaaaaa/definition", nil, 200)
	replacement := reviewed["input"].(map[string]any)
	replacement["revision"] = "stale"
	replacement["confirm"] = true
	call(admin, "POST", base+"/containers/aaaaaaaaaaaa/replace", replacement, 409)
	replacement["revision"] = reviewed["revision"]
	replacement["confirm"] = false
	call(admin, "POST", base+"/containers/aaaaaaaaaaaa/replace", replacement, 400)
	replacement["confirm"] = true
	queued := call(admin, "POST", base+"/containers/aaaaaaaaaaaa/replace", replacement, 202)
	call(admin, "POST", base+"/containers/aaaaaaaaaaaa/replace", replacement, 409)
	call(admin, "POST", base+"/containers/aaaaaaaaaaaa/stop", nil, 409)
	var payload string
	if err = db.QueryRow(ctx, "SELECT payload FROM jobs WHERE id=$1", queued["id"]).Scan(&payload); err != nil || strings.Contains(payload, "fixture-secret") {
		t.Fatal("container execution not encrypted")
	}
	call(admin, "POST", "/api/jobs/"+queued["id"].(string)+"/cancel", nil, 200)
	stale := call(admin, "POST", base+"/containers/aaaaaaaaaaaa/replace", replacement, 202)
	configurationChanged.Store(true)
	call(admin, "PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 30, "paused": false}, 200)
	for deadline := time.Now().Add(5 * time.Second); ; {
		result := call(admin, "GET", "/api/jobs/"+stale["id"].(string), nil, 200)
		if result["state"] == "failed" {
			if !strings.Contains(result["output"].(string), "Container changed after submission") {
				t.Fatal("wrong execution failure", result)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale job did not fail: %v", result)
		}
		time.Sleep(20 * time.Millisecond)
	}
	configurationChanged.Store(false)

	for image, want := range map[string]string{"nginx:alpine": "succeeded", "bad:image": "failed"} {
		job := call(admin, "POST", base+"/images/pull", map[string]string{"image": image}, 202)
		jobID := job["id"].(string)
		deadline := time.Now().Add(5 * time.Second)
		for {
			result := call(admin, "GET", "/api/jobs/"+jobID, nil, 200)
			if result["state"] == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("job never became %s: %v", want, result)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	call(admin, "DELETE", base, nil, 200)
	call(admin, "PUT", "/api/settings", map[string]any{"instanceName": "Our fleet", "refreshSeconds": 10, "allowContainerRemoval": true}, 200)
	call(admin, "PUT", "/api/settings", map[string]any{"instanceName": "Our fleet", "refreshSeconds": 0, "allowContainerRemoval": true}, 400)
	stack := call(admin, "POST", "/api/stacks", map[string]string{"name": "example", "environmentId": id, "definition": "services:\n  app:\n    image: nginx:alpine\n"}, 200)
	if err = db.QueryRow(ctx, "SELECT definition FROM stacks WHERE id=$1", stack["id"]).Scan(&stored); err != nil || strings.Contains(stored, "nginx") {
		t.Fatal("stack was not encrypted")
	}
	call(admin, "DELETE", "/api/environments/"+id, nil, 409)
	for _, role := range []string{"viewer", "operator"} {
		call(admin, "POST", "/api/users", map[string]string{"username": role, "password": "long-test-password", "role": role}, 201)
		j, _ := cookiejar.New(nil)
		client := &http.Client{Jar: j}
		call(client, "POST", "/api/auth/login", map[string]string{"username": role, "password": "long-test-password"}, 200)
		call(client, "GET", "/api/environments", nil, 200)
		call(client, "POST", "/api/environments", map[string]string{}, 403)
		call(client, "PUT", "/api/settings", map[string]string{}, 403)
		call(client, "GET", "/api/stacks", nil, 403)
		call(client, "GET", "/api/audit", nil, 403)
		call(client, "GET", "/api/jobs", nil, 403)
		call(client, "GET", "/api/jobs/settings", nil, 403)
		call(client, "POST", base+"/containers", map[string]any{}, 403)
		call(client, "GET", base+"/containers/aaaaaaaaaaaa/definition", nil, 403)
		call(client, "POST", base+"/containers/aaaaaaaaaaaa/replace", map[string]any{}, 403)
		call(client, "POST", base+"/images/pull", map[string]string{"image": "denied"}, 403)
		call(client, "GET", fmt.Sprintf("/api/environments/%s/containers/%s/inspect", id, strings.Repeat("a", 64)), nil, 403)
		if role == "viewer" {
			call(client, "POST", fmt.Sprintf("/api/environments/%s/containers/%s/stop", id, strings.Repeat("a", 64)), nil, 403)
			call(client, "GET", fmt.Sprintf("/api/environments/%s/containers/%s/logs", id, strings.Repeat("a", 64)), nil, 403)
		}
	}
	call(admin, "DELETE", "/api/stacks/"+stack["id"].(string), nil, 200)
	call(admin, "DELETE", "/api/environments/"+id, nil, 200)
	var audits int
	_ = db.QueryRow(ctx, "SELECT count(*) FROM audit").Scan(&audits)
	if audits < 8 {
		t.Fatalf("only %d audit records", audits)
	}
	call(admin, "POST", "/api/me/password", map[string]string{"current": "wrong", "password": "new-long-password"}, 403)
	call(admin, "POST", "/api/me/password", map[string]string{"current": "long-test-password", "password": "new-long-password"}, 200)
	call(admin, "GET", "/api/me", nil, 401)
	call(admin, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "long-test-password"}, 401)
	call(admin, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "new-long-password"}, 200)
	call(admin, "POST", "/api/auth/logout", map[string]string{}, 200)
	call(admin, "GET", "/api/me", nil, 401)
}
