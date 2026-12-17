package server

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// fakeScanner stands in for Trivy: SBOMs list packages, and advisories come
// from a table the test changes, as a database refresh would.
type fakeScanner struct {
	mu         sync.Mutex
	advisories map[string][]vulnscan.Finding
	coverage   string
	updated    time.Time
	refreshed  int
	imported   int
	repository string
}

func (f *fakeScanner) Version(context.Context) (string, *vulnscan.DB, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	updated := f.updated
	return "0.0-test", &vulnscan.DB{Version: "2", UpdatedAt: &updated, Source: "test"}, nil
}

func (f *fakeScanner) Refresh(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed++
	f.updated = time.Now()
	return nil
}

func (f *fakeScanner) ImportDB(r io.Reader) error {
	b, _ := io.ReadAll(r)
	if string(b) != "offline-database" {
		return errors.New("The upload is not a Trivy database archive")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imported++
	f.updated = time.Now()
	return nil
}

type fakeComponent struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func writeSBOM(out string, components []fakeComponent) error {
	b, _ := json.Marshal(map[string]any{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": components})
	return os.WriteFile(out, b, 0600)
}

// ImageSBOM reads the "packages" file of the exported image.
func (f *fakeScanner) ImageSBOM(_ context.Context, archive, out string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	tr := tar.NewReader(file)
	for {
		h, err := tr.Next()
		if err != nil {
			return errors.New("no packages in the image archive")
		}
		if h.Name == "packages" {
			components := []fakeComponent{}
			s := bufio.NewScanner(tr)
			for s.Scan() {
				name, version, _ := strings.Cut(s.Text(), "@")
				components = append(components, fakeComponent{name, version})
			}
			return writeSBOM(out, components)
		}
	}
}

// RootfsSBOM reads a dpkg status file.
func (f *fakeScanner) RootfsSBOM(_ context.Context, dir, out string) error {
	b, err := os.ReadFile(filepath.Join(dir, "var", "lib", "dpkg", "status"))
	if err != nil {
		return err
	}
	components := []fakeComponent{}
	for _, block := range strings.Split(string(b), "\n\n") {
		name := regexp.MustCompile(`(?m)^Package: (.+)$`).FindStringSubmatch(block)
		version := regexp.MustCompile(`(?m)^Version: (.+)$`).FindStringSubmatch(block)
		if name != nil && version != nil {
			components = append(components, fakeComponent{name[1], version[1]})
		}
	}
	return writeSBOM(out, components)
}

func (f *fakeScanner) SPDX(context.Context, string) ([]byte, error) {
	return []byte(`{"spdxVersion":"SPDX-2.3","packages":[]}`), nil
}

func (f *fakeScanner) Scan(_ context.Context, sbom string) (vulnscan.Report, error) {
	b, err := os.ReadFile(sbom)
	if err != nil {
		return vulnscan.Report{}, err
	}
	var doc struct {
		Components []fakeComponent `json:"components"`
		Packages   []struct {
			Name        string `json:"name"`
			VersionInfo string `json:"versionInfo"`
		} `json:"packages"`
	}
	json.Unmarshal(b, &doc)
	for _, p := range doc.Packages {
		doc.Components = append(doc.Components, fakeComponent{p.Name, p.VersionInfo})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	updated := f.updated
	r := vulnscan.Report{Scanner: "trivy", Version: "0.0-test", Adapter: vulnscan.TrivyAdapter, DB: vulnscan.DB{Version: "2", UpdatedAt: &updated, Source: "test"},
		OS: "debian 12", Coverage: f.coverage, Notes: []string{}, Packages: len(doc.Components), Ecosystems: []string{"debian"}, Findings: []vulnscan.Finding{}}
	if r.Coverage == "" {
		r.Coverage = "supported"
	}
	if r.Coverage == "unsupported" {
		r.Notes = append(r.Notes, "Trivy has no advisories for this system")
		return r, nil
	}
	for _, c := range doc.Components {
		for _, a := range f.advisories[c.Name] {
			// The fixed version itself is not affected.
			if a.Fixed != "" && c.Version == a.Fixed {
				continue
			}
			a.Package, a.Installed = c.Name, c.Version
			r.Findings = append(r.Findings, a)
		}
	}
	r.Findings = vulnscan.Normalize(r.Findings)
	return r, nil
}

// counts reads what the scanner was asked to do.
func (f *fakeScanner) counts() (refreshed, imported int, repository string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshed, f.imported, f.repository
}

func (f *fakeScanner) SetRepository(repository string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repository = repository
}

// fakeImages is a Docker engine with containers, images and image exports.
type fakeImages struct {
	mu         sync.Mutex
	containers []map[string]any
	images     map[string][]string // ID → packages
	names      map[string]string   // ID → tag, when not derived from the ID
	tags       map[string]string   // reference → ID, from image tag requests and pulls
	pulls      map[string]string   // reference → the ID a pull gets; others fail
	exports    map[string]int
	removed    []string
}

func (d *fakeImages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := regexp.MustCompile(`^/v1\.\d+`).ReplaceAllString(r.URL.Path, "")
	switch {
	case p == "/version":
		json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.47", "Version": "28.0.0"})
	case p == "/containers/json":
		json.NewEncoder(w).Encode(d.containers)
	case strings.HasPrefix(p, "/containers/") && strings.HasSuffix(p, "/json"):
		name := strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/json")
		for _, c := range d.containers {
			if !slices.Contains(c["Names"].([]string), "/"+name) && c["Id"] != name {
				continue
			}
			labels, _ := c["Labels"].(map[string]string)
			state := map[string]any{"Running": c["State"] == nil || c["State"] == "running"}
			if h, ok := c["Health"].(string); ok {
				state["Health"] = map[string]string{"Status": h}
			}
			json.NewEncoder(w).Encode(map[string]any{"Id": c["Id"], "Name": c["Names"].([]string)[0], "Image": c["ImageID"], "Config": map[string]any{"Image": c["Image"], "Labels": labels}, "State": state})
			return
		}
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"message": "No such container"})
	case strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/tag") && r.Method == "POST":
		if d.tags == nil {
			d.tags = map[string]string{}
		}
		d.tags[r.URL.Query().Get("repo")+":"+r.URL.Query().Get("tag")] = strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/tag")
		w.WriteHeader(201)
	case p == "/images/create" && r.Method == "POST" && d.pulls[r.URL.Query().Get("fromImage")] != "":
		ref := r.URL.Query().Get("fromImage")
		if d.tags == nil {
			d.tags = map[string]string{}
		}
		d.tags[ref] = d.pulls[ref]
		json.NewEncoder(w).Encode(map[string]string{"status": "Status: Image is up to date for " + ref})
	case p == "/images/json":
		list := []map[string]any{}
		for id := range d.images {
			list = append(list, map[string]any{"Id": id, "RepoTags": []string{"tag-" + id[7:15] + ":1"}})
		}
		json.NewEncoder(w).Encode(list)
	case strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/json"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json")
		// Docker also finds images by tag: the image last pulled or tagged as
		// it, or else the one named so.
		if pulled := d.tags[id]; pulled != "" && d.images[pulled] != nil {
			id = pulled
		}
		for known := range d.images {
			if d.images[id] != nil {
				break
			}
			tag := "ghcr.io/team/" + known[7:15] + ":1"
			if d.names[known] != "" {
				tag = d.names[known]
			}
			if tag == id {
				id = known
			}
		}
		if d.images[id] == nil && d.images[d.tags[id]] != nil {
			id = d.tags[id]
		}
		if d.images[id] == nil {
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(map[string]string{"message": "No such image"})
			return
		}
		tag := "ghcr.io/team/" + id[7:15] + ":1"
		if d.names[id] != "" {
			tag = d.names[id]
		}
		json.NewEncoder(w).Encode(map[string]any{"Id": id, "RepoTags": []string{tag}, "RepoDigests": []string{tag[:strings.LastIndex(tag, ":")] + "@sha256:" + strings.Repeat("d", 64)}, "Os": "linux", "Architecture": "amd64"})
	case strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/get"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/get")
		d.exports[id]++
		content := strings.Join(d.images[id], "\n") + "\n"
		tw := tar.NewWriter(w)
		tw.WriteHeader(&tar.Header{Name: "packages", Mode: 0644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		tw.Write([]byte(content))
		tw.Close()
	case strings.HasPrefix(p, "/images/") && r.Method == "DELETE":
		id := strings.TrimPrefix(p, "/images/")
		delete(d.images, id)
		d.removed = append(d.removed, id)
		json.NewEncoder(w).Encode([]map[string]string{{"Deleted": id}})
	default:
		w.WriteHeader(404)
	}
}

// TestVulnerabilities scans a TLS Docker engine and an agent-managed server
// (whose package databases come from a real agent with -host-root) with a
// scanner whose advisories change between scans. It covers SBOMs made once
// per image ID, resources, alias merging, uncertainty, a refresh that
// detects, changes and resolves findings, reopening, unsupported scans that
// resolve nothing, stale databases, disputes, SBOM import and download, the
// offline database upload, settings, the watcher and access.
func TestVulnerabilities(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	web := &fakeImages{exports: map[string]int{}, images: map[string][]string{
		"sha256:" + strings.Repeat("a", 64): {"openssl@3.0.9-1", "bash@5.2"},
		"sha256:" + strings.Repeat("b", 64): {"busybox@1.36.0"},
	}}
	web.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/shop-web-1"}, "Image": "ghcr.io/team/web:1", "ImageID": "sha256:" + strings.Repeat("a", 64)},
		{"Id": strings.Repeat("2", 64), "Names": []string{"/shop-web-2"}, "Image": "ghcr.io/team/web:1", "ImageID": "sha256:" + strings.Repeat("a", 64)},
		{"Id": strings.Repeat("3", 64), "Names": []string{"/proxy"}, "Image": "busybox:1", "ImageID": "sha256:" + strings.Repeat("b", 64)},
	}
	engine := httptest.NewTLSServer(web)
	defer engine.Close()
	// The agent's own Docker socket has no containers.
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	empty := &http.Server{Handler: &fakeImages{exports: map[string]int{}, images: map[string][]string{}, containers: []map[string]any{}}}
	go empty.Serve(listener)
	defer empty.Close()
	hostRoot := filepath.Join(dir, "host")
	os.MkdirAll(filepath.Join(hostRoot, "etc"), 0700)
	os.MkdirAll(filepath.Join(hostRoot, "var", "lib", "dpkg"), 0700)
	os.WriteFile(filepath.Join(hostRoot, "etc", "os-release"), []byte("ID=debian\nVERSION_ID=12\n"), 0600)
	os.WriteFile(filepath.Join(hostRoot, "var", "lib", "dpkg", "status"), []byte("Package: libssl3\nVersion: 3.0.9-1\n\nPackage: bash\nVersion: 5.2\n\n"), 0600)

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "vulns_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	advisory := func(id, fixed, status, severity string, aliases ...string) vulnscan.Finding {
		return vulnscan.Finding{Advisory: id, Aliases: aliases, Fixed: fixed, Status: status, Severity: severity, Score: 7.5, Title: id + " title", Source: "Debian Security Tracker", Ecosystem: "debian"}
	}
	scanner := &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		// The same advisory under its CVE and a GitHub alias.
		"openssl": {advisory("CVE-2023-5363", "3.0.11-1~deb12u2", "fixed", "HIGH", "DSA-5532-1"), advisory("GHSA-2234-5678-9cfg", "", "fixed", "MEDIUM", "CVE-2023-5363")},
		"libssl3": {advisory("CVE-2023-5363", "3.0.11-1~deb12u2", "fixed", "HIGH")},
		"bash":    {advisory("TEMP-0841856-B18BAF", "", "affected", "LOW")},
		"busybox": {advisory("CVE-2022-48174", "1.36.1-r1", "fixed", "CRITICAL")},
	}}
	app.Vulns.Scanner = scanner
	app.Vulns.Dir = filepath.Join(dir, "work")
	srv := httptest.NewTLSServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		c := *srv.Client()
		c.Jar = jar
		return &c
	}
	admin, viewer := client(), client()
	send := func(c *http.Client, method, path, contentType string, body io.Reader, want int) []byte {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, body)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", contentType)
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
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		return send(c, method, path, "application/json", reader, want)
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := id(b)
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	expect := func(state, output, want string, wants ...string) {
		t.Helper()
		if state != want {
			t.Fatalf("state %s, want %s:\n%s", state, want, output)
		}
		for _, w := range wants {
			if !strings.Contains(output, w) {
				t.Fatalf("output lacks %q:\n%s", w, output)
			}
		}
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "vuln-admin", "password": "vuln-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "vuln-viewer", "password": "vuln-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "vuln-viewer", "password": "vuln-viewer-password"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	shop := id(call(admin, "POST", "/api/environments", map[string]any{"name": "shop", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))

	// An agent with host access.
	var key struct{ Key string }
	json.Unmarshal(call(admin, "POST", "/api/agent-keys", map[string]any{"name": "hosts", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "db-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"), Socket: socket, CAFile: filepath.Join(dir, "ca.pem"), HostRoot: hostRoot})
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var server string
	for deadline := time.Now().Add(15 * time.Second); server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(call(admin, "GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			server = servers[0].ID
		}
	}
	if server == "" {
		t.Fatal("agent did not enroll")
	}

	type findingView struct {
		ID, Advisory, Package, Installed, Fixed, Severity, Uncertain string
		Aliases, Scanners                                            []string
		Disputed                                                     bool
		ResolvedAt                                                   *time.Time
		Artifact                                                     struct{ ID, Kind, Name, Platform string }
		Resources                                                    []struct{ Environment, Kind, Name, Reference string }
	}
	list := func(c *http.Client, query string) ([]findingView, int) {
		t.Helper()
		var page struct {
			Items []findingView
			Total int
		}
		json.Unmarshal(call(c, "GET", "/api/vulnerabilities/findings"+query, nil, 200), &page)
		return page.Items, page.Total
	}
	find := func(items []findingView, advisory, artifact string) findingView {
		t.Helper()
		for _, f := range items {
			if f.Advisory == advisory && strings.Contains(f.Artifact.Name, artifact) {
				return f
			}
		}
		t.Fatalf("%s in %s not found in %+v", advisory, artifact, items)
		return findingView{}
	}
	type overview struct {
		Settings struct {
			AutoScan, AutoRefresh bool
			Scope                 string
			MaxAgeHours, Version  int
		}
		Database struct {
			Installed, Stale bool
			Version, Origin  string
		}
		Open      map[string]int
		Uncertain int
		Disputed  int
		Artifacts []struct {
			ID, Kind, Name, Platform, Coverage, Identity string
			Digests                                      []string
			Components                                   int
			Open                                         map[string]int
			LastScan                                     *struct{ Status string }
			Resources                                    []struct{ Kind, Name string }
		}
	}
	read := func() overview {
		var o overview
		json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities", nil, 200), &o)
		return o
	}
	if o := read(); !o.Database.Installed || o.Database.Version != "0.0-test" || len(o.Artifacts) != 0 || !o.Settings.AutoScan || o.Settings.Scope != "containers" {
		t.Fatalf("overview %+v", o)
	}

	// Scan the engine: one SBOM per image ID, used by its containers.
	call(viewer, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 403)
	state, output := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	expect(state, output, "succeeded", "Making an SBOM of ghcr.io/team/aaaaaaaa:1", "2 images (2 new SBOMs)")
	o := read()
	if len(o.Artifacts) != 2 || o.Open["CRITICAL"] != 1 || o.Open["HIGH"] != 1 || o.Open["LOW"] != 1 || o.Uncertain != 1 {
		t.Fatalf("after scan %+v", o)
	}
	web.mu.Lock()
	if web.exports["sha256:"+strings.Repeat("a", 64)] != 1 {
		t.Fatalf("exports %v", web.exports)
	}
	web.mu.Unlock()
	items, total := list(viewer, "")
	if total != 3 || items[0].Severity != "CRITICAL" {
		t.Fatalf("findings %d %+v", total, items)
	}
	cve := find(items, "CVE-2023-5363", "aaaaaaaa")
	if !slices.Equal(cve.Aliases, []string{"DSA-5532-1", "GHSA-2234-5678-9cfg"}) || cve.Fixed != "3.0.11-1~deb12u2" || cve.Artifact.Platform != "linux/amd64" || len(cve.Resources) != 2 || cve.Resources[0].Name != "shop-web-1" || cve.Resources[0].Environment != "shop" {
		t.Fatalf("CVE-2023-5363 %+v", cve)
	}
	if temp := find(items, "TEMP-0841856-B18BAF", "aaaaaaaa"); !strings.Contains(temp.Uncertain, "Provisional identifier") {
		t.Fatalf("TEMP %+v", temp)
	}
	// Scanning again exports nothing new.
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	expect(state, output, "succeeded", "2 images (0 new SBOMs)", "ghcr.io/team/aaaaaaaa:1: 2 findings (0 new, 0 resolved)")

	// The agent server: its packages, from -host-root.
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server, "host": true}, 202))
	expect(state, output, "succeeded", "Reading the packages installed on db-01", "0 images")
	if items, _ = list(viewer, "?environment="+server); len(items) != 2 || find(items, "CVE-2023-5363", "db-01").Artifact.Kind != "host" {
		t.Fatalf("host findings %+v", items)
	}
	// Host scans need the agent.
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop, "host": true}, 202))
	expect(state, output, "failed", "need the WeManageIt agent with -host-root")

	// A refresh brings new advisory data: one finding changes, one is no
	// longer reported, one is new; SBOMs are matched without the servers.
	scanner.mu.Lock()
	scanner.advisories["busybox"] = nil
	scanner.advisories["openssl"] = []vulnscan.Finding{advisory("CVE-2023-5363", "3.0.11-1~deb12u3", "fixed", "HIGH", "DSA-5532-1")}
	scanner.advisories["bash"] = append(scanner.advisories["bash"], advisory("CVE-2026-0001", "", "under_investigation", "UNKNOWN"))
	scanner.mu.Unlock()
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/refresh", nil, 202))
	expect(state, output, "succeeded", "Downloading the advisory database from Trivy's default", "Matching 3 SBOMs")
	if refreshed, _, _ := scanner.counts(); refreshed != 1 {
		t.Fatal("not refreshed")
	}
	type detail struct {
		Fixed, Uncertain string
		ResolvedAt       *time.Time
		Evidence         map[string]struct{ Version, Fixed, Status string }
		Events           []struct{ Kind, Detail, Actor string }
	}
	get := func(id string) detail {
		var d detail
		json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/findings/"+id, nil, 200), &d)
		return d
	}
	d := get(cve.ID)
	if d.Fixed != "3.0.11-1~deb12u3" || d.Evidence["trivy"].Version != "0.0-test" || len(d.Events) != 2 || d.Events[1].Kind != "changed" || !strings.Contains(d.Events[1].Detail, `fixed version "3.0.11-1~deb12u2" → "3.0.11-1~deb12u3"`) {
		t.Fatalf("changed finding %+v", d)
	}
	resolved, _ := list(viewer, "?state=resolved")
	busybox := find(resolved, "CVE-2022-48174", "bbbbbbbb")
	if d = get(busybox.ID); d.ResolvedAt == nil || d.Events[1].Kind != "resolved" || !strings.Contains(d.Events[1].Detail, "No longer reported by trivy 0.0-test") {
		t.Fatalf("resolved %+v", d)
	}
	uncertain, _ := list(viewer, "?state=uncertain")
	if f := find(uncertain, "CVE-2026-0001", "aaaaaaaa"); !strings.Contains(f.Uncertain, "has not decided") || !strings.Contains(f.Uncertain, "not been rated") {
		t.Fatalf("uncertain %+v", f)
	}
	// It comes back: reopened, keeping its first sighting.
	scanner.mu.Lock()
	scanner.advisories["busybox"] = []vulnscan.Finding{advisory("CVE-2022-48174", "1.36.1-r1", "fixed", "CRITICAL")}
	scanner.mu.Unlock()
	wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	if d = get(busybox.ID); d.ResolvedAt != nil || d.Events[len(d.Events)-1].Kind != "reopened" {
		t.Fatalf("reopened %+v", d)
	}

	// A scan that cannot read the packages resolves nothing.
	scanner.mu.Lock()
	scanner.coverage = "unsupported"
	scanner.mu.Unlock()
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	expect(state, output, "succeeded", "not checked: Trivy has no advisories for this system")
	if _, total = list(viewer, "?environment="+shop); total != 4 {
		t.Fatalf("unsupported scan resolved findings: %d", total)
	}
	scanner.mu.Lock()
	scanner.coverage = ""
	scanner.updated = time.Now().Add(-100 * time.Hour)
	scanner.mu.Unlock()
	// An old database marks results stale.
	wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	if o = read(); !o.Database.Stale || o.Artifacts[1].Kind != "image" || o.Artifacts[1].LastScan.Status != "stale" {
		t.Fatalf("stale %+v", o)
	}

	// Disputes keep the finding and its evidence, out of the open counts.
	call(viewer, "PUT", "/api/vulnerabilities/findings/"+cve.ID+"/dispute", map[string]any{"disputed": true, "note": "x"}, 403)
	call(admin, "PUT", "/api/vulnerabilities/findings/"+cve.ID+"/dispute", map[string]any{"disputed": true}, 400)
	before := read().Open["HIGH"]
	call(admin, "PUT", "/api/vulnerabilities/findings/"+cve.ID+"/dispute", map[string]any{"disputed": true, "note": "openssl is linked statically and not used"}, 200)
	if o = read(); o.Open["HIGH"] != before-1 || o.Disputed != 1 {
		t.Fatalf("disputed %+v", o)
	}
	if disputed, _ := list(viewer, "?state=disputed"); len(disputed) != 1 || !disputed[0].Disputed {
		t.Fatalf("disputed list %+v", disputed)
	}
	if d = get(cve.ID); d.Events[len(d.Events)-1].Kind != "disputed" || d.Events[len(d.Events)-1].Actor != "vuln-admin" || len(d.Evidence) != 1 {
		t.Fatalf("dispute events %+v", d)
	}
	call(admin, "PUT", "/api/vulnerabilities/findings/"+cve.ID+"/dispute", map[string]any{"disputed": false}, 200)

	// Filters.
	if items, _ = list(viewer, "?severity=critical"); len(items) != 1 || items[0].Advisory != "CVE-2022-48174" {
		t.Fatalf("severity filter %+v", items)
	}
	if items, _ = list(viewer, "?q=dsa-5532&fixable=true"); len(items) != 1 || items[0].Package != "openssl" {
		t.Fatalf("search %+v", items)
	}
	call(viewer, "GET", "/api/vulnerabilities/findings?state=nope", nil, 400)
	// Resource pages link to the findings in exactly their images.
	all, _ := list(viewer, "")
	images := map[string]int{}
	for _, f := range all {
		if f.Artifact.Kind == "image" {
			images[f.Artifact.Name]++
		}
	}
	for name, n := range images {
		in, _ := list(viewer, "?image="+url.QueryEscape(name)+"&image=no-such-image:1")
		if len(in) != n {
			t.Fatalf("image %s: %d findings, want %d", name, len(in), n)
		}
		for _, f := range in {
			if f.Artifact.Name != name {
				t.Fatalf("image filter leaked %+v", f)
			}
		}
	}
	if none, _ := list(viewer, "?image=no-such-image:1"); len(none) != 0 {
		t.Fatalf("unknown image %+v", none)
	}

	// Imported SBOMs, and downloads.
	call(admin, "POST", "/api/vulnerabilities/sboms", map[string]any{"name": "vendor appliance", "content": "{}"}, 400)
	sbom := `{"spdxVersion":"SPDX-2.3","packages":[{"name":"busybox","versionInfo":"1.35.0"}]}`
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/sboms", map[string]any{"name": "vendor appliance", "content": sbom}, 202))
	expect(state, output, "succeeded", "vendor appliance: 1 findings (1 new, 0 resolved)")
	o = read()
	i := slices.IndexFunc(o.Artifacts, func(a struct {
		ID, Kind, Name, Platform, Coverage, Identity string
		Digests                                      []string
		Components                                   int
		Open                                         map[string]int
		LastScan                                     *struct{ Status string }
		Resources                                    []struct{ Kind, Name string }
	}) bool {
		return a.Kind == "sbom"
	})
	if i < 0 || !strings.HasPrefix(o.Artifacts[i].Identity, "sha256:") || o.Artifacts[i].Components != 1 {
		t.Fatalf("imported %+v", o.Artifacts)
	}
	if b := send(viewer, "GET", "/api/vulnerabilities/artifacts/"+o.Artifacts[i].ID+"/sbom", "", nil, 200); string(b) != sbom {
		t.Fatalf("imported sbom %s", b)
	}
	image := cve.Artifact.ID
	if b := send(viewer, "GET", "/api/vulnerabilities/artifacts/"+image+"/sbom", "", nil, 200); !bytes.Contains(b, []byte(`"bomFormat":"CycloneDX"`)) {
		t.Fatalf("cyclonedx %s", b)
	}
	if b := send(viewer, "GET", "/api/vulnerabilities/artifacts/"+image+"/sbom?format=spdx", "", nil, 200); !bytes.Contains(b, []byte("SPDX-2.3")) {
		t.Fatalf("spdx %s", b)
	}
	// The software inventory indexes each SBOM a scan stores.
	var fleet struct {
		Items []struct {
			Name, Version string
			Servers       int
			Uses          []struct{ ServerID, Kind, Resource string }
		}
		Total, Servers int
	}
	json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/software?name=openssl&version=3.0", nil, 200), &fleet)
	if fleet.Total != 1 || fleet.Items[0].Version != "3.0.9-1" || fleet.Items[0].Servers != 1 || fleet.Items[0].Uses[0].ServerID != shop || fleet.Servers < 1 {
		t.Fatalf("software fleet %+v", fleet)
	}
	for _, q := range []string{"name=openssl&version=3.1", "name=openssl&version=%3E%3D3.0.10", "q=no-such-package"} {
		json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/software?"+q, nil, 200), &fleet)
		if fleet.Total != 0 {
			t.Fatalf("software %s %+v", q, fleet)
		}
	}
	json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/software?version=%3C3.0.10&name=openssl", nil, 200), &fleet)
	if fleet.Total != 1 {
		t.Fatalf("software below 3.0.10 %+v", fleet)
	}
	var inv struct {
		Name      string
		Artifacts []struct {
			ID, Kind   string
			Components int
		}
		Packages []struct{ Name, Version, ArtifactID string }
		Total    int
	}
	json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/software/servers/"+shop, nil, 200), &inv)
	if inv.Name != "shop" || len(inv.Artifacts) < 2 || inv.Total < 3 || len(inv.Packages) != inv.Total {
		t.Fatalf("server software %+v", inv)
	}
	json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/software/servers/"+shop+"?q=busy&limit=1", nil, 200), &inv)
	if inv.Total != 1 || inv.Packages[0].Name != "busybox" {
		t.Fatalf("server software filter %+v", inv)
	}
	call(viewer, "GET", "/api/vulnerabilities/software/servers/"+platform.ID(), nil, 404)
	if b := send(viewer, "GET", "/api/vulnerabilities/software/servers/"+shop+"/export", "", nil, 200); !bytes.Contains(b, []byte(`"specVersion": "1.6"`)) || !bytes.Contains(b, []byte(`"openssl"`)) {
		t.Fatalf("software cyclonedx %s", b)
	}
	if b := send(viewer, "GET", "/api/vulnerabilities/software/servers/"+shop+"/export?format=spdx", "", nil, 200); !bytes.Contains(b, []byte(`"SPDX-2.3"`)) || !bytes.Contains(b, []byte(`"CONTAINS"`)) {
		t.Fatalf("software spdx %s", b)
	}
	call(viewer, "GET", "/api/vulnerabilities/software/servers/"+shop+"/export?format=xml", nil, 400)
	var artifact struct {
		Digests []string
		Scans   []struct{ Status, ScannerVersion string }
	}
	json.Unmarshal(call(viewer, "GET", "/api/vulnerabilities/artifacts/"+image, nil, 200), &artifact)
	if len(artifact.Digests) != 1 || len(artifact.Scans) < 5 || artifact.Scans[0].Status != "stale" {
		t.Fatalf("artifact %+v", artifact)
	}

	// An offline database upload, then every SBOM is matched again.
	send(admin, "POST", "/api/vulnerabilities/database", "application/gzip", strings.NewReader("garbage"), 400)
	state, _ = wait(send(admin, "POST", "/api/vulnerabilities/database", "application/gzip", strings.NewReader("offline-database"), 202))
	if o = read(); state != "succeeded" || func() bool { _, imported, _ := scanner.counts(); return imported != 1 }() || !strings.HasPrefix(o.Database.Origin, "Uploaded by vuln-admin") || o.Database.Stale {
		t.Fatalf("import %s %+v", state, o.Database)
	}

	// Settings.
	call(admin, "PUT", "/api/vulnerabilities/settings", map[string]any{"autoScan": true, "scope": "everything", "maxAgeHours": 24, "version": o.Settings.Version}, 400)
	call(viewer, "PUT", "/api/vulnerabilities/settings", map[string]any{"autoScan": true, "scope": "images", "maxAgeHours": 24, "version": o.Settings.Version}, 403)
	call(admin, "PUT", "/api/vulnerabilities/settings", map[string]any{"autoScan": true, "scope": "containers", "maxAgeHours": 24, "autoRefresh": false, "dbRepository": "registry.example.org/mirror/trivy-db:2", "version": o.Settings.Version}, 200)
	if _, _, repository := scanner.counts(); repository != "registry.example.org/mirror/trivy-db:2" {
		t.Fatalf("repository %q", repository)
	}

	// The watcher scans a server whose images changed.
	web.mu.Lock()
	web.images["sha256:"+strings.Repeat("c", 64)] = []string{"busybox@1.36.0"}
	web.containers = append(web.containers, map[string]any{"Id": strings.Repeat("4", 64), "Names": []string{"/worker"}, "Image": "worker:1", "ImageID": "sha256:" + strings.Repeat("c", 64)})
	web.mu.Unlock()
	if err = app.Vulns.Check(ctx); err != nil {
		t.Fatal(err)
	}
	var jobs struct {
		Items []struct{ ID, Kind, Label, State string }
	}
	json.Unmarshal(call(admin, "GET", "/api/jobs", nil, 200), &jobs)
	if len(jobs.Items) == 0 || jobs.Items[0].Kind != "vulnerability.scan" || jobs.Items[0].Label != "Scan shop for vulnerabilities" {
		t.Fatalf("watcher jobs %+v", jobs)
	}
	b, _ := json.Marshal(map[string]string{"id": jobs.Items[0].ID})
	state, output = wait(b)
	expect(state, output, "succeeded", "3 images (1 new SBOMs)")
	// Nothing changed since: no new scan.
	if err = app.Vulns.Check(ctx); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(call(admin, "GET", "/api/jobs", nil, 200), &jobs)
	if jobs.Items[0].ID != id(b) {
		t.Fatalf("unchanged server scanned again: %+v", jobs.Items[0])
	}

	// Procedures can scan servers.
	call(admin, "POST", "/api/procedures", map[string]any{"name": "Nightly scan", "description": "", "stages": []map[string]any{{"name": "Scan", "steps": []map[string]any{{"action": "vulnerability.scan", "targets": []string{shop}, "tags": []string{}}}}}}, 200)

	// Deleting an SBOM deletes its findings.
	call(viewer, "DELETE", "/api/vulnerabilities/artifacts/"+image, nil, 403)
	call(admin, "DELETE", "/api/vulnerabilities/artifacts/"+image, nil, 200)
	call(viewer, "GET", "/api/vulnerabilities/findings/"+cve.ID, nil, 404)
}
