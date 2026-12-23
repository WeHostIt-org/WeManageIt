package server

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// dockerHost is an in-memory Docker engine with containers, volumes, bind
// directories and networks, whose archive API reads and writes real tar
// streams, for moving workloads between two of them.
type dockerHost struct {
	mu         sync.Mutex
	containers map[string]*fakeBox
	volumes    map[string]*fakeVolume
	binds      map[string]map[string]string
	networks   map[string]map[string]any
	pulled     []string
	uidgid     int
	next       int
}

type fakeVolume struct {
	Driver  string
	Options map[string]string
	Labels  map[string]string
	Files   map[string]string
}

type fakeMount struct{ Type, Name, Source, Destination string }

type fakeBox struct {
	ID, Name, Image string
	Labels          map[string]string
	Running         bool
	FailStart       bool
	Restart         string
	Mounts          []fakeMount
	Networks        []string
	Ports           []string
	HostConfig      map[string]any
}

func newDockerHost() *dockerHost {
	return &dockerHost{containers: map[string]*fakeBox{}, volumes: map[string]*fakeVolume{}, binds: map[string]map[string]string{}, networks: map[string]map[string]any{}}
}

func (d *dockerHost) id() string {
	d.next++
	return fmt.Sprintf("%064x", 0xa000+d.next)
}

// files returns the storage behind a container path.
func (d *dockerHost) files(c *fakeBox, target string) map[string]string {
	for _, m := range c.Mounts {
		if m.Destination != target {
			continue
		}
		if m.Type == "volume" {
			if d.volumes[m.Name] == nil {
				d.volumes[m.Name] = &fakeVolume{Driver: "local", Files: map[string]string{}}
			}
			return d.volumes[m.Name].Files
		}
		if d.binds[m.Source] == nil {
			d.binds[m.Source] = map[string]string{}
		}
		return d.binds[m.Source]
	}
	return nil
}

func (d *dockerHost) inspect(c *fakeBox) map[string]any {
	mounts := []map[string]any{}
	for _, m := range c.Mounts {
		mounts = append(mounts, map[string]any{"Type": m.Type, "Name": m.Name, "Source": m.Source, "Destination": m.Destination, "Driver": "local", "RW": true})
	}
	nets := map[string]any{}
	for _, n := range c.Networks {
		nets[n] = map[string]any{"Aliases": []string{c.Name}}
	}
	status := "exited"
	if c.Running {
		status = "running"
	}
	host := c.HostConfig
	if host == nil {
		host = map[string]any{}
	}
	if c.Restart != "" {
		host["RestartPolicy"] = map[string]any{"Name": c.Restart}
	}
	if len(c.Ports) > 0 {
		bindings := map[string]any{}
		for _, p := range c.Ports {
			bindings[p+"/tcp"] = []map[string]string{{"HostIp": "", "HostPort": p}}
		}
		host["PortBindings"] = bindings
	}
	return map[string]any{"Id": c.ID, "Name": "/" + c.Name, "Config": map[string]any{"Image": c.Image, "Labels": c.Labels, "Env": []string{"MODE=prod"}, "Hostname": c.ID[:12]},
		"HostConfig": host, "Mounts": mounts, "NetworkSettings": map[string]any{"Networks": nets}, "State": map[string]any{"Status": status, "Running": c.Running}}
}

