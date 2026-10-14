package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestKubernetesCodeOnly covers code-only deployment: forms, the YAML
// editor, manifest URLs and Helm charts from repositories are refused in
// covered namespaces, with options and an administrator exemption.
func TestKubernetesCodeOnly(t *testing.T) {
	f := newInfraFixture(t, "kubecodeonly", nil)
	k := newKubeAPI(f)
	k.PutJSON(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"lab"}}`)
	cluster := f.addCluster("codeonly", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("code-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "code-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop", "lab"}}, 200)
		}
	}
	settings := func(codeOnly map[string]any) {
		t.Helper()
		var acc struct{ Settings struct{ Version int } }
		f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &acc)
		f.call(f.admin, "PUT", base+"/settings", map[string]any{"codeOnly": codeOnly, "version": acc.Settings.Version}, 200)
	}
	manifest := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: site\n  namespace: shop\ndata:\n  a: b\n"
	served := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(manifest)) }))
	defer served.Close()
	f.app.Kubernetes.ManifestHTTP = served.Client()
	app := map[string]any{"spec": map[string]any{"name": "web", "image": "nginx:1.27"}, "dryRun": true}

	// Before: everything works.
	f.call(dev, "POST", base+"/apply", map[string]any{"yaml": manifest, "dryRun": true}, 200)
	f.call(dev, "POST", base+"/apply", map[string]any{"url": served.URL + "/site.yaml", "dryRun": true}, 200)

	settings(map[string]any{"enabled": true, "namespaces": []string{"shop"}})
	for _, c := range []struct {
		path string
		body any
	}{
		{"/namespaces/shop/applications", app},
		{"/apply", map[string]any{"yaml": manifest, "dryRun": true}},
		{"/apply", map[string]any{"url": served.URL + "/site.yaml", "dryRun": true}},
		{"/namespaces/shop/services", map[string]any{"name": "web", "type": "ClusterIP", "selector": map[string]string{"app": "web"}, "ports": []map[string]any{{"port": 80}}}},
		{"/namespaces/shop/claims", map[string]any{"name": "data", "size": "1Gi"}},
		{"/namespaces/shop/helm/releases", map[string]any{"name": "web", "source": map[string]any{"repository": "charts", "chart": "webapp"}}},
	} {
		if body := string(f.call(dev, "POST", base+c.path, c.body, 409)); !strings.Contains(body, "deploys from Git only") {
			t.Fatalf("%s: %s", c.path, body)
		}
	}
	// Other namespaces, ConfigMaps by form and administrators are not held.
	f.call(dev, "POST", base+"/apply", map[string]any{"yaml": strings.ReplaceAll(manifest, "shop", "lab"), "dryRun": true}, 200)
	f.call(dev, "POST", base+"/namespaces/shop/configmaps", map[string]any{"name": "settings", "data": map[string]string{"x": "y"}}, 200)
	f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": manifest, "dryRun": true}, 200)

	// The editor and URLs can be kept.
	settings(map[string]any{"enabled": true, "editor": true, "urls": true, "admins": true})
	f.call(dev, "POST", base+"/apply", map[string]any{"yaml": manifest, "dryRun": true}, 200)
	f.call(dev, "POST", base+"/apply", map[string]any{"url": served.URL + "/site.yaml", "dryRun": true}, 200)
	f.call(f.admin, "POST", base+"/namespaces/lab/applications", app, 409)

	// Manifest URLs are https on the public internet.
	f.call(dev, "POST", base+"/apply", map[string]any{"url": "http://example.com/x.yaml", "dryRun": true}, 400)
	f.app.Kubernetes.ManifestHTTP = nil
	if body := string(f.call(dev, "POST", base+"/apply", map[string]any{"url": served.URL + "/site.yaml", "dryRun": true}, 400)); !strings.Contains(body, "public internet") {
		t.Fatalf("private URL: %s", body)
	}
}
