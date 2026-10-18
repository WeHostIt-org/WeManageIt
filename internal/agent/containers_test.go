package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// fakeEngine is a Docker engine with one container, web, and what the
// tests need of the API: inspect, pause, stop, exec, images, volumes,
// networks and creating containers.
type fakeEngine struct {
	mu         sync.Mutex
	dir        string
	containers map[string]map[string]any
	images     map[string]bool
	volumes    map[string]string
	networks   map[string]bool
	events     []string
	created    []map[string]any
	loaded     []byte
	execs      [][]string
	execExit   int
}

func (f *fakeEngine) event(s string) {
	f.mu.Lock()
	f.events = append(f.events, s)
	f.mu.Unlock()
}

// find looks a container up as Docker does: by its ID or its name.
func (f *fakeEngine) find(name string) (string, map[string]any) {
	for id, ct := range f.containers {
		if id == name || ct["Id"] == name || strings.TrimPrefix(ct["Name"].(string), "/") == name {
			return id, ct
		}
	}
	return "", nil
}

func newFakeEngine(t *testing.T, dir string) (*fakeEngine, string) {
	t.Helper()
	f := &fakeEngine{dir: dir, containers: map[string]map[string]any{}, images: map[string]bool{"sha256:img1": true}, volumes: map[string]string{}, networks: map[string]bool{"appnet": true}}
	socket := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	missing := func(w http.ResponseWriter, what string) {
		w.WriteHeader(404)
		write(w, map[string]string{"message": "No such " + what})
	}
	mux.HandleFunc("GET /containers/{name}/json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ct := f.find(r.PathValue("name")); ct != nil {
			write(w, ct)
			return
		}
		missing(w, "container")
	})
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		list := []map[string]any{}
		for _, ct := range f.containers {
			if ct["State"].(map[string]any)["Running"] == true {
				ports := []map[string]any{}
				if host, ok := ct["HostConfig"].(map[string]any); ok && host["PortBindings"] != nil {
					ports = append(ports, map[string]any{"PublicPort": 8080})
				}
				list = append(list, map[string]any{"Names": []string{ct["Name"].(string)}, "Ports": ports, "Mounts": []any{}})
			}
		}
		write(w, list)
	})
	mux.HandleFunc("POST /containers/{id}/{op}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id, ct := f.find(r.PathValue("id"))
		if ct == nil {
			missing(w, "container")
			return
		}
		op := r.PathValue("op")
		state := ct["State"].(map[string]any)
		switch op {
		case "pause", "unpause":
			state["Paused"] = op == "pause"
		case "stop":
			state["Running"] = false
		case "start":
			state["Running"] = true
		case "rename":
			ct["Name"] = "/" + r.URL.Query().Get("name")
		case "exec":
			var body struct{ Cmd []string }
			json.NewDecoder(r.Body).Decode(&body)
			f.execs = append(f.execs, body.Cmd)
			write(w, map[string]string{"Id": "exec1"})
			return
		}
		f.events = append(f.events, op+" "+strings.TrimPrefix(ct["Name"].(string), "/"))
		_ = id
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /exec/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		msg := []byte("dumped the database\n")
		header := make([]byte, 8)
		header[0] = 1
		binary.BigEndian.PutUint32(header[4:], uint32(len(msg)))
		w.Write(append(header, msg...))
	})
	mux.HandleFunc("GET /exec/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"ExitCode": f.execExit, "Running": false})
	})
	mux.HandleFunc("GET /images/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.images[r.PathValue("id")] {
			missing(w, "image")
			return
		}
		write(w, map[string]any{"RepoDigests": []string{"nginx@sha256:abc"}, "Architecture": "amd64"})
	})
	mux.HandleFunc("GET /images/{id}/get", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "fake-image-tar") })
	mux.HandleFunc("POST /images/load", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.loaded, f.images["sha256:img1"] = b, true
		f.mu.Unlock()
		write(w, map[string]string{"stream": "Loaded image"})
	})
	mux.HandleFunc("POST /images/create", func(w http.ResponseWriter, r *http.Request) {
		f.event("pull " + r.URL.Query().Get("fromImage"))
		write(w, map[string]string{"status": "Downloaded"})
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) { write(w, map[string]string{"Architecture": "x86_64"}) })
	mux.HandleFunc("GET /volumes/{name}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if p, ok := f.volumes[r.PathValue("name")]; ok {
			write(w, map[string]string{"Name": r.PathValue("name"), "Mountpoint": p})
			return
		}
		missing(w, "volume")
	})
	mux.HandleFunc("POST /volumes/create", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		json.NewDecoder(r.Body).Decode(&body)
		p := filepath.Join(dir, "volumes", body.Name, "_data")
		os.MkdirAll(p, 0o755)
		f.mu.Lock()
		f.volumes[body.Name] = p
		f.mu.Unlock()
		write(w, map[string]string{"Name": body.Name, "Mountpoint": p})
	})
	mux.HandleFunc("DELETE /volumes/{name}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		delete(f.volumes, r.PathValue("name"))
		f.events = append(f.events, "remove volume "+r.PathValue("name"))
		f.mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /networks/{name}", func(w http.ResponseWriter, r *http.Request) {
		if f.networks[r.PathValue("name")] {
			write(w, map[string]string{"Name": r.PathValue("name")})
			return
		}
		missing(w, "network")
	})
	mux.HandleFunc("POST /networks/create", func(w http.ResponseWriter, r *http.Request) { write(w, map[string]string{"Id": "n1"}) })
	mux.HandleFunc("POST /networks/{name}/connect", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("POST /containers/create", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		name := r.URL.Query().Get("name")
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ct := f.find(name); ct != nil {
			w.WriteHeader(409)
			write(w, map[string]string{"message": "Conflict. The container name is already in use"})
			return
		}
		id := "new" + name
		f.created = append(f.created, body)
		f.containers[id] = map[string]any{"Id": id, "Name": "/" + name, "Image": body["Image"], "State": map[string]any{"Running": false, "Status": "created"}, "Config": map[string]any{"Image": body["Image"]}, "HostConfig": body["HostConfig"]}
		write(w, map[string]string{"Id": id})
	})
	mux.HandleFunc("DELETE /containers/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id, _ := f.find(r.PathValue("id"))
		delete(f.containers, id)
		f.events = append(f.events, "remove container "+r.PathValue("id"))
		w.WriteHeader(204)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return f, socket
}