func (d *dockerHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/v1.47")
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"message":%q}`, msg)
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	box := func() *fakeBox {
		if len(parts) < 2 {
			return nil
		}
		for _, c := range d.containers {
			if c.ID == parts[1] || c.Name == parts[1] {
				return c
			}
		}
		return nil
	}
	switch {
	case p == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case p == "/containers/json":
		var filters map[string][]string
		_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
		rows := []map[string]any{}
		ids := []string{}
		for id := range d.containers {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			c := d.containers[id]
			if label := filters["label"]; len(label) > 0 {
				k, v, _ := strings.Cut(label[0], "=")
				if c.Labels[k] != v {
					continue
				}
			}
			if name := filters["name"]; len(name) > 0 && !regexp.MustCompile(name[0]).MatchString("/"+c.Name) {
				continue
			}
			state := "exited"
			if c.Running {
				state = "running"
			}
			ports := []map[string]any{}
			for _, port := range c.Ports {
				var n int
				fmt.Sscan(port, &n)
				ports = append(ports, map[string]any{"PublicPort": n, "Type": "tcp"})
			}
			rows = append(rows, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "State": state, "Labels": c.Labels, "Ports": ports})
		}
		json.NewEncoder(w).Encode(rows)
	case p == "/containers/create":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		host, _ := in["HostConfig"].(map[string]any)
		c := &fakeBox{ID: d.id(), Name: r.URL.Query().Get("name"), Image: fmt.Sprint(in["Image"]), Labels: map[string]string{}, HostConfig: host}
		if labels, ok := in["Labels"].(map[string]any); ok {
			for k, v := range labels {
				c.Labels[k] = fmt.Sprint(v)
			}
		}
		for _, raw := range host["Mounts"].([]any) {
			m := raw.(map[string]any)
			fm := fakeMount{Type: fmt.Sprint(m["Type"]), Destination: fmt.Sprint(m["Destination"])}
			if fm.Type == "volume" {
				fm.Name = fmt.Sprint(m["Name"])
			} else {
				fm.Source = fmt.Sprint(m["Source"])
			}
			c.Mounts = append(c.Mounts, fm)
		}
		if nets, ok := in["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any); ok {
			for n := range nets {
				if d.networks[n] == nil {
					fail(404, "network "+n+" not found")
					return
				}
				c.Networks = append(c.Networks, n)
			}
		}
		if c.Name == "broken" {
			c.FailStart = true
		}
		d.containers[c.ID] = c
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q}`, c.ID)
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "json":
		c := box()
		if c == nil {
			fail(404, "no such container")
			return
		}
		json.NewEncoder(w).Encode(d.inspect(c))
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "archive":
		c := box()
		target := r.URL.Query().Get("path")
		switch r.Method {
		case "HEAD":
			stat, _ := json.Marshal(map[string]any{"name": path.Base(target), "mode": uint32(1 << 31)})
			w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(stat))
		case "GET":
			files := d.files(c, target)
			if files == nil {
				fail(404, "no such path")
				return
			}
			w.Header().Set("Content-Type", "application/x-tar")
			tw := tar.NewWriter(w)
			top := path.Base(target)
			tw.WriteHeader(&tar.Header{Name: top + "/", Typeflag: tar.TypeDir, Mode: 0o755, Uid: 999})
			names := []string{}
			for n := range files {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				tw.WriteHeader(&tar.Header{Name: top + "/" + n, Mode: 0o640, Size: int64(len(files[n])), Uid: 999})
				io.WriteString(tw, files[n])
			}
			tw.Close()
		case "PUT":
			if r.URL.Query().Get("copyUIDGID") == "1" {
				d.uidgid++
			}
			tr := tar.NewReader(r.Body)
			for {
				h, err := tr.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					fail(400, "bad tar: "+err.Error())
					return
				}
				top, rest, _ := strings.Cut(strings.TrimSuffix(h.Name, "/"), "/")
				files := d.files(c, path.Join(target, top))
				if files == nil {
					fail(400, "no mount at "+path.Join(target, top))
					return
				}
				if h.Typeflag == tar.TypeReg {
					b, _ := io.ReadAll(tr)
					files[rest] = string(b)
				}
			}
		}
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "stop":
		box().Running = false
		w.WriteHeader(204)
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "start":
		c := box()
		if c.FailStart {
			fail(500, "port is already allocated")
			return
		}
		c.Running = true
		w.WriteHeader(204)
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "update":
		var in struct{ RestartPolicy struct{ Name string } }
		json.NewDecoder(r.Body).Decode(&in)
		box().Restart = in.RestartPolicy.Name
		fmt.Fprint(w, `{}`)
	case len(parts) == 2 && parts[0] == "containers" && r.Method == "DELETE":
		if c := box(); c != nil {
			for k, v := range d.containers {
				if v == c {
					delete(d.containers, k)
				}
			}
		}
		w.WriteHeader(204)
	case len(parts) == 2 && parts[0] == "volumes" && r.Method == "GET":
		v := d.volumes[parts[1]]
		if v == nil {
			fail(404, "no such volume")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Name": parts[1], "Driver": v.Driver, "Options": v.Options, "Labels": v.Labels})
	case p == "/volumes/create":
		var in struct {
			Name, Driver string
			DriverOpts   map[string]string
			Labels       map[string]string
		}
		json.NewDecoder(r.Body).Decode(&in)
		d.volumes[in.Name] = &fakeVolume{Driver: in.Driver, Options: in.DriverOpts, Labels: in.Labels, Files: map[string]string{}}
		w.WriteHeader(201)
		fmt.Fprint(w, `{}`)
	case len(parts) == 2 && parts[0] == "volumes" && r.Method == "DELETE":
		delete(d.volumes, parts[1])
		w.WriteHeader(204)
	case p == "/networks" && r.Method == "GET":
		var filters map[string][]string
		_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
		list := []map[string]any{}
		for name, n := range d.networks {
			if label := filters["label"]; len(label) > 0 {
				k, v, _ := strings.Cut(label[0], "=")
				if labels, _ := n["Labels"].(map[string]string); labels[k] != v {
					continue
				}
			}
			list = append(list, map[string]any{"Id": name, "Name": name, "Labels": n["Labels"]})
		}
		json.NewEncoder(w).Encode(list)
	case len(parts) == 2 && parts[0] == "networks" && r.Method == "GET":
		n := d.networks[parts[1]]
		if n == nil {
			fail(404, "no such network")
			return
		}
		json.NewEncoder(w).Encode(n)
	case p == "/networks/create":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		d.networks[fmt.Sprint(in["Name"])] = in
		w.WriteHeader(201)
		fmt.Fprint(w, `{"Id":"n"}`)
	case len(parts) == 2 && parts[0] == "networks" && r.Method == "DELETE":
		delete(d.networks, parts[1])
		w.WriteHeader(204)
	case p == "/images/create":
		d.pulled = append(d.pulled, r.URL.Query().Get("fromImage"))
		fmt.Fprint(w, `{"status":"Downloaded"}`)
	default:
		fail(404, "unexpected "+r.Method+" "+p)
	}
}

