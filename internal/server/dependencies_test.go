package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/cli"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3/s3test"
)

// localEngine is a Docker engine that runs containers as local processes:
// each container gets a directory for its filesystem, volumes are
// directories, and /work, /deps and /cache in paths, variables and files
// point there. Shell scripts run with WMI_TEST_BASH and python with
// WMI_TEST_PIP, so resolving, installing and running use the real tools.
type localEngine struct {
	mu         sync.Mutex
	sh, python string
	root       string
	volumes    map[string]string
	containers map[string]*localContainer
	next       int
	events     []string
}

type localContainer struct {
	config map[string]any
	root   string
	mounts map[string]string
	exit   int
}

func (c *localContainer) host(p string) string {
	for target, dir := range c.mounts {
		if p == target || strings.HasPrefix(p, target+"/") {
			return filepath.ToSlash(dir) + p[len(target):]
		}
	}
	return filepath.ToSlash(c.root) + p
}

func (c *localContainer) rewrite(s string) string {
	for _, prefix := range []string{"/work", "/deps", "/cache", "/tmp"} {
		s = strings.ReplaceAll(s, "="+prefix, "="+c.host(prefix))
		s = strings.ReplaceAll(s, `"`+prefix+`/`, `"`+c.host(prefix)+`/`)
	}
	return s
}

func (e *localEngine) event(s string) {
	e.events = append(e.events, s)
}

func (e *localEngine) took(prefix string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, ev := range e.events {
		if strings.HasPrefix(ev, prefix) {
			n++
		}
	}
	return n
}

