package server

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

// TestKubernetesKubectl covers the API proxy (API keys, impersonation,
// header stripping, cluster rules on writes, terminal settings, audit)
// and the browser kubectl shell (refused commands and flags, input, the
// loopback proxy) with a stand-in kubectl program.
func TestKubernetesKubectl(t *testing.T) {
	f := newInfraFixture(t, "kubectl", nil)
	exe, _ := os.Executable()
	f.app.Kubernetes.KubectlBin = exe
	t.Setenv("WMI_FAKE_KUBECTL", "1")
	k := newKubeAPI(f)
	k.PutJSON(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"site","namespace":"shop"},"data":{"a":"b"}}`)
	cluster := f.addCluster("kubectl", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("kube-dev", "viewer")
	outsider := f.user("kube-out", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "kube-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}
	var settings struct {
		Settings struct {
			Restricted bool
			Version    int
		}
	}
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &settings)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "version": settings.Settings.Version}, 200)

	var key struct{ Key string }
	f.decode(f.call(dev, "POST", "/api/me/api-keys", map[string]any{"name": "kubectl", "role": "viewer", "days": 1}, 201), &key)
	proxy := func(method, path, contentType, body string, header http.Header) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+base+"/proxy"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key.Key)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range header {
			req.Header[k] = v
		}
		res, err := f.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(data)
	}

	// Without role bindings in the cluster there is no proxy or shell.
	if code, body := proxy("GET", "/api/v1/namespaces/shop/configmaps", "", "", nil); code != 409 {
		t.Fatalf("proxy without bindings: %d %s", code, body)
	}
	f.call(dev, "POST", base+"/kubectl", map[string]any{"command": "get cm -n shop"}, 409)
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &settings)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "bindings": true, "blockLoadBalancers": true, "version": settings.Settings.Version}, 200)

	// Reads go to the cluster as the person, with Core's credentials and
	// none of the caller's.
	k.Reset()
	code, body := proxy("GET", "/api/v1/namespaces/shop/configmaps", "", "", http.Header{"Impersonate-User": {"system:admin"}, "Impersonate-Group": {"system:masters"}})
	if code != 200 || !strings.Contains(body, `"site"`) {
		t.Fatalf("proxy read: %d %s", code, body)
	}
	last := k.Requests()[len(k.Requests())-1]
	groups := strings.Join(last.Header.Values("Impersonate-Group"), ",")
	if last.Header.Get("Impersonate-User") != "wemanageit:kube-dev" || strings.Contains(groups, "system:masters") || !strings.Contains(groups, "wemanageit:ns:shop:user") || last.Header.Get("Authorization") != "Bearer "+k.Token {
		t.Fatalf("proxied headers %v", last.Header)
	}
	// Whole objects pass the cluster's rules; refused writes never reach it.
	lb := `{"apiVersion":"v1","kind":"Service","metadata":{"name":"lb"},"spec":{"type":"LoadBalancer","ports":[{"port":80}]}}`
	k.Reset()
	if code, body := proxy("POST", "/api/v1/namespaces/shop/services", "application/json", lb, nil); code != 403 || !strings.Contains(body, "oad") {
		t.Fatalf("load balancer through proxy: %d %s", code, body)
	}
	if len(k.Writes()) != 0 {
		t.Fatalf("refused write reached the cluster: %v", k.Writes())
	}
	if code, body := proxy("POST", "/api/v1/namespaces/shop/services", "application/json", strings.Replace(lb, "LoadBalancer", "ClusterIP", 1), nil); code != 201 {
		t.Fatalf("service through proxy: %d %s", code, body)
	}
	// Consoles through the proxy follow the terminal settings.
	f.app.Audit.DB.Exec(f.ctx, `UPDATE terminal_settings SET container_enabled=false`)
	if code, _ := proxy("POST", "/api/v1/namespaces/shop/pods/web-1/exec", "", "", nil); code != 403 {
		t.Fatalf("exec with terminals off: %d", code)
	}
	f.app.Audit.DB.Exec(f.ctx, `UPDATE terminal_settings SET container_enabled=true`)
	// People without access get nothing.
	f.call(outsider, "GET", base+"/proxy/api/v1/namespaces/shop/configmaps", nil, 403)
	// A browser session may not read through the proxy, where a workload's
	// page would run on Core's origin (security record 17, H-9).
	if msg := string(f.call(dev, "GET", base+"/proxy/api/v1/namespaces/shop/services/web:80/proxy/", nil, 403)); !strings.Contains(msg, "API keys") {
		t.Fatalf("session read through the proxy: %s", msg)
	}

	// The browser shell.
	type result struct {
		Output   string
		ExitCode int
	}
	run := func(command, input string) result {
		t.Helper()
		var r result
		f.decode(f.call(dev, "POST", base+"/kubectl", map[string]any{"command": command, "input": input}, 200), &r)
		return r
	}
	k.Reset()
	if r := run(`kubectl get cm -n "shop"`, ""); r.ExitCode != 0 || !strings.Contains(r.Output, "site") {
		t.Fatalf("get: %+v", r)
	}
	// The shell's own request: inventory collection may read the cluster,
	// as Core, at the same time.
	var shell http.Header
	for _, q := range k.Requests() {
		if q.Path == "/api/v1/namespaces/shop/configmaps" {
			shell = q.Header
		}
	}
	if shell.Get("Impersonate-User") != "wemanageit:kube-dev" {
		t.Fatalf("shell not impersonated: %v", shell)
	}
	if r := run("apply -f - -n shop", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: from-shell\ndata:\n  x: y\n"); r.ExitCode != 0 || k.Get("v1", "ConfigMap", "shop", "from-shell") == nil {
		t.Fatalf("apply: %+v", r)
	}
	if r := run("apply -f - -n shop", strings.ReplaceAll(lb, `"lb"`, `"lb2"`)); r.ExitCode != 1 || !strings.Contains(r.Output, "Error from server") {
		t.Fatalf("refused apply: %+v", r)
	}
	for _, bad := range []string{"get pods --kubeconfig=/etc/x", "get pods --kuberc=/etc/x", "apply -f /etc/passwd", "exec -it web-1 -- sh", "logs -f web-1", "plugin list",
		"config view --raw", "get pods --as=system:admin", "create cm x --from-file=/etc/hosts", "get pods -w", "get pods -o jsonpath-file=/x", "get 'pods"} {
		f.call(dev, "POST", base+"/kubectl", map[string]any{"command": bad}, 400)
	}
	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='kubernetes.kubectl'`).Scan(&n)
	var proxied int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='kubernetes.proxy' AND details->>'method' IN ('POST','PATCH')`).Scan(&proxied)
	if n != 3 || proxied != 4 {
		t.Fatalf("audit kubectl %d proxy %d", n, proxied)
	}
}