func TestMoveWorkloads(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// The schema alone can take minutes on a busy machine.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	a, b := newDockerHost(), newDockerHost()
	compose := map[string]string{"com.docker.compose.project": "shop"}
	a.networks["shop_default"] = map[string]any{"Name": "shop_default", "Driver": "bridge", "Labels": compose}
	a.networks["proxy"] = map[string]any{"Name": "proxy", "Driver": "bridge", "Attachable": true, "Labels": map[string]string{}}
	a.networks["backend"] = map[string]any{"Name": "backend", "Driver": "bridge", "Labels": map[string]string{}}
	anon := strings.Repeat("e", 64)
	a.volumes["shop_data"] = &fakeVolume{Driver: "local", Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.volume": "data"}, Files: map[string]string{"index.html": "hello", "sub/page.html": "deep"}}
	a.volumes[anon] = &fakeVolume{Driver: "local", Files: map[string]string{"cache.bin": "cached"}}
	a.volumes["media"] = &fakeVolume{Driver: "local", Options: map[string]string{"type": "nfs", "o": "addr=10.0.0.9", "device": ":/media"}, Files: map[string]string{"big.mkv": "nas"}}
	a.volumes["api-data"] = &fakeVolume{Driver: "local", Labels: map[string]string{"team": "core"}, Files: map[string]string{"db.sqlite": "rows"}}
	a.binds["/srv/shop/uploads"] = map[string]string{"photo.jpg": "jpeg"}
	a.containers["web"] = &fakeBox{ID: strings.Repeat("1", 64), Name: "shop-web-1", Image: "nginx:1", Running: true, Restart: "unless-stopped", Ports: []string{"8080"},
		Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "web", "com.docker.compose.container-number": "1"}, Networks: []string{"shop_default", "proxy"},
		Mounts: []fakeMount{{Type: "volume", Name: "shop_data", Destination: "/usr/share/nginx/html"}, {Type: "volume", Name: anon, Destination: "/cache"}, {Type: "volume", Name: "media", Destination: "/media"},
			{Type: "bind", Source: "/srv/shop/uploads", Destination: "/uploads"}, {Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"}}}
	a.containers["api"] = &fakeBox{ID: strings.Repeat("2", 64), Name: "api", Image: "ghcr.io/team/api:1", Running: true, Restart: "always", Labels: map[string]string{}, Networks: []string{"backend"},
		Mounts: []fakeMount{{Type: "volume", Name: "api-data", Destination: "/data"}}, HostConfig: map[string]any{"NetworkMode": "backend", "Memory": 268435456,
			"Mounts": []any{map[string]any{"Type": "volume", "Name": "api-data", "Destination": "/data"}}}}
	b.containers["other"] = &fakeBox{ID: strings.Repeat("3", 64), Name: "other", Image: "x", Running: true, Ports: []string{"8080"}, Labels: map[string]string{}}

	engineA, engineB := httptest.NewTLSServer(a), httptest.NewTLSServer(b)
	defer engineA.Close()
	defer engineB.Close()
	tlsFor := func(s *httptest.Server) map[string]string {
		cert := s.TLS.Certificates[0]
		der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
		return map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}
	}

	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "moves_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Moves.Wait = 2 * time.Second
	// Compose on the destination, as docker compose up --no-start and start
	// would do it for the shop project.
	app.Moves.StackCompose = func(ctx context.Context, id, action string, out io.Writer) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch action {
		case "create":
			b.networks["shop_default"] = map[string]any{"Name": "shop_default", "Labels": compose}
			if b.networks["proxy"] == nil {
				return fmt.Errorf("network proxy declared as external could not be found")
			}
			if b.volumes["shop_data"] == nil {
				b.volumes["shop_data"] = &fakeVolume{Driver: "local", Labels: compose, Files: map[string]string{}}
			}
			newAnon := strings.Repeat("f", 64)
			b.volumes[newAnon] = &fakeVolume{Driver: "local", Files: map[string]string{}}
			b.containers["web"] = &fakeBox{ID: strings.Repeat("4", 64), Name: "shop-web-1", Image: "nginx:1", Ports: []string{"8080"}, Networks: []string{"shop_default", "proxy"},
				Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "web", "com.docker.compose.container-number": "1"},
				Mounts: []fakeMount{{Type: "volume", Name: "shop_data", Destination: "/usr/share/nginx/html"}, {Type: "volume", Name: newAnon, Destination: "/cache"}, {Type: "volume", Name: "media", Destination: "/media"},
					{Type: "bind", Source: "/srv/shop/uploads", Destination: "/uploads"}, {Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"}}}
		case "start":
			for _, c := range b.containers {
				if c.Labels["com.docker.compose.project"] == "shop" {
					c.Running = true
				}
			}
		}
		fmt.Fprintf(out, "compose %s\n", action)
		return nil
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 20 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, viewer := client(), client()
	call := func(c *http.Client, method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	wait := func(data []byte) (string, string) {
		t.Helper()
		var j struct{ ID, State, Output, Error string }
		json.Unmarshal(data, &j)
		// Allow for a slow runner under -race, as the import test does.
		for deadline := time.Now().Add(2 * time.Minute); j.State != "succeeded" && j.State != "failed" && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+j.ID, nil, 200), &j)
		}
		return j.State, j.Output + j.Error
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "move-admin", "password": "move-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "move-viewer", "password": "move-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "move-viewer", "password": "move-viewer-password"}, 200)
	var envA, envB struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "server-a", "endpoint": engineA.URL, "tags": []string{}, "tls": tlsFor(engineA)}, 200), &envA)
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "server-b", "endpoint": engineB.URL, "tags": []string{}, "tls": tlsFor(engineB)}, 200), &envB)
	stackID := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'shop',$3)`, stackID, envA.ID, vault.Seal("services: {}\n")); err != nil {
		t.Fatal(err)
	}
	var owner string
	db.QueryRow(ctx, `SELECT id FROM users WHERE username='move-admin'`).Scan(&owner)
	if _, err = db.Exec(ctx, `INSERT INTO image_update_policies(id,kind,environment_id,target,owner_id) VALUES($1,'stack',$2,$3,$4),($5,'container',$2,'api',$4)`, platform.ID(), envA.ID, stackID, owner, platform.ID()); err != nil {
		t.Fatal(err)
	}

	type plan struct {
		Name     string
		Deployed bool
		Volumes  []struct {
			Name   string
			Copy   bool
			Reason string
		}
		Binds []struct {
			Source string
			Copy   bool
		}
		Networks []struct{ Name, Action string }
		Ports    []string
		Warnings []string
		Blockers []string
	}
	stackMove := map[string]any{"kind": "stack", "id": stackID, "destination": envB.ID, "removeSource": true}
	call(viewer, "POST", "/api/moves/plan", stackMove, 403)
	call(admin, "POST", "/api/moves/plan", map[string]any{"kind": "stack", "id": stackID, "destination": envA.ID}, 400)
	var p plan
	json.Unmarshal(call(admin, "POST", "/api/moves/plan", stackMove, 200), &p)
	if !p.Deployed || len(p.Blockers) != 1 || !strings.Contains(p.Blockers[0], "Port 8080/tcp is already used by other") {
		t.Fatalf("plan with a port conflict %+v", p)
	}
	call(admin, "POST", "/api/moves", stackMove, 409)
	b.mu.Lock()
	delete(b.containers, "other")
	b.mu.Unlock()
	json.Unmarshal(call(admin, "POST", "/api/moves/plan", stackMove, 200), &p)
	copies := map[string]bool{}
	for _, v := range p.Volumes {
		copies[v.Name] = v.Copy
	}
	for _, bd := range p.Binds {
		copies[bd.Source] = bd.Copy
	}
	actions := map[string]string{}
	for _, n := range p.Networks {
		actions[n.Name] = n.Action
	}
	if len(p.Blockers) != 0 || !copies["shop_data"] || !copies[anon] || copies["media"] || !copies["/srv/shop/uploads"] || copies["/var/run/docker.sock"] ||
		actions["shop_default"] != "compose" || actions["proxy"] != "create" || strings.Join(p.Ports, ",") != "8080/tcp" {
		t.Fatalf("plan %+v", p)
	}
	state, output := wait(call(admin, "POST", "/api/moves", stackMove, 202))
	if state != "succeeded" {
		t.Fatalf("stack move %s:\n%s", state, output)
	}
	for _, want := range []string{"Note: Volume media is not copied: shared nfs storage", "Creating network proxy on server-b", "compose create", "Copying volume shop_data", "Copying /srv/shop/uploads", "Copying anonymous volume at /cache", "compose start", "Everything runs on server-b", "Removed the containers from server-a", "Its volumes on server-a are kept"} {
		if !strings.Contains(output, want) {
			t.Errorf("output lacks %q:\n%s", want, output)
		}
	}
	b.mu.Lock()
	if fmt.Sprint(b.volumes["shop_data"].Files) != "map[index.html:hello sub/page.html:deep]" || fmt.Sprint(b.binds["/srv/shop/uploads"]) != "map[photo.jpg:jpeg]" ||
		b.volumes[strings.Repeat("f", 64)].Files["cache.bin"] != "cached" || len(b.volumes["media"].Files) != 0 || b.binds["/var/run/docker.sock"] != nil && len(b.binds["/var/run/docker.sock"]) != 0 ||
		!b.containers["web"].Running || b.networks["proxy"]["Attachable"] != true || b.uidgid != 3 {
		t.Errorf("destination volumes %v binds %v uidgid %d", b.volumes, b.binds, b.uidgid)
	}
	b.mu.Unlock()
	a.mu.Lock()
	if a.containers["web"] != nil || a.volumes["shop_data"] == nil {
		t.Error("source containers should be removed and volumes kept")
	}
	a.mu.Unlock()
	var env string
	db.QueryRow(ctx, `SELECT environment_id::text FROM stacks WHERE id=$1`, stackID).Scan(&env)
	var policy string
	db.QueryRow(ctx, `SELECT environment_id::text FROM image_update_policies WHERE kind='stack'`).Scan(&policy)
	if env != envB.ID || policy != envB.ID {
		t.Fatalf("stack record on %s, policy on %s", env, policy)
	}

	// A standalone container moves with its configuration; the source is kept stopped.
	containerMove := map[string]any{"kind": "container", "environmentId": envA.ID, "container": "api", "destination": envB.ID, "removeSource": false}
	json.Unmarshal(call(admin, "POST", "/api/moves/plan", containerMove, 200), &p)
	if len(p.Blockers) != 0 || len(p.Networks) != 1 || p.Networks[0].Name != "backend" || p.Networks[0].Action != "create" {
		t.Fatalf("container plan %+v", p)
	}
	state, output = wait(call(admin, "POST", "/api/moves", containerMove, 202))
	if state != "succeeded" {
		t.Fatalf("container move %s:\n%s", state, output)
	}
	b.mu.Lock()
	var moved *fakeBox
	for _, c := range b.containers {
		if c.Name == "api" {
			moved = c
		}
	}
	if moved == nil || !moved.Running || moved.HostConfig["Memory"] != float64(268435456) || b.volumes["api-data"].Files["db.sqlite"] != "rows" || b.volumes["api-data"].Labels["team"] != "core" ||
		b.networks["backend"] == nil || strings.Join(b.pulled, ",") != "ghcr.io/team/api:1" {
		t.Errorf("moved container %+v volumes %v pulled %v", moved, b.volumes, b.pulled)
	}
	b.mu.Unlock()
	a.mu.Lock()
	if a.containers["api"] == nil || a.containers["api"].Running || a.containers["api"].Restart != "no" {
		t.Errorf("source container should stay stopped without restarts: %+v", a.containers["api"])
	}
	a.mu.Unlock()
	db.QueryRow(ctx, `SELECT environment_id::text FROM image_update_policies WHERE kind='container'`).Scan(&policy)
	if policy != envB.ID {
		t.Errorf("container policy on %s", policy)
	}

	// A failure rolls everything back.
	a.mu.Lock()
	a.volumes["broken-data"] = &fakeVolume{Driver: "local", Files: map[string]string{"x": "y"}}
	a.containers["broken"] = &fakeBox{ID: strings.Repeat("5", 64), Name: "broken", Image: "busybox", Running: true, Labels: map[string]string{}, Mounts: []fakeMount{{Type: "volume", Name: "broken-data", Destination: "/x"}},
		HostConfig: map[string]any{"Mounts": []any{map[string]any{"Type": "volume", "Name": "broken-data", "Destination": "/x"}}}}
	a.mu.Unlock()
	state, output = wait(call(admin, "POST", "/api/moves", map[string]any{"kind": "container", "environmentId": envA.ID, "container": "broken", "destination": envB.ID, "removeSource": true}, 202))
	if state != "failed" || !strings.Contains(output, "port is already allocated") || !strings.Contains(output, "Rolled back") {
		t.Fatalf("failed move %s:\n%s", state, output)
	}
	b.mu.Lock()
	for _, c := range b.containers {
		if c.Name == "broken" {
			t.Error("the destination container was not removed")
		}
	}
	if b.volumes["broken-data"] != nil {
		t.Error("the destination volume was not removed")
	}
	b.mu.Unlock()
	a.mu.Lock()
	if !a.containers["broken"].Running {
		t.Error("the source was not restarted")
	}
	a.mu.Unlock()
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='workload.move'`).Scan(&audits)
	if audits != 3 {
		t.Errorf("audits %d", audits)
	}
}
