package uptime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// fakeProxy is a Docker socket proxy with a path allow-list (ping,
// version, info, the container list and container details), refusing the
// rest with 403 unless writes are let through, in which case POSTs reach a
// "Docker" that answers 404 for unknown containers. With sections it
// passes every GET under /containers, as tecnativa's CONTAINERS=1 does. It
// records every request it receives.
type fakeProxy struct {
	mu        sync.Mutex
	seen      []string
	allowPost bool
	sections  bool
	api       string
}

func (f *fakeProxy) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *fakeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.URL.RequestURI())
	f.mu.Unlock()
	path := r.URL.Path
	if r.Method == http.MethodPost {
		if !f.allowPost {
			http.Error(w, "Forbidden", 403)
			return
		}
		http.Error(w, `{"message":"No such container"}`, 404)
		return
	}
	api := f.api
	if api == "" {
		api = "1.45"
	}
	switch {
	case path == "/_ping":
		io.WriteString(w, "OK")
	case path == "/version":
		io.WriteString(w, `{"Version":"27.1.1","ApiVersion":"`+api+`"}`)
	case path == "/info":
		io.WriteString(w, `{"Containers":2}`)
	case path == "/containers/json":
		io.WriteString(w, `[{"Id":"aaa","Names":["/web"],"Image":"nginx","State":"running","Status":"Up 1 hour (healthy)"},
 {"Id":"bbb","Names":["/worker"],"Image":"busybox","State":"exited","Status":"Exited (1) 3 minutes ago"}]`)
	case path == "/containers/web/json":
		io.WriteString(w, `{"State":{"Status":"running","ExitCode":0,"StartedAt":"2026-10-18T10:00:00Z","Health":{"Status":"healthy"}},"RestartCount":2}`)
	case path == "/containers/worker/json":
		io.WriteString(w, `{"State":{"Status":"exited","ExitCode":1},"RestartCount":0}`)
	case strings.HasPrefix(path, "/containers/") && (f.sections || strings.HasSuffix(path, "/json")):
		http.Error(w, `{"message":"No such container"}`, 404)
	default:
		http.Error(w, "Forbidden", 403)
	}
}

func tcpURL(srv *httptest.Server) string { return "tcp://" + strings.TrimPrefix(srv.URL, "http://") }

// TestDockerAllowlist sends allowed and refused requests through the
// read-only client: allowed ones arrive, refused ones never leave Core.
func TestDockerAllowlist(t *testing.T) {
	fake := &fakeProxy{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	c, err := newDockerClient(dockerConn{URL: tcpURL(srv)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	allowed := []struct{ path, query string }{
		{"/_ping", ""}, {"/version", ""}, {"/info", ""}, {"/containers/json", ""}, {"/containers/json", "all=1"},
		{"/containers/web/json", ""}, {"/containers/" + strings.Repeat("a", 64) + "/json", ""},
		{"/v1.45/_ping", ""}, {"/v1.41/containers/json", "all=1"}, {"/v1.47/containers/my_app.1-x/json", ""},
	}
	for _, a := range allowed {
		if _, _, err := c.get(ctx, a.path, a.query); err != nil {
			t.Errorf("GET %s?%s refused: %v", a.path, a.query, err)
		}
	}
	if got := len(fake.requests()); got != len(allowed) {
		t.Fatalf("%d allowed requests arrived, want %d: %v", got, len(allowed), fake.requests())
	}

	host := strings.TrimPrefix(srv.URL, "http://")
	refused := []struct{ method, raw string }{
		{"POST", "/_ping"}, {"DELETE", "/containers/web/json"}, {"PUT", "/containers/json"}, {"HEAD", "/_ping"},
		{"GET", "/secrets"}, {"GET", "/images/json"}, {"GET", "/containers/web/logs"}, {"GET", "/containers/web/start"},
		{"GET", "/containers/web/json/x"}, {"GET", "/exec/abc/json"}, {"GET", "/v2.0/_ping"}, {"GET", "/v1.45/secrets"},
		{"GET", "/containers/json?filters=x"}, {"GET", "/containers/web/json?size=1"}, {"GET", "/_ping?x=1"},
		{"GET", "/containers/..%2Fsecrets/json"}, {"GET", "/containers/a%2Fb/json"}, {"GET", "/containers/-x/json"},
		{"GET", "/v1.45/../secrets"}, {"GET", "//_ping"}, {"GET", "/"}, {"GET", "/swarm"}, {"GET", "/networks"},
	}
	for _, r := range refused {
		u, err := url.Parse(srv.URL + r.raw)
		if err != nil {
			t.Fatal(err)
		}
		req := &http.Request{Method: r.method, URL: u, Header: http.Header{}, Host: host}
		res, err := c.read.Do(req.WithContext(ctx))
		if err == nil {
			res.Body.Close()
			t.Errorf("%s %s was sent (HTTP %d)", r.method, r.raw, res.StatusCode)
		} else if !errors.Is(err, errDockerRefused) {
			t.Errorf("%s %s: %v, want a refusal", r.method, r.raw, err)
		}
	}
	// Another host, and a body on a GET.
	other, _ := url.Parse("http://192.0.2.1:2375/_ping")
	if _, err := c.read.Do(&http.Request{Method: "GET", URL: other, Header: http.Header{}}); !errors.Is(err, errDockerRefused) {
		t.Errorf("another host: %v", err)
	}
	withBody, _ := http.NewRequest("GET", srv.URL+"/_ping", strings.NewReader("x"))
	if _, err := c.read.Do(withBody); !errors.Is(err, errDockerRefused) {
		t.Errorf("GET with a body: %v", err)
	}
	if got := len(fake.requests()); got != len(allowed) {
		t.Fatalf("refused requests reached the proxy: %v", fake.requests()[len(allowed):])
	}
	// inspect checks the name before building a path.
	if _, err := c.inspect(ctx, "../secrets"); err == nil {
		t.Error("inspect accepted ../secrets")
	}
}

// TestDockerNoRedirects: a redirect is returned, not followed.
func TestDockerNoRedirects(t *testing.T) {
	var target sync.Mutex
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target.Lock()
		hit = true
		target.Unlock()
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/_ping", http.StatusFound)
	}))
	defer srv.Close()
	c, err := newDockerClient(dockerConn{URL: tcpURL(srv)})
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := c.get(context.Background(), "/_ping", "")
	if err != nil || code != http.StatusFound {
		t.Fatalf("got %d %v", code, err)
	}
	if hit {
		t.Fatal("the redirect was followed")
	}
}