// addWeb adds the web container: a volume, a bind directory, the Docker
// socket (not data) and a tmpfs, in a Compose project, publishing 8080.
func (f *fakeEngine) addWeb(t *testing.T, socket string) {
	t.Helper()
	data := filepath.Join(f.dir, "volumes", "pgdata", "_data")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "table"), []byte("rows"), 0o600)
	app := filepath.Join(f.dir, "srv", "app")
	os.MkdirAll(app, 0o755)
	os.WriteFile(filepath.Join(app, "settings.yml"), []byte("debug: false"), 0o600)
	compose := filepath.Join(f.dir, "srv", "compose.yaml")
	os.WriteFile(compose, []byte("services:\n  web:\n    image: nginx:1.27\n"), 0o600)
	f.volumes["pgdata"] = data
	f.containers["c1"] = map[string]any{
		"Id": "c1aaaaaaaaaa", "Name": "/web", "Image": "sha256:img1",
		"State": map[string]any{"Running": true, "Paused": false, "Status": "running"},
		"Config": map[string]any{"Hostname": "c1aaaaaaaaaa", "Image": "nginx:1.27", "Env": []string{"MODE=prod"}, "Labels": map[string]any{
			"com.docker.compose.project": "shop", "com.docker.compose.service": "web",
			"com.docker.compose.project.working_dir": filepath.Join(f.dir, "srv"), "com.docker.compose.project.config_files": compose,
		}},
		"Mounts": []map[string]any{
			{"Type": "volume", "Name": "pgdata", "Source": data, "Destination": "/var/lib/data", "Driver": "local", "RW": true},
			{"Type": "bind", "Source": app, "Destination": "/app", "RW": false},
			{"Type": "bind", "Source": socket, "Destination": "/var/run/docker.sock", "RW": true},
			{"Type": "tmpfs", "Source": "", "Destination": "/cache", "RW": true},
		},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"appnet": map[string]any{"Aliases": []string{"web"}}}},
		"HostConfig":      map[string]any{"NetworkMode": "appnet", "Binds": []string{app + ":/app:ro"}, "PortBindings": map[string]any{"80/tcp": []map[string]string{{"HostIp": "", "HostPort": "8080"}}}},
	}
}

