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
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestImageManagement drives local image management against a TLS engine
// fixture, with update checks against a TLS registry fixture.
func TestImageManagement(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Registry: Basic authentication for robot/s3cret; tag 1.0 is current, 2.0 moved on.
	digest1, digest2 := "sha256:"+strings.Repeat("1", 64), "sha256:"+strings.Repeat("2", 64)
	registry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "robot" || pass != "s3cret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v2/team/app/manifests/1.0":
			w.Header().Set("Docker-Content-Digest", digest1)
		case "/v2/team/app/manifests/2.0":
			w.Header().Set("Docker-Content-Digest", digest2)
		default:
			w.WriteHeader(404)
		}
	}))
	defer registry.Close()
	host := strings.TrimPrefix(registry.URL, "https://")
	registryCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: registry.Certificate().Raw}))

	// Engine: three images, one used by a container.
	inUse, local, broken := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	var mu sync.Mutex
	var deletes, prunes []string
	engine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/v1.47")
		switch {
		case path == "/version":
			fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
		case path == "/images/json":
			fmt.Fprintf(w, `[{"Id":"sha256:%s","RepoTags":["%s/team/app:1.0","%s/team/app:2.0"],"RepoDigests":["%s/team/app@%s"],"Created":1700000000,"Size":1048576},
{"Id":"sha256:%s","RepoTags":["local-build:dev"],"RepoDigests":[],"Created":1800000000,"Size":2048},
{"Id":"sha256:%s","RepoTags":["<none>:<none>"],"RepoDigests":["<none>@<none>"],"Created":1600000000,"Size":10}]`, inUse, host, host, host, digest1, local, broken)
		case path == "/containers/json":
			fmt.Fprintf(w, `[{"Id":"x","ImageID":"sha256:%s"},{"Id":"y","ImageID":"sha256:%s"}]`, inUse, inUse)
		case path == "/images/sha256:"+inUse+"/json":
			fmt.Fprintf(w, `{"Id":"sha256:%s","RepoTags":["%s/team/app:1.0","%s/team/app:2.0"],"Config":{"Env":["BUILD=1"]}}`, inUse, host, host)
		case path == "/images/sha256:"+inUse+"/history":
			fmt.Fprint(w, `[{"Id":"sha256:top","Created":1700000000,"CreatedBy":"/bin/sh -c #(nop) CMD [\"nginx\"]","Size":0,"Tags":["app:1.0"],"Comment":""},{"Id":"<missing>","Created":1690000000,"CreatedBy":"ADD rootfs.tar /","Size":1048576,"Tags":null,"Comment":"base"}]`)
		case r.Method == "DELETE" && strings.HasPrefix(path, "/images/"):
			mu.Lock()
			deletes = append(deletes, strings.TrimPrefix(path, "/images/")+"?"+r.URL.RawQuery)
			mu.Unlock()
			if strings.Contains(path, inUse) && r.URL.Query().Get("force") != "true" {
				w.WriteHeader(409)
				fmt.Fprint(w, `{"message":"conflict: unable to delete image (must be forced) - image is being used by stopped container x"}`)
				return
			}
			fmt.Fprintf(w, `[{"Untagged":"%s"},{"Deleted":"sha256:%s"}]`, strings.TrimPrefix(path, "/images/"), inUse)
		case r.Method == "POST" && path == "/images/prune":
			mu.Lock()
			prunes = append(prunes, r.URL.Query().Get("filters"))
			mu.Unlock()
			fmt.Fprintf(w, `{"ImagesDeleted":[{"Untagged":"old:1"},{"Deleted":"sha256:%s"}],"SpaceReclaimed":1572864}`, broken)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"not found"}`)
		}
	}))
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	engineCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	engineKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "images_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{2}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "image-admin", "password": "image-long-password", "setupToken": "setup"}, 200)
	for name, role := range map[string]string{"image-operator": "operator", "image-viewer": "viewer"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": role}, 201)
	}
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "image-operator", "password": "image-operator-password"}, 200)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "image-viewer", "password": "image-viewer-password"}, 200)
	var env struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "fixture", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": engineCA, "certificate": engineCA, "key": engineKey}}, 200), &env)
	base := "/api/environments/" + env.ID + "/images"

	// Listing: newest first, tags without <none>, dangling and usage counts.
	var list []struct {
		ID         string
		Tags       []string
		Digests    []string
		Size       int64
		Containers int
		Dangling   bool
	}
	json.Unmarshal(call(viewer, "GET", base, nil, 200), &list)
	if len(list) != 3 || list[0].ID != "sha256:"+local || list[1].Containers != 2 || len(list[1].Tags) != 2 || !list[2].Dangling || len(list[2].Tags) != 0 || len(list[2].Digests) != 0 {
		t.Fatalf("list %+v", list)
	}

	// Inspection and layers are administrator-only.
	call(viewer, "GET", base+"/sha256:"+inUse+"/inspect", nil, 403)
	call(operator, "GET", base+"/sha256:"+inUse+"/history", nil, 403)
	call(admin, "GET", base+"/not-an-id/inspect", nil, 400)
	if b := call(admin, "GET", base+"/sha256:"+inUse+"/inspect", nil, 200); !bytes.Contains(b, []byte("BUILD=1")) {
		t.Fatal(string(b))
	}
	var layers []struct {
		ID, CreatedBy, Comment string
		Size                   int64
		Tags                   []string
	}
	json.Unmarshal(call(admin, "GET", base+"/sha256:"+inUse+"/history", nil, 200), &layers)
	if len(layers) != 2 || layers[1].CreatedBy != "ADD rootfs.tar /" || layers[1].Size != 1048576 || layers[1].Tags == nil {
		t.Fatalf("layers %+v", layers)
	}

	// Removal: refused while in use, forced, or one tag untagged.
	call(operator, "DELETE", base+"/sha256:"+inUse, nil, 403)
	if b := call(admin, "DELETE", base+"/sha256:"+inUse, nil, 409); !bytes.Contains(b, []byte("being used")) {
		t.Fatal(string(b))
	}
	call(admin, "DELETE", base+"/sha256:"+inUse, map[string]any{"tag": "someone/else:1"}, 400)
	call(admin, "DELETE", base+"/sha256:"+inUse, map[string]any{"tag": host + "/team/app:2.0", "force": true}, 200)
	call(admin, "DELETE", base+"/sha256:"+inUse, map[string]any{"force": true}, 200)
	mu.Lock()
	got := strings.Join(deletes, " ")
	mu.Unlock()
	want := "sha256:" + inUse + "?force=false&noprune=false " + host + "/team/app:2.0?force=true&noprune=false sha256:" + inUse + "?force=true&noprune=false"
	if got != want {
		t.Fatalf("engine deletes\n got %s\nwant %s", got, want)
	}

	// Pruning runs as an execution and reports reclaimed space.
	wait := func(id string) map[string]any {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			var j map[string]any
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+id, nil, 200), &j)
			if j["state"] != "pending" && j["state"] != "running" {
				return j
			}
		}
		t.Fatal("prune did not finish")
		return nil
	}
	call(operator, "POST", base+"/prune", nil, 403)
	var job struct{ ID string }
	json.Unmarshal(call(admin, "POST", base+"/prune", nil, 202), &job)
	j := wait(job.ID)
	if j["state"] != "succeeded" || !strings.Contains(j["output"].(string), "Reclaimed 1.5 MiB") || !strings.Contains(j["output"].(string), "dangling") {
		t.Fatalf("prune %v", j)
	}
	json.Unmarshal(call(admin, "POST", base+"/prune", map[string]bool{"all": true}, 202), &job)
	if j = wait(job.ID); j["state"] != "succeeded" || !strings.Contains(j["output"].(string), "no container uses") {
		t.Fatalf("prune all %v", j)
	}
	if strings.Join(prunes, " ") != `{"dangling":["true"]} {"dangling":["false"]}` {
		t.Fatalf("prune filters %v", prunes)
	}

	// Update checks use registry credentials; nothing is pulled.
	call(viewer, "POST", base+"/updates", nil, 403)
	call(admin, "POST", "/api/registries", map[string]any{"name": "Fixture", "provider": "custom", "address": host, "username": "robot", "secret": "s3cret", "ca": registryCA}, 200)
	var updates []struct{ ImageID, Tag, Status, Remote, Message string }
	json.Unmarshal(call(operator, "POST", base+"/updates", nil, 200), &updates)
	status := map[string]string{}
	for _, u := range updates {
		status[u.Tag] = u.Status
	}
	if len(updates) != 3 || status[host+"/team/app:1.0"] != "current" || status[host+"/team/app:2.0"] != "available" || status["local-build:dev"] != "local" {
		t.Fatalf("updates %+v", updates)
	}
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='image.remove'`).Scan(&audits)
	// The in-use refusal, the untag and the forced removal; invalid requests stop earlier.
	if audits != 3 {
		t.Fatalf("image.remove audits %d", audits)
	}
}