func TestDockerInspect(t *testing.T) {
	srv := httptest.NewServer(&fakeProxy{})
	defer srv.Close()
	c, _ := newDockerClient(dockerConn{URL: tcpURL(srv)})
	ctx := context.Background()
	st, err := c.inspect(ctx, "/web")
	if err != nil || !st.Exists || st.State != "running" || st.Health != "healthy" || st.RestartCount != 2 || st.StartedAt.IsZero() {
		t.Fatalf("web: %+v %v", st, err)
	}
	st, err = c.inspect(ctx, "worker")
	if err != nil || st.State != "exited" || st.ExitCode != 1 || st.Health != "" {
		t.Fatalf("worker: %+v %v", st, err)
	}
	st, err = c.inspect(ctx, "gone")
	if err != nil || st.Exists {
		t.Fatalf("gone: %+v %v", st, err)
	}
	list, err := c.containers(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "web" || list[1].State != "exited" {
		t.Fatalf("containers: %+v %v", list, err)
	}
}

func steps(c DockerCheck) map[string]DockerStep {
	out := map[string]DockerStep{}
	for _, s := range c.Steps {
		out[s.ID] = s
	}
	return out
}

// TestDockerHostTest runs Test connection against a proxy that refuses
// properly and one that lets writes through.
func TestDockerHostTest(t *testing.T) {
	ctx := context.Background()

	good := &fakeProxy{}
	srv := httptest.NewServer(good)
	defer srv.Close()
	res := testDockerHost(ctx, dockerConn{URL: tcpURL(srv)}, false)
	s := steps(res)
	if !res.OK || res.APIVersion != "1.45" || res.Version != "27.1.1" || res.Containers != 2 {
		t.Fatalf("good proxy: %+v", res)
	}
	for _, id := range []string{"ping", "version", "containers", "secrets", "images", "archive", "export", "attach", "write"} {
		if s[id].State != StepGood || s[id].Message == "" {
			t.Errorf("good proxy step %s: %+v", id, s[id])
		}
	}
	if s["transport"].State != StepWarning {
		t.Errorf("private tcp:// transport: %+v", s["transport"])
	}
	// The refusal probes are the only requests outside the allowlist, and
	// they name a container that cannot exist.
	want := []string{"GET /_ping", "GET /version", "GET /containers/json?all=1", "GET /secrets", "GET /images/json",
		"GET /containers/wmi-probe-does-not-exist/archive", "GET /containers/wmi-probe-does-not-exist/export", "GET /containers/wmi-probe-does-not-exist/attach/ws",
		"POST /containers/wmi-probe-does-not-exist/start"}
	if got := strings.Join(good.requests(), ", "); got != strings.Join(want, ", ") {
		t.Fatalf("requests %s", got)
	}

	// A proxy that switches whole sections on (CONTAINERS=1) passes reads of
	// containers' files, exports and attach: Test connection says so.
	sections := httptest.NewServer(&fakeProxy{sections: true})
	defer sections.Close()
	res = testDockerHost(ctx, dockerConn{URL: tcpURL(sections)}, false)
	s = steps(res)
	if res.OK {
		t.Fatalf("a section-based proxy passed: %+v", res)
	}
	for _, id := range []string{"archive", "export", "attach"} {
		if s[id].State != StepBad || !strings.Contains(s[id].Message, "allow-list") {
			t.Errorf("section-based proxy step %s: %+v", id, s[id])
		}
	}

	open := &fakeProxy{allowPost: true, api: "1.40"}
	srv2 := httptest.NewServer(open)
	defer srv2.Close()
	res = testDockerHost(ctx, dockerConn{URL: tcpURL(srv2)}, true)
	s = steps(res)
	if res.OK {
		t.Fatalf("a proxy allowing writes passed: %+v", res)
	}
	if s["write"].State != StepBad || s["write"].Message != "This proxy allows writes; set POST=0." {
		t.Errorf("write step: %+v", s["write"])
	}
	if s["version"].State != StepWarning || !strings.Contains(s["version"].Message, "1.40") {
		t.Errorf("old API: %+v", s["version"])
	}
	if s["transport"].State != StepBad || !strings.Contains(s["transport"].Message, "public") {
		t.Errorf("public tcp:// transport: %+v", s["transport"])
	}
	if s["secrets"].State != StepGood || s["images"].State != StepGood {
		t.Errorf("reads still refused: %+v %+v", s["secrets"], s["images"])
	}

	// A proxy that lets every read through.
	leaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.URL.Path == "/version" {
			io.WriteString(w, `{"Version":"27","ApiVersion":"1.47"}`)
			return
		}
		io.WriteString(w, "[]")
	}))
	defer leaky.Close()
	s = steps(testDockerHost(ctx, dockerConn{URL: tcpURL(leaky)}, false))
	if s["secrets"].State != StepBad || !strings.Contains(s["secrets"].Message, "SECRETS=0") || s["images"].State != StepBad || s["write"].State != StepGood {
		t.Errorf("leaky reads: %+v", s)
	}

	// Nothing listening: the remaining steps are skipped.
	srv3 := httptest.NewServer(good)
	addr := tcpURL(srv3)
	srv3.Close()
	res = testDockerHost(ctx, dockerConn{URL: addr}, false)
	s = steps(res)
	if res.OK || s["ping"].State != StepBad || s["write"].State != StepSkipped {
		t.Errorf("unreachable: %+v", res)
	}
}