func (e *localEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/v1.47")
	e.mu.Lock()
	defer e.mu.Unlock()
	id := strings.Split(strings.TrimPrefix(p, "/containers/"), "/")[0]
	c := e.containers[id]
	switch {
	case p == "/version":
		json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.47"})
	case r.Method == "GET" && strings.HasPrefix(p, "/images/"):
		w.Write([]byte(`{}`))
	case strings.HasPrefix(p, "/volumes/"):
		name := strings.TrimPrefix(p, "/volumes/")
		switch {
		case name == "create":
			var v struct{ Name string }
			json.NewDecoder(r.Body).Decode(&v)
			dir := filepath.Join(e.root, "volumes", v.Name)
			os.MkdirAll(dir, 0o755)
			e.volumes[v.Name] = dir
			e.event("volume create " + v.Name)
			json.NewEncoder(w).Encode(map[string]string{"Name": v.Name})
		case e.volumes[name] == "":
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"no such volume"}`))
		case r.Method == "DELETE":
			os.RemoveAll(e.volumes[name])
			delete(e.volumes, name)
			e.event("volume delete " + name)
			w.WriteHeader(204)
		default:
			json.NewEncoder(w).Encode(map[string]string{"Name": name})
		}
	case p == "/containers/create":
		var config map[string]any
		json.NewDecoder(r.Body).Decode(&config)
		e.next++
		id := fmt.Sprintf("c%d", e.next)
		lc := &localContainer{config: config, root: filepath.Join(e.root, "containers", id), mounts: map[string]string{}}
		os.MkdirAll(filepath.Join(lc.root, "work"), 0o755)
		os.MkdirAll(filepath.Join(lc.root, "tmp"), 0o755)
		host, _ := config["HostConfig"].(map[string]any)
		mounts, _ := host["Mounts"].([]any)
		for _, m := range mounts {
			m := m.(map[string]any)
			name := m["Source"].(string)
			if e.volumes[name] == "" {
				// Docker creates named volumes on first use.
				e.volumes[name] = filepath.Join(e.root, "volumes", name)
				os.MkdirAll(e.volumes[name], 0o755)
			}
			lc.mounts[m["Target"].(string)] = e.volumes[name]
		}
		e.containers[id] = lc
		labels, _ := config["Labels"].(map[string]any)
		kind := "run"
		if v, ok := labels["wemanageit.deps"].(string); ok {
			kind = v
		}
		e.event("create " + kind)
		json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case c == nil:
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"message":"no container %s"}`, id)
	case strings.HasSuffix(p, "/archive") && r.Method == "PUT":
		tr := tar.NewReader(r.Body)
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			target := c.host("/" + strings.TrimSuffix(h.Name, "/"))
			switch h.Typeflag {
			case tar.TypeDir:
				os.MkdirAll(target, 0o755)
			case tar.TypeSymlink:
				os.MkdirAll(c.host(h.Linkname), 0o755)
				os.MkdirAll(filepath.Dir(target), 0o755)
				if runtime.GOOS == "windows" {
					exec.Command("cmd", "/c", "mklink", "/J", filepath.FromSlash(target), filepath.FromSlash(c.host(h.Linkname))).Run()
				} else {
					os.Symlink(c.host(h.Linkname), target)
				}
			default:
				body, _ := io.ReadAll(tr)
				if strings.HasPrefix(h.Name, "work/") {
					body = []byte(c.rewrite(string(body)))
				}
				os.MkdirAll(filepath.Dir(target), 0o755)
				os.WriteFile(target, body, 0o755)
			}
		}
		if strings.HasPrefix(fmt.Sprint(c.config["Labels"]), "map[wemanageit.deps:restore]") {
			e.event("restore")
		}
	case strings.HasSuffix(p, "/start"):
		w.WriteHeader(204)
	case strings.HasSuffix(p, "/logs"):
		var argv []string
		for _, part := range []string{"Entrypoint", "Cmd"} {
			list, _ := c.config[part].([]any)
			for _, a := range list {
				argv = append(argv, a.(string))
			}
		}
		env := []string{"PATH=" + filepath.Dir(e.python) + string(os.PathListSeparator) + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.Getenv("TEMP"), "TMP=" + os.Getenv("TMP"), "LOCALAPPDATA=" + os.Getenv("LOCALAPPDATA"), "USERPROFILE=" + os.Getenv("USERPROFILE")}
		list, _ := c.config["Env"].([]any)
		for _, v := range list {
			env = append(env, c.rewrite("=" + v.(string))[1:])
		}
		for i, a := range argv {
			argv[i] = c.rewrite(a)
			if strings.HasPrefix(a, "/") {
				argv[i] = c.host(a)
			}
		}
		switch argv[0] {
		case "sh":
			argv[0] = e.sh
		case "python":
			argv[0] = e.python
		}
		e.event("exec " + strings.Join(argv[:min(len(argv), 2)], " "))
		e.mu.Unlock()
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = env
		cmd.Dir = c.host("/work")
		out, err := cmd.CombinedOutput()
		e.mu.Lock()
		c.exit = 0
		if err != nil {
			c.exit = 1
			if x, ok := err.(*exec.ExitError); ok {
				c.exit = x.ExitCode()
			}
		}
		w.WriteHeader(200)
		w.Write(frame(1, string(out)))
	case strings.HasSuffix(p, "/wait"):
		json.NewEncoder(w).Encode(map[string]int{"StatusCode": c.exit})
	case strings.HasSuffix(p, "/archive") && r.Method == "GET":
		want := r.URL.Query().Get("path")
		src := c.host(want)
		info, err := os.Stat(src)
		if err != nil {
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"Could not find the file"}`))
			return
		}
		if want == "/deps" {
			e.event("archive deps")
		}
		tw := tar.NewWriter(w)
		base := path.Base(want)
		if !info.IsDir() {
			body, _ := os.ReadFile(src)
			tw.WriteHeader(&tar.Header{Name: base, Mode: 0o644, Size: int64(len(body))})
			tw.Write(body)
		} else {
			filepath.Walk(src, func(file string, fi os.FileInfo, err error) error {
				if err != nil {
					return nil
				}
				rel, _ := filepath.Rel(src, file)
				name := path.Join(base, filepath.ToSlash(rel))
				if fi.IsDir() {
					tw.WriteHeader(&tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o755})
					return nil
				}
				body, _ := os.ReadFile(file)
				tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))})
				tw.Write(body)
				return nil
			})
		}
		tw.Close()
	case r.Method == "DELETE":
		delete(e.containers, id)
		os.RemoveAll(c.root)
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"message":"unexpected %s %s"}`, r.Method, p)
	}
}

