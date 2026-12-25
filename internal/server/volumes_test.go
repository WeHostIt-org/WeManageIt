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

// fakeVolumes is a Docker engine that keeps volumes in memory, with one
// container (web) mounting the data volume.
type fakeVolumes struct {
	mu       sync.Mutex
	volumes  map[string]map[string]any
	requests []string
}

const volumeWebID = "1111111111111111111111111111111111111111111111111111111111111111"

func (f *fakeVolumes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, r.Method+" "+path+"?"+r.URL.RawQuery+" "+string(body))
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"message":%q}`, message)
	}
	used := map[string]bool{"data": true}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case path == "/containers/json":
		fmt.Fprintf(w, `[{"Id":%q,"Names":["/web"],"State":"running","Mounts":[{"Type":"volume","Name":"data","Destination":"/var/lib/data","RW":true},{"Type":"bind","Source":"/srv","Destination":"/srv","RW":false}]}]`, volumeWebID)
	case path == "/containers/web/json":
		fmt.Fprintf(w, `{"Id":%q,"Name":"/web","Config":{"Image":"nginx:1","Env":["MODE=prod"],"Cmd":["serve"],"Labels":{}},"HostConfig":{"NetworkMode":"bridge","Binds":["data:/var/lib/data"]},"Mounts":[{"Type":"volume","Name":"data","Source":"/var/lib/docker/volumes/data/_data","Destination":"/var/lib/data","RW":true}],"State":{"Running":true},"NetworkSettings":{"Networks":{"bridge":{}}}}`, volumeWebID)
	case strings.HasPrefix(path, "/containers/"):
		fail(404, "No such container: "+parts[1])
	case path == "/volumes" && r.Method == "GET":
		list := []map[string]any{}
		for _, v := range f.volumes {
			list = append(list, v)
		}
		json.NewEncoder(w).Encode(map[string]any{"Volumes": list, "Warnings": nil})
	case path == "/system/df":
		list := []map[string]any{}
		for name := range f.volumes {
			list = append(list, map[string]any{"Name": name, "UsageData": map[string]any{"Size": 4096, "RefCount": 1}})
		}
		json.NewEncoder(w).Encode(map[string]any{"Volumes": list})
	case path == "/volumes/create":
		var in map[string]any
		json.Unmarshal(body, &in)
		name := in["Name"].(string)
		v := map[string]any{"Name": name, "Driver": in["Driver"], "Scope": "local", "Mountpoint": "/var/lib/docker/volumes/" + name + "/_data", "Options": in["DriverOpts"], "Labels": in["Labels"], "CreatedAt": "2026-10-08T10:00:00Z"}
		f.volumes[name] = v
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(v)
	case path == "/volumes/prune":
		removed := []string{}
		all := strings.Contains(r.URL.Query().Get("filters"), `"all"`)
		for name, v := range f.volumes {
			labels, _ := v["Labels"].(map[string]any)
			_, anon := labels["com.docker.volume.anonymous"]
			if !used[name] && (all || anon) {
				removed = append(removed, name)
				delete(f.volumes, name)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"VolumesDeleted": removed, "SpaceReclaimed": 1024 * len(removed)})
	case len(parts) == 2 && parts[0] == "volumes":
		v := f.volumes[parts[1]]
		if v == nil {
			fail(404, "get "+parts[1]+": no such volume")
			return
		}
		if r.Method == "DELETE" {
			if used[parts[1]] {
				fail(409, "remove "+parts[1]+": volume is in use - ["+volumeWebID+"]")
				return
			}
			delete(f.volumes, parts[1])
			w.WriteHeader(204)
			return
		}
		json.NewEncoder(w).Encode(v)
	default:
		fail(404, "not found")
	}
}

// TestVolumeManagement lists, creates, inspects, attaches, prunes and
// removes volumes on a TLS engine, with validation and access.
func TestVolumeManagement(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fake := &fakeVolumes{volumes: map[string]map[string]any{
		"data":                  {"Name": "data", "Driver": "local", "Scope": "local", "Mountpoint": "/var/lib/docker/volumes/data/_data", "Labels": map[string]any{}},
		strings.Repeat("a", 64): {"Name": strings.Repeat("a", 64), "Driver": "local", "Scope": "local", "Labels": map[string]any{"com.docker.volume.anonymous": ""}},
	}}
	engine := httptest.NewTLSServer(fake)
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "volumes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{8}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	// Replacements are captured instead of run.
	var mu sync.Mutex
	var replaced []string
	app.Jobs.Handle("container.replace", func(ctx context.Context, raw json.RawMessage, out io.Writer) error {
		mu.Lock()
		replaced = append(replaced, string(raw))
		mu.Unlock()
		return nil
	})
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, viewer := client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "vol-admin", "password": "vol-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "vol-viewer", "password": "vol-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "vol-viewer", "password": "vol-viewer-password"}, 200)
	var env struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "engine", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": key}}, 200), &env)
	base := "/api/environments/" + env.ID + "/volumes"

	type volume struct {
		Name, Driver, Mountpoint string
		Anonymous                bool
		Size                     int64
		Options, Labels          map[string]string
		Containers               []struct {
			Name, Target string
			ReadOnly     bool
		}
	}
	list := func(query string) []volume {
		var out []volume
		json.Unmarshal(call(viewer, "GET", base+query, nil, 200), &out)
		return out
	}
	l := list("")
	if len(l) != 2 || l[0].Name != "data" || l[0].Anonymous || !l[1].Anonymous || l[0].Size != -1 || len(l[0].Containers) != 1 || l[0].Containers[0].Target != "/var/lib/data" || len(l[1].Containers) != 0 {
		t.Fatalf("list %+v", l)
	}
	if l = list("?sizes=true"); l[0].Size != 4096 {
		t.Fatalf("sizes %+v", l)
	}

	// Validation and access.
	for _, bad := range []map[string]any{
		{"name": ""},
		{"name": "bad name"},
		{"name": "-dash"},
		{"name": "app", "driver": "Bad Driver"},
		{"name": "app", "options": map[string]string{"bad key": "x"}},
		{"name": "app", "labels": map[string]string{"k": "line\nbreak"}},
	} {
		call(admin, "POST", base, bad, 400)
	}
	input := map[string]any{"name": "media", "options": map[string]string{"type": "nfs", "o": "addr=10.0.0.5,rw", "device": ":/exports/media"}, "labels": map[string]string{"team": "web"}}
	call(viewer, "POST", base, input, 403)
	var created volume
	json.Unmarshal(call(admin, "POST", base, input, 201), &created)
	if created.Name != "media" || created.Driver != "local" || created.Options["type"] != "nfs" || created.Labels["team"] != "web" {
		t.Fatalf("created %+v", created)
	}
	// Docker would return the existing volume; WeManageIt refuses instead.
	call(admin, "POST", base, input, 409)
	if raw := call(viewer, "GET", base+"/media", nil, 200); !bytes.Contains(raw, []byte(`"Name":"media"`)) {
		t.Fatalf("inspect %s", raw)
	}
	call(viewer, "GET", base+"/missing", nil, 404)
	call(viewer, "GET", base+"/bad%20name", nil, 400)

	// Attach media to web by queueing a replacement that keeps its settings.
	call(viewer, "POST", base+"/media/attach", map[string]any{"container": "web", "target": "/media"}, 403)
	for _, bad := range []map[string]any{
		{"container": "web", "target": "media"},
		{"container": "web", "target": "/"},
		{"container": "web", "target": "/a/../b"},
		{"container": "bad name", "target": "/media"},
	} {
		call(admin, "POST", base+"/media/attach", bad, 400)
	}
	call(admin, "POST", base+"/missing/attach", map[string]any{"container": "web", "target": "/media"}, 404)
	call(admin, "POST", base+"/media/attach", map[string]any{"container": "ghost", "target": "/media"}, 404)
	call(admin, "POST", base+"/media/attach", map[string]any{"container": "web", "target": "/var/lib/data"}, 409)
	call(admin, "POST", base+"/data/attach", map[string]any{"container": "web", "target": "/other"}, 409)
	var job struct{ ID string }
	json.Unmarshal(call(admin, "POST", base+"/media/attach", map[string]any{"container": "web", "target": "/media", "readOnly": true}, 202), &job)
	deadline := time.Now().Add(20 * time.Second)
	for {
		var j struct{ State, Output string }
		json.Unmarshal(call(admin, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
		if j.State == "succeeded" {
			break
		}
		if j.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("attach job %s %s", j.State, j.Output)
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	payload := strings.Join(replaced, "")
	mu.Unlock()
	for _, want := range []string{`{"type":"volume","source":"media","target":"/media","readOnly":true}`, `"source":"data","target":"/var/lib/data"`, `MODE=prod`, `"Revision":"`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("replacement payload lacks %s: %s", want, payload)
		}
	}

	// One that gets a secret another administrator has to agree to is not
	// made again with another mount before they did.
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO container_bindings(environment_id,container_id,name,bindings) VALUES($1,$2,'web','{"TOKEN":"LIVE_TOKEN"}')`, env.ID, volumeWebID)
	call(admin, "PUT", "/api/shared-values/LIVE_TOKEN", map[string]any{"value": "Kt6yHb3qVx9mDs5rJw8n", "secret": true, "version": 0}, 200)
	second := map[string]any{}
	json.Unmarshal(call(admin, "GET", "/api/secrets/settings", nil, 200), &second)
	delete(second, "pending")
	second["secondApprover"] = true
	call(admin, "POST", "/api/users", map[string]string{"username": "vol-second", "password": "vol-second-password", "role": "admin"}, 201)
	call(admin, "PUT", "/api/secrets/settings", second, 200)
	if msg := string(call(admin, "POST", base+"/media/attach", map[string]any{"container": "web", "target": "/media"}, 403)); !strings.Contains(msg, "agree to LIVE_TOKEN") {
		t.Fatal(msg)
	}

	// Removal is refused while a container uses the volume.
	if msg := string(call(admin, "DELETE", base+"/data", nil, 409)); !strings.Contains(msg, "Remove the containers") {
		t.Fatal(msg)
	}
	call(viewer, "DELETE", base+"/media", nil, 403)
	call(admin, "DELETE", base+"/media", nil, 200)
	call(admin, "DELETE", base+"/media", nil, 404)

	// Prune removes unused anonymous volumes, or every unused volume with all.
	call(admin, "POST", base, map[string]any{"name": "spare"}, 201)
	var pruned struct {
		Removed        []string
		SpaceReclaimed int64
	}
	json.Unmarshal(call(admin, "POST", base+"/prune", nil, 200), &pruned)
	if strings.Join(pruned.Removed, ",") != strings.Repeat("a", 64) || pruned.SpaceReclaimed != 1024 {
		t.Fatalf("pruned %+v", pruned)
	}
	json.Unmarshal(call(admin, "POST", base+"/prune", map[string]bool{"all": true}, 200), &pruned)
	if strings.Join(pruned.Removed, ",") != "spare" || len(list("")) != 1 {
		t.Fatalf("pruned all %+v", pruned)
	}
	call(viewer, "POST", base+"/prune", nil, 403)
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'volume.%' AND outcome='success'`).Scan(&audits)
	if audits != 6 {
		t.Fatalf("audits %d", audits)
	}
}