func TestDockerURL(t *testing.T) {
	for raw, want := range map[string]string{
		"tcp://10.0.0.5:2375": "http://10.0.0.5:2375", "tcp://nas.lan": "http://nas.lan:2375",
		"https://docker.example.com": "https://docker.example.com:2376", "https://[fd00::1]:8443/": "https://[fd00::1]:8443",
	} {
		u, err := parseDockerURL(raw)
		if err != nil || u.String() != want {
			t.Errorf("%s: %v %v", raw, u, err)
		}
	}
	for _, bad := range []string{"", "unix:///var/run/docker.sock", "http://10.0.0.5:2375", "tcp://10.0.0.5:2375/v1.45", "tcp://u:p@h:1", "tcp://h:70000", "tcp://h?x=1", "ssh://h"} {
		if _, err := parseDockerURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := newDockerClient(dockerConn{URL: "tcp://10.0.0.5:2375", CA: "x"}); err == nil {
		t.Error("a CA on tcp:// was accepted")
	}
	if _, err := newDockerClient(dockerConn{URL: "https://10.0.0.5", CA: "not pem"}); err == nil {
		t.Error("a bad CA was accepted")
	}
}

func TestPrivateHost(t *testing.T) {
	ctx := context.Background()
	for host, want := range map[string]bool{
		"10.1.2.3": true, "192.168.1.10": true, "172.16.0.1": true, "127.0.0.1": true, "100.100.1.1": true, "fd00::1": true, "[fe80::1]": true,
		"localhost": true, "nas": true, "nas.lan": true, "docker.home.arpa": true,
		"203.0.113.5": false, "8.8.8.8": false, "2001:4860:4860::8888": false,
	} {
		if got := privateHost(ctx, host, nil); got != want {
			t.Errorf("%s: private %v, want %v", host, got, want)
		}
	}
}