// wheel builds a pure-Python wheel.
func wheel(name, version string, files map[string]string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	info := strings.ReplaceAll(name, "-", "_") + "-" + version + ".dist-info/"
	files[info+"METADATA"] = "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n"
	files[info+"WHEEL"] = "Wheel-Version: 1.0\nGenerator: wmi-test\nRoot-Is-Purelib: true\nTag: py3-none-any\n"
	var record strings.Builder
	for n, body := range files {
		sum := sha256.Sum256([]byte(body))
		fmt.Fprintf(&record, "%s,sha256=%s,%d\n", n, base64.RawURLEncoding.EncodeToString(sum[:]), len(body))
		f, _ := z.Create(n)
		f.Write([]byte(body))
	}
	record.WriteString(info + "RECORD,,\n")
	f, _ := z.Create(info + "RECORD")
	f.Write([]byte(record.String()))
	z.Close()
	return buf.Bytes()
}

func tarGzip(files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// TestActionDependencies covers dependencies end to end with real tools:
// inference, a workspace default set, a private pip index with
// credentials, shared modules, a codebase, locks resolved on deploy,
// installs into cache volumes, reuse, the S3 copy on a second server,
// pruning, Deno locks, adopting a local lock and refreshing.
func TestActionDependencies(t *testing.T) {
	raw, sh, python, deno, rclone := os.Getenv("TEST_DATABASE_URL"), os.Getenv("WMI_TEST_BASH"), os.Getenv("WMI_TEST_PIP"), os.Getenv("DENO_BIN"), os.Getenv("WMI_TEST_RCLONE")
	if raw == "" || sh == "" || python == "" || deno == "" || rclone == "" {
		t.Skip("needs TEST_DATABASE_URL, WMI_TEST_BASH, WMI_TEST_PIP, DENO_BIN and WMI_TEST_RCLONE, and network access to PyPI and npm")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "deps_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	app.Actions.Deno = deno
	app.Actions.DenoDir = t.TempDir()
	app.Actions.CodebaseDir = t.TempDir()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()

	// Two servers, each with its own volumes.
	servers := []*localEngine{}
	tlsServers := []*httptest.Server{}
	for i := 0; i < 2; i++ {
		e := &localEngine{sh: sh, python: python, root: t.TempDir(), volumes: map[string]string{}, containers: map[string]*localContainer{}}
		servers = append(servers, e)
		ts := httptest.NewTLSServer(e)
		defer ts.Close()
		tlsServers = append(tlsServers, ts)
	}
	// A private pip index that wants credentials.
	greeting := wheel("wmi-greeting", "1.0.0", map[string]string{"wmi_greeting/__init__.py": "def greet(name):\n    return 'hello ' + name\n"})
	sum := sha256.Sum256(greeting)
	var indexAuth []string
	var indexMu sync.Mutex
	index := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		indexMu.Lock()
		indexAuth = append(indexAuth, user+":"+pass)
		indexMu.Unlock()
		if user != "ci" || pass != "pypi-pass" {
			w.Header().Set("WWW-Authenticate", `Basic realm="pypi"`)
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/simple/wmi-greeting/":
			fmt.Fprintf(w, `<html><body><a href="/files/wmi_greeting-1.0.0-py3-none-any.whl#sha256=%s">wmi_greeting-1.0.0-py3-none-any.whl</a></body></html>`, hex.EncodeToString(sum[:]))
		case r.URL.Path == "/files/wmi_greeting-1.0.0-py3-none-any.whl":
			w.Write(greeting)
		default:
			w.WriteHeader(404)
		}
	}))
	defer index.Close()
	// The S3 cache.
	bucketRoot := t.TempDir()
	os.MkdirAll(filepath.Join(bucketRoot, "wmi-cache"), 0o755)
	endpoint := s3test.Serve(t, rclone, bucketRoot, "cache-access", "cache-secret")

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	send := func(method, p string, body io.Reader, contentType string, want int) []byte {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, body)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", contentType)
		res, err := admin.Do(req)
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
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		return send(method, p, reader, "application/json", want)
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(4 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	run := func(action string) (string, json.RawMessage) {
		t.Helper()
		var a struct{ Version int }
		json.Unmarshal(call("GET", "/api/actions/"+action, nil, 200), &a)
		job := id(call("POST", "/api/actions/"+action+"/run", map[string]any{"version": a.Version, "arguments": map[string]any{}}, 202))
		state, output := wait(job)
		if state != "succeeded" {
			t.Fatalf("run %s\n%s", state, output)
		}
		var res struct{ Result json.RawMessage }
		json.Unmarshal(call("GET", "/api/actions/"+action+"/runs/"+job+"/result", nil, 200), &res)
		return output, res.Result
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "dep-admin", "password": "dep-admin-password", "setupToken": "setup"}, 200)
	env := []string{}
	for i, ts := range tlsServers {
		cert := ts.TLS.Certificates[0]
		ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
		keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		env = append(env, id(call("POST", "/api/environments", map[string]any{"name": fmt.Sprintf("server-%d", i), "endpoint": ts.URL, "tags": []string{},
			"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200)))
	}
	for name, value := range map[string]string{"PYPI_CRED": "ci:pypi-pass", "S3_ACCESS": "cache-access", "S3_SECRET": "cache-secret"} {
		call("PUT", "/api/stack-values/"+name, map[string]any{"value": value, "secret": true}, 200)
	}

	// Settings: a private pip index and the S3 cache, checked first.
	settings := func(registries map[string]any, cache map[string]any, want int) {
		t.Helper()
		call("PUT", "/api/action-dependencies/settings", map[string]any{"registries": registries, "cache": cache}, want)
	}
	settings(map[string]any{"python": map[string]any{"url": "https://ci:x@pypi.example/simple"}}, nil, 400)
	settings(map[string]any{"npm": map[string]any{"url": "https://npm.example"}}, nil, 400)
	settings(map[string]any{"python": map[string]any{"url": index.URL + "/simple", "credential": "MISSING"}}, nil, 400)
	settings(nil, map[string]any{"s3": map[string]any{"endpoint": endpoint, "bucket": "wmi-cache"}}, 400)
	settings(map[string]any{"python": map[string]any{"url": index.URL + "/simple", "credential": "PYPI_CRED"}},
		map[string]any{"retentionDays": 30, "s3": map[string]any{"endpoint": endpoint, "bucket": "wmi-cache", "prefix": "team", "accessKey": "S3_ACCESS", "secretKey": "S3_SECRET", "pathStyle": true}}, 200)
	var got struct {
		Registries map[string]struct{ URL, Credential string }
		Ecosystems []struct{ ID string }
	}
	json.Unmarshal(call("GET", "/api/action-dependencies/settings", nil, 200), &got)
	if got.Registries["python"].Credential != "PYPI_CRED" || len(got.Ecosystems) != 10 {
		t.Fatalf("settings %+v", got)
	}

	// A workspace default set for Python.
	call("POST", "/api/action-dependency-sets", map[string]any{"name": "bad", "ecosystem": "python", "content": "not a $pin"}, 400)
	call("POST", "/api/action-dependency-sets", map[string]any{"name": "base", "ecosystem": "python", "content": "# pins for everyone\nidna==3.10\n", "default": true}, 200)
	call("POST", "/api/action-dependency-sets", map[string]any{"name": "base2", "ecosystem": "python", "content": "six", "default": true}, 409)

	// A codebase and a shared module.
	send("POST", "/api/action-codebases", bytes.NewReader([]byte("not an archive")), "application/gzip", 400)
	var codebase struct {
		Hash  string
		Files int
		Top   []string
		List  []string
	}
	json.Unmarshal(send("POST", "/api/action-codebases", bytes.NewReader(tarGzip(map[string]string{"mylib/__init__.py": "PREFIX = '>> '\n"})), "application/gzip", 200), &codebase)
	json.Unmarshal(call("GET", "/api/action-codebases/"+codebase.Hash, nil, 200), &codebase)
	if codebase.Files != 1 || strings.Join(codebase.Top, ",") != "mylib" || strings.Join(codebase.List, ",") != "mylib/__init__.py" {
		t.Fatalf("codebase %+v", codebase)
	}
	call("POST", "/api/actions", map[string]any{"name": "textutil", "runtime": "python", "script": "def shout(s):\n    return s.upper()\n", "settings": map[string]any{"environmentId": env[0]}}, 200)

	script := "import idna\nimport wmi_greeting\nfrom textutil import shout\nfrom mylib import PREFIX\n\ndef main(name: str = \"world\"):\n    return {\"greeting\": PREFIX + shout(wmi_greeting.greet(name)), \"idna\": idna.__version__}\n"
	demo := id(call("POST", "/api/actions", map[string]any{"name": "deps-demo", "runtime": "python", "script": script, "codebase": codebase.Hash, "settings": map[string]any{"environmentId": env[0]}}, 200))
	view := func(body map[string]any) (v struct {
		Ecosystem string
		Manifest  *struct {
			Key  string
			Deps []struct{ Name, Version, From string }
		}
		Lock *struct {
			Key      string
			Files    map[string]string
			Packages []struct{ Name, Version string }
		}
		Shared []string
		JobID  string
	}) {
		t.Helper()
		json.Unmarshal(call("POST", "/api/action-dependencies", body, 200), &v)
		return
	}
	demoBody := map[string]any{"actionId": demo, "runtime": "python", "script": script, "codebase": codebase.Hash, "settings": map[string]any{"environmentId": env[0]}}
	// Saving queued resolving the lock on the server; wait for it.
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if v := view(demoBody); v.Lock != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock was not resolved after saving")
		}
	}
	v := view(demoBody)
	var deps, packages []string
	for _, d := range v.Manifest.Deps {
		deps = append(deps, d.Name+d.Version+"/"+d.From)
	}
	for _, p := range v.Lock.Packages {
		packages = append(packages, p.Name+"=="+p.Version)
	}
	if v.Ecosystem != "python" || strings.Join(deps, " ") != "idna==3.10/base wmi_greeting/script" || strings.Join(v.Shared, ",") != "textutil.py" ||
		strings.Join(packages, " ") != "idna==3.10 wmi-greeting==1.0.0" {
		t.Fatalf("view %+v %v %v", v, deps, packages)
	}
	// textutil gets the default set too, so it was resolved as well.
	if servers[0].took("create resolve") != 2 || servers[0].took("create install") != 0 {
		t.Fatalf("events %v", servers[0].events)
	}

	// The first run installs into a cache volume and copies it to S3.
	output, result := run(demo)
	if !sameJSON(result, `{"greeting":">> HELLO WORLD","idna":"3.10"}`) || !strings.Contains(output, "Installing 2 packages") || !strings.Contains(output, "Copied the dependencies to the S3 cache.") {
		t.Fatalf("first run %s\n%s", result, output)
	}
	objects, _ := filepath.Glob(filepath.Join(bucketRoot, "wmi-cache", "team", "wmi-deps", "pip", "*.tar.gz"))
	if len(objects) != 1 {
		t.Fatalf("S3 objects %v", objects)
	}
	indexMu.Lock()
	sawCredential := strings.Contains(strings.Join(indexAuth, " "), "ci:pypi-pass")
	indexMu.Unlock()
	if !sawCredential {
		t.Fatal("pip did not use the registry credential")
	}
	// The second run reuses the volume.
	output, _ = run(demo)
	if !strings.Contains(output, "Using the installed dependencies.") || servers[0].took("create install") != 1 {
		t.Fatalf("second run\n%s", output)
	}
	// On the other server the packages come from S3.
	call("PUT", "/api/actions/"+demo, map[string]any{"name": "deps-demo", "runtime": "python", "script": script, "codebase": codebase.Hash, "settings": map[string]any{"environmentId": env[1]}, "version": 1}, 200)
	output, result = run(demo)
	if !sameJSON(result, `{"greeting":">> HELLO WORLD","idna":"3.10"}`) || !strings.Contains(output, "Copying the dependencies from the S3 cache") || servers[1].took("create install") != 0 || servers[1].took("restore") != 1 {
		t.Fatalf("other server %s\n%s\n%v", result, output, servers[1].events)
	}
	var caches []struct {
		EnvironmentID, Key, Volume string
		FromS3                     bool
	}
	json.Unmarshal(call("GET", "/api/action-dependencies/caches", nil, 200), &caches)
	if len(caches) != 2 || caches[0].EnvironmentID != env[1] || !caches[0].FromS3 || caches[1].FromS3 {
		t.Fatalf("caches %+v", caches)
	}

	// A lock made during local development is kept when it matches.
	adoptedScript := "# requirements:\n# six==1.17.0\nimport six\n\ndef main():\n    return six.__version__\n"
	adoptedBody := map[string]any{"runtime": "python", "script": adoptedScript, "settings": map[string]any{"environmentId": env[0]}}
	key := view(adoptedBody).Manifest.Key
	adopted := id(call("POST", "/api/actions", map[string]any{"name": "adopted", "runtime": "python", "script": adoptedScript, "settings": map[string]any{"environmentId": env[0]},
		"lock": map[string]any{"key": key, "ecosystem": "python", "installer": "pip", "files": map[string]string{"requirements.lock": "six==1.17.0\n"}}}, 200))
	if l := view(adoptedBody).Lock; l == nil || len(l.Packages) != 1 || l.Packages[0].Name != "six" {
		t.Fatalf("adopted lock %+v", l)
	}
	// Installing it prunes server 0's cache, which has been unused for long.
	if _, err = db.Exec(ctx, `UPDATE action_dep_caches SET used_at=now()-interval '40 days' WHERE environment_id::text=$1`, env[0]); err != nil {
		t.Fatal(err)
	}
	output, result = run(adopted)
	if string(result) != `"1.17.0"` || !strings.Contains(output, "Removed the unused dependency cache") || servers[0].took("create resolve") != 2 {
		t.Fatalf("adopted run %s\n%s", result, output)
	}
	// Removing a cache removes its volume.
	json.Unmarshal(call("GET", "/api/action-dependencies/caches", nil, 200), &caches)
	for _, c := range caches {
		if c.EnvironmentID == env[1] {
			call("DELETE", "/api/action-dependencies/caches/"+c.EnvironmentID+"/"+c.Key, nil, 200)
			if servers[1].took("volume delete "+c.Volume) != 1 {
				t.Fatalf("volume not removed: %v", servers[1].events)
			}
		}
	}

	// Refreshing resolves again.
	refreshed := view(map[string]any{"actionId": demo, "runtime": "python", "script": script, "codebase": codebase.Hash, "settings": map[string]any{"environmentId": env[1]}, "refresh": true})
	if refreshed.JobID == "" {
		t.Fatal("refresh queued nothing")
	}
	if state, out := wait(refreshed.JobID); state != "succeeded" || servers[1].took("create resolve") != 1 {
		t.Fatalf("refresh %s\n%s", state, out)
	}

	// Deno: bare imports are npm packages, locked on the first run; a shared
	// module comes along.
	call("POST", "/api/actions", map[string]any{"name": "dhelpers", "script": "export const twice = (n: number) => n * 2;\n"}, 200)
	denoAction := id(call("POST", "/api/actions", map[string]any{"name": "deno-deps", "script": "import ms from \"ms\";\nimport { twice } from \"./dhelpers.ts\";\n\nexport function main() {\n  return twice(ms(\"1h\"));\n}\n"}, 200))
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		dv := view(map[string]any{"actionId": denoAction, "runtime": "deno", "script": "import ms from \"ms\";\nimport { twice } from \"./dhelpers.ts\";\n\nexport function main() {\n  return twice(ms(\"1h\"));\n}\n"})
		if dv.Lock != nil {
			if !strings.Contains(dv.Lock.Files["deno.lock"], "npm:ms") || strings.Join(dv.Shared, ",") != "dhelpers.ts" {
				t.Fatalf("deno lock %+v", dv)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the Deno lock was not resolved")
		}
	}
	output, result = run(denoAction)
	if string(result) != "7200000" || strings.Contains(output, "Resolving") || !strings.Contains(output, "locked") {
		t.Fatalf("deno run %s\n%s", result, output)
	}

	// Local development: metadata writes the inputs and the lock next to
	// the script, and push deploys it with them and a codebase.
	var apiKey struct{ Key string }
	json.Unmarshal(call("POST", "/api/me/api-keys", map[string]any{"name": "dev", "role": "admin", "days": 1}, 201), &apiKey)
	cliEnv := map[string]string{"WMI_CONFIG": filepath.Join(t.TempDir(), "cli.json"), "WMI_URL": srv.URL, "WMI_API_KEY": apiKey.Key}
	wmi := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Getenv: func(k string) string { return cliEnv[k] }, PollInterval: 50 * time.Millisecond}
		if code := c.Run(ctx, args); code != 0 {
			t.Fatalf("wmi %v: %d\n%s", args, code, out.String())
		}
		return out.String()
	}
	wmi("login")
	dev := t.TempDir()
	file := filepath.Join(dev, "durations.ts")
	os.WriteFile(file, []byte("import ms from \"ms\";\nimport { label } from \"./lib/fmt.ts\";\n\nexport function main(duration: string = \"2h\") {\n  return label(ms(duration));\n}\n"), 0o644)
	os.MkdirAll(filepath.Join(dev, "code", "lib"), 0o755)
	os.MkdirAll(filepath.Join(dev, "code", "node_modules", "junk"), 0o755)
	os.WriteFile(filepath.Join(dev, "code", "lib", "fmt.ts"), []byte("export const label = (n: number) => \"ms=\" + n;\n"), 0o644)
	os.WriteFile(filepath.Join(dev, "code", "node_modules", "junk", "x.js"), []byte("skipped"), 0o644)
	if out := wmi("actions", "metadata", file); !strings.Contains(out, "durations.ts.schema.json") || !strings.Contains(out, "durations.ts.lock") {
		t.Fatalf("metadata %s", out)
	}
	var schemaFile struct {
		Order []string `json:"x-wmi-order"`
	}
	schemaRaw, _ := os.ReadFile(file + ".schema.json")
	json.Unmarshal(schemaRaw, &schemaFile)
	lockFile, _ := os.ReadFile(file + ".lock")
	if strings.Join(schemaFile.Order, ",") != "duration" || !strings.Contains(string(lockFile), "npm:ms") {
		t.Fatalf("metadata files %s\n%s", raw, lockFile)
	}
	// The pushed lock is used as is: forget the stored one first.
	if _, err = db.Exec(ctx, `DELETE FROM action_locks WHERE installer='deno'`); err != nil {
		t.Fatal(err)
	}
	var lockJobs int
	db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind='action.lock'`).Scan(&lockJobs)
	if out := wmi("actions", "push", file, "--codebase", filepath.Join(dev, "code"), "--message", "First push"); !strings.Contains(out, "Uploaded the codebase: 1 files") || !strings.Contains(out, "Deployed durations version 1") {
		t.Fatalf("push %s", out)
	}
	var after int
	db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind='action.lock'`).Scan(&after)
	var pushed struct {
		ID, Codebase string
		Version      int
	}
	for _, a := range func() (list []struct{ ID, Name string }) {
		json.Unmarshal(call("GET", "/api/actions", nil, 200), &list)
		return
	}() {
		if a.Name == "durations" {
			json.Unmarshal(call("GET", "/api/actions/"+a.ID, nil, 200), &pushed)
		}
	}
	if after != lockJobs || pushed.Codebase == "" {
		t.Fatalf("the pushed lock was not used: %d → %d jobs, %+v", lockJobs, after, pushed)
	}
	output, result = run(pushed.ID)
	if string(result) != `"ms=7200000"` || strings.Contains(output, "Resolving") {
		t.Fatalf("pushed run %s\n%s", result, output)
	}
	// Pushing again updates it in place and keeps the codebase.
	wmi("actions", "push", file, "--message", "Second push")
	var versions []struct {
		Version int
		Message string
	}
	json.Unmarshal(call("GET", "/api/actions/"+pushed.ID+"/versions", nil, 200), &versions)
	if len(versions) != 2 || versions[0].Message != "Second push" || versions[1].Message != "First push" {
		t.Fatalf("versions %+v", versions)
	}
	json.Unmarshal(call("GET", "/api/actions/"+pushed.ID, nil, 200), &pushed)
	if pushed.Version != 2 || pushed.Codebase == "" {
		t.Fatalf("second push %+v", pushed)
	}
}

func sameJSON(a json.RawMessage, b string) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal([]byte(b), &y) == nil && fmt.Sprint(x) == fmt.Sprint(y)
}