func runTask(t *testing.T, c *Client, ctx context.Context, action string, spec agentprotocol.Backup, result any) string {
	t.Helper()
	body, _ := json.Marshal(spec)
	var out bytes.Buffer
	if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
		t.Fatalf("%s: %v\n%s", action, err, out.String())
	}
	text, line, found := strings.Cut(out.String(), agentprotocol.BackupResultMarker)
	if result != nil {
		if !found || json.Unmarshal([]byte(line), result) != nil {
			t.Fatalf("%s: no result line:\n%s", action, out.String())
		}
		return text
	}
	return out.String()
}

// TestContainerResolve classifies a container's mounts without restic.
func TestContainerResolve(t *testing.T) {
	dir := t.TempDir()
	f, socket := newFakeEngine(t, dir)
	f.addWeb(t, socket)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket, Backups: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	src := agentprotocol.BackupSource{Name: "web", Kind: "container", Container: "web", Consistency: "pause", IncludeImage: true}
	var items []agentprotocol.BackupItem
	raw := runTask(t, c, ctx, "resolve", agentprotocol.Backup{Policy: "p", Sources: []agentprotocol.BackupSource{src}}, nil)
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatal(raw)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.Target] = it.Reason
		if strings.HasSuffix(it.Target, "/var/lib/data") || strings.HasSuffix(it.Target, " /app") || strings.HasSuffix(it.Target, "configuration") {
			if !it.Protected {
				t.Fatalf("%s not protected: %s", it.Target, it.Reason)
			}
		}
	}
	if !strings.HasPrefix(got["web /var/run/docker.sock"], notData) || !strings.HasPrefix(got["web /cache"], notData) || !excused(got["web /cache"]) {
		t.Fatalf("non-data mounts: %v", got)
	}
	if _, ok := got["web image nginx:1.27"]; !ok {
		t.Fatalf("no image item: %v", got)
	}
	// Exec consistency needs -backup-commands; a missing container is named.
	for _, s := range []agentprotocol.BackupSource{
		{Name: "web", Kind: "container", Container: "web", Consistency: "exec", PreExec: []string{"true"}},
		{Name: "gone", Kind: "container", Container: "gone"},
	} {
		raw = runTask(t, c, ctx, "resolve", agentprotocol.Backup{Policy: "p", Sources: []agentprotocol.BackupSource{s}}, nil)
		json.Unmarshal([]byte(raw), &items)
		if len(items) != 1 || items[0].Protected || !(strings.Contains(items[0].Reason, "-backup-commands") || strings.Contains(items[0].Reason, "No container named gone")) {
			t.Fatalf("%s: %+v", s.Name, items)
		}
	}
}

// TestContainerDockerCalls makes the calls a capture makes around its copy,
// without restic: it finds the container by name, then pauses, unpauses
// and runs a command in it by the ID Docker answered, as the capture does.
func TestContainerDockerCalls(t *testing.T) {
	dir := t.TempDir()
	f, socket := newFakeEngine(t, dir)
	f.addWeb(t, socket)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket, Backups: true, BackupCommands: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ct, err := c.inspectContainer(ctx, "web")
	if err != nil || ct.ID != "c1aaaaaaaaaa" || ct.Name != "web" {
		t.Fatalf("inspect %+v %v", ct, err)
	}
	for _, op := range []string{"pause", "unpause"} {
		if err := c.dockerJSON(ctx, "POST", "/containers/"+ct.ID+"/"+op, nil, nil); err != nil {
			t.Fatalf("%s by ID: %v", op, err)
		}
	}
	var out bytes.Buffer
	code, err := c.dockerExec(ctx, ct.ID, []string{"pg_dumpall"}, nil, &out)
	if err != nil || code != 0 || out.String() != "dumped the database\n" {
		t.Fatalf("exec by ID: %d %v %q", code, err, out.String())
	}
	if !slices.Equal(f.events, []string{"pause web", "unpause web"}) || len(f.execs) != 1 {
		t.Fatalf("events %v execs %v", f.events, f.execs)
	}
}

