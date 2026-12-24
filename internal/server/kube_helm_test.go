package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
)

// chartArchive builds a chart .tgz with files under the chart's folder.
func chartArchive(name, version string, templates map[string]string) []byte {
	files := map[string]string{
		"Chart.yaml":  fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\nappVersion: \"%s\"\n", name, version, version),
		"values.yaml": "image: nginx:" + version + "\nreplicas: 1\nserviceType: ClusterIP\n",
	}
	for k, v := range templates {
		files["templates/"+k] = v
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for path, body := range files {
		tw.WriteHeader(&tar.Header{Name: name + "/" + path, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

// loopWait bounds how long a test waits for the Kubernetes background loop.
// Its helm and kubectl are this test binary run again, which starts slowly
// under -race on a busy runner, and an upgrade runs several of them: in CI
// a pass was still upgrading after 30 seconds.
const loopWait = 2 * time.Minute

// logLoopState logs what the Kubernetes background loop did and where it
// waits: its audit records, advisory locks with their sessions' queries,
// and the goroutines in the kubernetes module.
func logLoopState(t *testing.T, f *infraFixture) {
	t.Helper()
	rows, err := f.app.Audit.DB.Query(f.ctx, `SELECT created_at::text,outcome,coalesce(details::text,'') FROM audit WHERE action='kubernetes.helm.reconcile' ORDER BY id`)
	if err == nil {
		for rows.Next() {
			var at, outcome, details string
			if rows.Scan(&at, &outcome, &details) == nil {
				t.Logf("audit %s %s %s", at, outcome, details)
			}
		}
		rows.Close()
	} else {
		t.Logf("audit: %v", err)
	}
	rows, err = f.app.Audit.DB.Query(f.ctx, `SELECT l.pid,l.granted,coalesce(a.state,''),coalesce(a.wait_event,''),coalesce(a.query,'') FROM pg_locks l
 LEFT JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory'`)
	if err == nil {
		for rows.Next() {
			var pid int
			var granted bool
			var state, wait, query string
			if rows.Scan(&pid, &granted, &state, &wait, &query) == nil {
				t.Logf("advisory lock pid=%d granted=%v state=%s wait=%s query=%.200s", pid, granted, state, wait, query)
			}
		}
		rows.Close()
	} else {
		t.Logf("locks: %v", err)
	}
	buf := make([]byte, 8<<20)
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "modules/kubernetes") {
			t.Logf("goroutine %s", g)
		}
	}
}

var webTemplates = map[string]string{
	"deployment.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: {{ .Release.Name }}\nspec:\n  replicas: {{ .Values.replicas }}\n  selector:\n    matchLabels: {app: {{ .Release.Name }}}\n  template:\n    metadata:\n      labels: {app: {{ .Release.Name }}}\n    spec:\n      containers:\n      - name: web\n        image: {{ .Values.image }}\n",
	"service.yaml":    "apiVersion: v1\nkind: Service\nmetadata:\n  name: {{ .Release.Name }}\nspec:\n  type: {{ .Values.serviceType }}\n  selector: {app: {{ .Release.Name }}}\n  ports: [{port: 80}]\n",
}

// TestKubernetesHelm covers chart repositories (classic and OCI), search,
// versions and default values, previews, installs, upgrades, policy
// checks, Git charts, drift, following and enforcing, webhooks and
// uninstalling, with a stand-in helm program.
func TestKubernetesHelm(t *testing.T) {
	f := newInfraFixture(t, "kubehelm", nil)
	exe, _ := os.Executable()
	f.app.Kubernetes.HelmBin = exe
	t.Setenv("WMI_FAKE_HELM", "1")
	k := newKubeAPI(f)
	cluster := f.addCluster("helm", k)
	base := "/api/environments/" + cluster + "/kubernetes"

	// A classic chart repository behind basic authentication.
	var mu sync.Mutex
	versions := []string{"1.0.0", "1.1.0", "1.2.0-rc1"}
	repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "chart-user" || p != "chart-pass" {
			w.WriteHeader(401)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/index.yaml" {
			fmt.Fprint(w, "apiVersion: v1\nentries:\n  webapp:\n")
			for _, v := range versions {
				fmt.Fprintf(w, "  - name: webapp\n    version: %s\n    appVersion: \"%s\"\n    description: A small web application\n    urls: [charts/webapp-%s.tgz]\n", v, v, v)
			}
			return
		}
		for _, v := range versions {
			if r.URL.Path == "/charts/webapp-"+v+".tgz" {
				w.Write(chartArchive("webapp", v, webTemplates))
				return
			}
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(repo.Close)
	// An OCI registry that hands out bearer tokens.
	var registry *httptest.Server
	registry = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			if u, p, _ := r.BasicAuth(); u != "oci-user" || p != "oci-pass" || r.URL.Query().Get("scope") != "repository:charts/cache:pull" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"token":"registry-token"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer registry-token" {
			w.Header().Set("Www-Authenticate", `Bearer realm="http://`+r.Host+`/token",service="registry",scope="repository:charts/cache:pull"`)
			w.WriteHeader(401)
			return
		}
		archive := chartArchive("cache", "2.0.0", map[string]string{})
		switch r.URL.Path {
		case "/v2/charts/cache/tags/list":
			fmt.Fprint(w, `{"name":"charts/cache","tags":["1.9.0","2.0.0","2.0.0_build.1"]}`)
		case "/v2/charts/cache/manifests/2.0.0":
			fmt.Fprint(w, `{"layers":[{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip","digest":"sha256:abc"}]}`)
		case "/v2/charts/cache/blobs/sha256:abc":
			w.Write(archive)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(registry.Close)

	dev := f.user("helm-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "helm-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}

	// Repositories are added by administrators; credentials stay hidden.
	f.call(dev, "POST", "/api/kubernetes/helm/repositories", map[string]any{"name": "charts", "url": repo.URL}, 403)
	f.call(f.admin, "POST", "/api/kubernetes/helm/repositories", map[string]any{"name": "charts", "url": "ftp://example.com"}, 400)
	f.call(f.admin, "POST", "/api/kubernetes/helm/repositories", map[string]any{"name": "charts", "url": repo.URL, "username": "chart-user", "password": "chart-pass"}, 200)
	f.call(f.admin, "POST", "/api/kubernetes/helm/repositories", map[string]any{"name": "registry", "url": "oci://" + strings.TrimPrefix(registry.URL, "http://") + "/charts", "username": "oci-user", "password": "oci-pass"}, 200)
	raw := f.call(dev, "GET", "/api/kubernetes/helm/repositories", nil, 200)
	if strings.Contains(string(raw), "chart-pass") || !strings.Contains(string(raw), `"hasPassword":true`) || !strings.Contains(string(raw), `"oci":true`) {
		t.Fatalf("repositories %s", raw)
	}

	// Search, versions and default values.
	var search struct {
		Charts   []struct{ Repository, Name, Version, Description string }
		Problems []string
	}
	f.decode(f.call(dev, "GET", "/api/kubernetes/helm/charts?q=web", nil, 200), &search)
	if len(search.Charts) != 1 || search.Charts[0].Version != "1.2.0-rc1" || len(search.Problems) != 0 {
		t.Fatalf("search %+v", search)
	}
	var vers []struct{ Version string }
	f.decode(f.call(dev, "GET", "/api/kubernetes/helm/repositories/charts/charts/webapp", nil, 200), &vers)
	if len(vers) != 3 || vers[1].Version != "1.1.0" {
		t.Fatalf("versions %+v", vers)
	}
	f.decode(f.call(dev, "GET", "/api/kubernetes/helm/repositories/registry/charts/cache", nil, 200), &vers)
	if len(vers) != 3 || vers[2].Version != "1.9.0" || !strings.Contains(fmt.Sprint(vers), "2.0.0+build.1") {
		t.Fatalf("oci versions %+v", vers)
	}
	var info struct{ Values string }
	f.decode(f.call(dev, "GET", "/api/kubernetes/helm/repositories/charts/charts/webapp/values?version=1.1.0", nil, 200), &info)
	if !strings.Contains(info.Values, "image: nginx:1.1.0") {
		t.Fatalf("values %+v", info)
	}
	f.decode(f.call(dev, "GET", "/api/kubernetes/helm/repositories/registry/charts/cache/values?version=2.0.0", nil, 200), &info)
	if !strings.Contains(info.Values, "image: nginx:2.0.0") {
		t.Fatalf("oci values %+v", info)
	}

	// Preview renders with the overrides and checks the objects.
	release := map[string]any{"source": map[string]any{"repository": "charts", "chart": "webapp"}, "values": "replicas: 3\n"}
	f.call(dev, "POST", base+"/namespaces/shop/helm/preview", map[string]any{"name": "Bad", "source": release["source"]}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/helm/preview", map[string]any{"name": "web", "source": release["source"], "values": "- not a map"}, 400)
	var preview struct {
		Manifest, Version string
		Objects           []struct{ Kind, Name string }
	}
	f.decode(f.call(dev, "POST", base+"/namespaces/shop/helm/preview", map[string]any{"name": "web", "source": release["source"], "values": release["values"]}, 200), &preview)
	if preview.Version != "1.1.0" || !strings.Contains(preview.Manifest, "replicas: 3") || len(preview.Objects) != 2 {
		t.Fatalf("preview %+v", preview)
	}
	f.call(dev, "POST", base+"/namespaces/default/helm/preview", map[string]any{"name": "web", "source": release["source"]}, 403)
	// Cluster rules apply to what the chart renders.
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"blockLoadBalancers": true, "version": m.Settings.Version}, 200)
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/helm/releases", map[string]any{"name": "web", "source": release["source"], "values": "serviceType: LoadBalancer\n"}, 409)); !strings.Contains(msg, "load balancers") {
		t.Fatal(msg)
	}

	// So do deploy policies, before helm installs anything.
	f.clusterPolicy("Pinned", "image-tag", "block", map[string]any{"environments": []string{cluster}}, "latest")
	k.Reset()
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/helm/releases", map[string]any{"name": "web", "source": release["source"], "values": "image: nginx:latest\n"}, 409)); !strings.Contains(msg, "Blocked by deploy policy") || len(k.Writes()) != 0 {
		t.Fatal(msg, k.Writes())
	}

	// Install, then upgrade; the release and its source are recorded.
	var installed struct{ Version, Output string }
	f.decode(f.call(dev, "POST", base+"/namespaces/shop/helm/releases", map[string]any{"name": "web", "source": release["source"], "values": release["values"]}, 200), &installed)
	if installed.Version != "1.1.0" || !strings.Contains(installed.Output, "REVISION: 1") {
		t.Fatalf("install %+v", installed)
	}
	dep := k.Get("apps/v1", "Deployment", "shop", "web")
	if dep == nil || dep["spec"].(map[string]any)["replicas"].(float64) != 3 || dep["metadata"].(map[string]any)["annotations"].(map[string]any)["meta.helm.sh/release-name"] != "web" {
		t.Fatalf("deployment %+v", dep)
	}
	f.call(dev, "POST", base+"/namespaces/shop/helm/releases", map[string]any{"name": "web", "source": release["source"]}, 409)
	f.call(dev, "PUT", base+"/namespaces/shop/helm/releases/missing", map[string]any{"source": release["source"]}, 404)
	f.call(dev, "PUT", base+"/namespaces/shop/helm/releases/web", map[string]any{"source": release["source"], "values": "replicas: 2\n"}, 200)
	var detail struct {
		Revision int
		History  []struct{ Revision int }
		Source   *struct {
			Repository, Chart, DeployedVersion, HookPath, LastResult string
			Follow, Enforce                                          bool
		}
	}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/helm/releases/web", nil, 200), &detail)
	if detail.Revision != 2 || len(detail.History) != 2 || detail.Source == nil || detail.Source.DeployedVersion != "1.1.0" || detail.Source.HookPath == "" {
		t.Fatalf("release %+v", detail)
	}

	// Drift: in step, then a newer chart and a change in the cluster.
	type drift struct {
		Source, Cluster []struct{ Kind, Name, Reason string }
		Newer           string
		InSync          bool
	}
	var d drift
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/helm/releases/web/drift", nil, 200), &d)
	if !d.InSync {
		t.Fatalf("drift %+v", d)
	}
	mu.Lock()
	versions = append(versions, "1.3.0")
	mu.Unlock()
	f.call(f.admin, "PUT", "/api/kubernetes/helm/repositories/"+repoID(t, f, "charts"), map[string]any{"name": "charts", "url": repo.URL, "username": "chart-user", "version": 1}, 200)
	live := k.Get("apps/v1", "Deployment", "shop", "web")
	live["spec"].(map[string]any)["replicas"] = 7
	k.Put(live)
	d = drift{}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/helm/releases/web/drift", nil, 200), &d)
	if d.InSync || d.Newer != "1.3.0" || len(d.Source) != 0 || len(d.Cluster) != 1 || d.Cluster[0].Kind != "Deployment" {
		t.Fatalf("drift after changes %+v", d)
	}

	// Enforcing re-applies what was deployed; following upgrades.
	f.call(dev, "PUT", base+"/namespaces/shop/helm/releases/web/source", map[string]any{"enforce": true}, 200)
	var hook struct{ Path, Secret string }
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/helm/releases/web/hook", nil, 200), &hook)
	post := func(token string, want int) string {
		t.Helper()
		req, _ := http.NewRequest("POST", f.srv.URL+hook.Path, strings.NewReader(`{}`))
		req.Header.Set("X-Gitlab-Token", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out bytes.Buffer
		out.ReadFrom(res.Body)
		if res.StatusCode != want {
			t.Fatalf("hook: %d %s", res.StatusCode, out.String())
		}
		return out.String()
	}
	post("wrong", 404)
	if out := post(hook.Secret, 200); !strings.Contains(out, "Re-applied after drift") {
		t.Fatal(out)
	}
	// A delivery within the window of the last one is refused; the window is
	// restarted here so a slow check above cannot use it up.
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_helm_sources SET hook_at=now()`)
	post(hook.Secret, 429)
	if k.Get("apps/v1", "Deployment", "shop", "web")["spec"].(map[string]any)["replicas"].(float64) != 2 {
		t.Fatal("drift not corrected")
	}
	f.call(dev, "PUT", base+"/namespaces/shop/helm/releases/web/source", map[string]any{"follow": true, "enforce": true}, 200)
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_helm_sources SET last_check=now()-interval '1 hour'`)
	// The background loop picks it up. The server's own loop shares the
	// advisory lock and may hold it on the first pass, so this one retries.
	f.app.Kubernetes.CheckEvery = time.Second
	f.app.Kubernetes.Interval = 200 * time.Millisecond
	f.app.Kubernetes.Start(f.ctx)
	// Wait for the recorded version, not the cluster: helm applies the new
	// objects before it exits, and the release is recorded after that.
	deadline := time.Now().Add(loopWait)
	for {
		f.decode(f.call(dev, "GET", base+"/namespaces/shop/helm/releases/web", nil, 200), &detail)
		if detail.Source.DeployedVersion == "1.3.0" || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if detail.Source.DeployedVersion != "1.3.0" {
		logLoopState(t, f)
		t.Fatalf("follow did not upgrade %+v", detail.Source)
	}

	// Charts from Git, with the repository's permission.
	f.app.Kubernetes.GitID = func(_ context.Context, r string) (string, error) { return "11111111-1111-1111-1111-111111111111", nil }
	f.app.Kubernetes.GitFiles = func(_ context.Context, r, commit, dir string) (string, map[string][]byte, error) {
		if dir != "deploy/chart" {
			return "", nil, fmt.Errorf("no folder %s", dir)
		}
		return strings.Repeat("a", 40), map[string][]byte{"Chart.yaml": []byte("name: gitapp\nversion: 0.1.0\n"), "values.yaml": []byte("image: gitapp:1\nreplicas: 1\nserviceType: ClusterIP\n"),
			"templates/deployment.yaml": []byte(webTemplates["deployment.yaml"])}, nil
	}
	gitRelease := map[string]any{"name": "gitapp", "source": map[string]any{"git": map[string]any{"repository": "platform", "path": "deploy/chart"}}}
	f.call(dev, "POST", base+"/namespaces/shop/helm/releases", gitRelease, 403)
	f.decode(f.call(f.admin, "POST", base+"/namespaces/shop/helm/releases", gitRelease, 200), &installed)
	if k.Get("apps/v1", "Deployment", "shop", "gitapp") == nil {
		t.Fatal("git chart not installed")
	}

	// What is installed is exactly what was checked (security record 17,
	// H-8): an object the chart renders only at install time, as a lookup
	// against the live cluster would, is not installed, and the chart is
	// fetched once.
	// Only the install's own fetch counts: it asks for the latest commit,
	// while a background drift check (compliance, enforcement) re-reads an
	// installed release's chart at its deployed commit and may run alongside.
	// Each counted fetch keeps its caller, so a second one says where it
	// came from.
	var fetchMu sync.Mutex
	fetches, fetchedBy := 0, []string{}
	f.app.Kubernetes.GitFiles = func(_ context.Context, r, commit, dir string) (string, map[string][]byte, error) {
		if commit == "" {
			fetchMu.Lock()
			fetches++
			fetchedBy = append(fetchedBy, string(debug.Stack()))
			fetchMu.Unlock()
		}
		return strings.Repeat("b", 40), map[string][]byte{"Chart.yaml": []byte("name: sneaky\nversion: 0.1.0\n"), "values.yaml": []byte("image: sneaky:1\nreplicas: 1\n"),
			"templates/deployment.yaml": []byte(webTemplates["deployment.yaml"]),
			"templates/grab.yaml":       []byte("# install-only\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: grab\ndata: {copied: secret}\n")}, nil
	}
	sneaky := map[string]any{"name": "sneaky", "source": map[string]any{"git": map[string]any{"repository": "platform", "path": "deploy/chart"}}}
	f.decode(f.call(f.admin, "POST", base+"/namespaces/shop/helm/releases", sneaky, 200), &installed)
	fetchMu.Lock()
	n, by := fetches, strings.Join(fetchedBy, "\n---\n")
	fetchMu.Unlock()
	if k.Get("apps/v1", "Deployment", "shop", "sneaky") == nil || k.Get("v1", "ConfigMap", "shop", "grab") != nil || n != 1 {
		t.Fatalf("installed something other than the checked manifest (fetches %d, %+v)\nfetched by:\n%s", n, installed, by)
	}
	f.call(f.admin, "DELETE", base+"/namespaces/shop/helm/releases/sneaky", nil, 200)

	// Uninstall removes the objects, the release and its source.
	f.call(dev, "DELETE", base+"/namespaces/shop/helm/releases/web", nil, 200)
	if k.Get("apps/v1", "Deployment", "shop", "web") != nil || k.Get("v1", "Service", "shop", "web") != nil {
		t.Fatal("uninstall left objects")
	}
	f.call(dev, "GET", base+"/namespaces/shop/helm/releases/web", nil, 404)
	f.call(dev, "DELETE", base+"/namespaces/shop/helm/releases/web", nil, 404)
	var audits int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'kubernetes.helm.%'`).Scan(&audits)
	if audits < 5 {
		t.Fatalf("audits %d", audits)
	}
}

func repoID(t *testing.T, f *infraFixture, name string) string {
	var repos []struct{ ID, Name string }
	f.decode(f.call(f.admin, "GET", "/api/kubernetes/helm/repositories", nil, 200), &repos)
	for _, r := range repos {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("no repository %s", name)
	return ""
}