// TestContainerBackupRestore captures a container with real restic and a
// fake engine, then restores it alongside, in place of the original, and
// as a restore test.
func TestContainerBackupRestore(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	f, socket := newFakeEngine(t, dir)
	f.addWeb(t, socket)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket, Backups: true, BackupCommands: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dest := agentprotocol.BackupDestination{ID: "a", Name: "primary", Repository: filepath.Join(dir, "repo"), Password: "repository-password"}
	spec := agentprotocol.Backup{Policy: "11111111-2222-4333-8444-555555555555", Name: "web", Host: "server-01", Destinations: []agentprotocol.BackupDestination{dest},
		Sources: []agentprotocol.BackupSource{{Name: "web", Kind: "container", Container: "web", Consistency: "pause", IncludeImage: true}}}
	var result agentprotocol.BackupResult
	output := runTask(t, c, ctx, "run", spec, &result)
	if result.Status != "succeeded" || len(result.Destinations[0].Snapshots) != 2 {
		t.Fatalf("result %+v\n%s", result, output)
	}
	if !slices.Equal(f.events, []string{"pause web", "unpause web"}) {
		t.Fatalf("events %v", f.events)
	}
	// The snapshots carry the capture's tags; the manifest is readable.
	cmd := exec.Command(restic, "snapshots", "--json")
	cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+dest.Repository, "RESTIC_PASSWORD="+dest.Password, "RESTIC_CACHE_DIR="+filepath.Join(dir, "cache"))
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var snaps []struct {
		ID   string   `json:"id"`
		Tags []string `json:"tags"`
	}
	json.Unmarshal(b, &snaps)
	data, image, manifest, capture := "", "", "", ""
	for _, s := range snaps {
		if !slices.Contains(s.Tags, "wmi:container:web") {
			t.Fatalf("tags %v", s.Tags)
		}
		for _, tag := range s.Tags {
			if v, ok := strings.CutPrefix(tag, agentprotocol.TagManifest); ok {
				manifest = v
			}
			if v, ok := strings.CutPrefix(tag, agentprotocol.TagCapture); ok {
				if capture != "" && capture != v {
					t.Fatalf("captures differ: %s %s", capture, v)
				}
				capture = v
			}
		}
		if slices.Contains(s.Tags, "wmi:part:data") {
			data = s.ID
		} else if slices.Contains(s.Tags, "wmi:part:image") {
			image = s.ID
		}
	}
	if data == "" || image == "" || manifest == "" {
		t.Fatalf("snapshots %+v", snaps)
	}
	var m agentprotocol.ContainerManifest
	env, cleanup, _ := c.resticEnv(dest)
	defer cleanup()
	if err := readManifest(ctx, restic, env, data, manifest, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "web" || m.Compose == nil || m.Compose.Project != "shop" || len(m.Compose.Staged) != 1 || m.ImageFile != "/web.image.tar" || len(m.Mounts) != 4 {
		t.Fatalf("manifest %+v", m)
	}

	restore := func(r agentprotocol.BackupContainerRestore) (agentprotocol.BackupContainerRestoreResult, string) {
		t.Helper()
		r.Snapshot, r.Manifest = data, manifest
		var res agentprotocol.BackupContainerRestoreResult
		out := runTask(t, c, ctx, "container-restore", agentprotocol.Backup{Destinations: []agentprotocol.BackupDestination{dest}, ContainerRestore: &r}, &res)
		return res, out
	}
	bindRoot := filepath.Join(dir, "restored")
	// Alongside, the published port collides with the running original.
	res, out := restore(agentprotocol.BackupContainerRestore{Name: "web-copy", Mode: "alongside", BindRoot: bindRoot, Suffix: "abcd1234", DryRun: true})
	if res.Status != "planned" || res.Plan == nil || !slices.ContainsFunc(res.Plan.Conflicts, func(s string) bool { return strings.Contains(s, "Port 8080") }) {
		t.Fatalf("plan %+v\n%s", res.Plan, out)
	}
	if res.Plan.Image.Action != "present" || len(res.Plan.Volumes) != 1 || res.Plan.Volumes[0].Name != "pgdata-restored-abcd1234" || res.Plan.Volumes[0].Files != 1 {
		t.Fatalf("plan %+v", res.Plan)
	}
	res, out = restore(agentprotocol.BackupContainerRestore{Name: "web-copy", Mode: "alongside", BindRoot: bindRoot, Suffix: "abcd1234"})
	if res.Status != "failed" || !strings.Contains(res.Error, "Port 8080") {
		t.Fatalf("restore with a conflict %+v\n%s", res, out)
	}
	res, out = restore(agentprotocol.BackupContainerRestore{Name: "web-copy", Mode: "alongside", BindRoot: bindRoot, Suffix: "abcd1234", DropPorts: true, Start: true})
	if res.Status != "restored" {
		t.Fatalf("restore %+v\n%s", res, out)
	}
	if b, _ := os.ReadFile(filepath.Join(f.volumes["pgdata-restored-abcd1234"], "table")); string(b) != "rows" {
		t.Fatalf("volume data %q\n%s", b, out)
	}
	if b, _ := os.ReadFile(filepath.Join(bindRoot+treePath(filepath.Join(dir, "srv", "app")), "settings.yml")); string(b) != "debug: false" {
		t.Fatalf("bind data %q\n%s", b, out)
	}
	body := f.created[len(f.created)-1]
	host := body["HostConfig"].(map[string]any)
	if body["Image"] != "sha256:img1" || host["PortBindings"] != nil || host["Binds"] != nil || body["Hostname"] != nil {
		t.Fatalf("create %v", body)
	}
	mounts, _ := json.Marshal(host["Mounts"])
	for _, want := range []string{`"Source":"pgdata-restored-abcd1234"`, `"Target":"/var/run/docker.sock"`, `"Target":"/app"`} {
		if !strings.Contains(string(mounts), want) {
			t.Fatalf("mounts lack %s: %s", want, mounts)
		}
	}
	if !strings.Contains(string(mustJSON(body["NetworkingConfig"])), `"appnet"`) {
		t.Fatalf("networking %v", body["NetworkingConfig"])
	}

	// Replacing keeps the original under another name.
	res, out = restore(agentprotocol.BackupContainerRestore{Mode: "replace", BindRoot: filepath.Join(dir, "replaced"), Suffix: "beef1234", Start: true})
	if res.Status != "restored" || res.Plan.Replaces == "" {
		t.Fatalf("replace %+v\n%s", res, out)
	}
	if _, orig := f.find(res.Plan.Replaces); orig == nil || orig["State"].(map[string]any)["Running"] != false {
		t.Fatalf("original not kept stopped as %s: %v", res.Plan.Replaces, f.events)
	}
	if _, now := f.find("web"); now == nil || now["Id"] != "newweb" {
		t.Fatalf("web not recreated")
	}

	// A restore test runs it without a network and removes it.
	delete(f.images, "sha256:img1")
	r := agentprotocol.BackupContainerRestore{Test: true, Suffix: "feed1234", Window: 1, ImageSnapshot: image}
	res, out = restore(r)
	if res.Status != "passed" || !res.CleanedUp || string(f.loaded) != "fake-image-tar" {
		t.Fatalf("test %+v loaded %q\n%s", res, f.loaded, out)
	}
	body = f.created[len(f.created)-1]
	if body["HostConfig"].(map[string]any)["NetworkMode"] != "none" || body["Labels"].(map[string]any)["com.docker.compose.project"] != nil {
		t.Fatalf("test create %v", body)
	}
	if _, left := f.find("wmi-restore-test-feed1234"); left != nil {
		t.Fatal("test container left behind")
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// TestContainerExecConsistency runs the pre and post commands inside the
// container around the copy, and a failing pre command saves nothing.
func TestContainerExecConsistency(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	f, socket := newFakeEngine(t, dir)
	f.addWeb(t, socket)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket, Backups: true, BackupCommands: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	spec := agentprotocol.Backup{Policy: "p1", Name: "web", Host: "server-01", Env: map[string]string{"PGPASSWORD": "secret-pg-password"},
		Destinations: []agentprotocol.BackupDestination{{ID: "a", Name: "primary", Repository: filepath.Join(dir, "repo"), Password: "repository-password"}},
		Sources:      []agentprotocol.BackupSource{{Name: "web", Kind: "container", Container: "web", Consistency: "exec", PreExec: []string{"pg_dumpall", "-f", "/var/lib/data/dump.sql"}, PostExec: []string{"rm", "/var/lib/data/dump.sql"}}}}
	var result agentprotocol.BackupResult
	output := runTask(t, c, ctx, "run", spec, &result)
	if result.Status != "succeeded" || len(f.execs) != 2 || f.execs[0][0] != "pg_dumpall" || !strings.Contains(output, "dumped the database") {
		t.Fatalf("result %+v execs %v\n%s", result, f.execs, output)
	}
	f.execExit = 2
	output = runTask(t, c, ctx, "run", spec, &result)
	if result.Status != "failed" || !strings.Contains(output, "The pre command exited with status 2") {
		t.Fatalf("failing pre command: %+v\n%s", result, output)
	}
}
