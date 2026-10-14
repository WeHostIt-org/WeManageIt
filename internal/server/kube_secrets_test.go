package server

import (
	"encoding/base64"
	"strings"
	"testing"
)

// TestKubernetesSecrets covers typed Secrets from forms, hiding values
// from roles that may not read them, changing Secrets without reading
// them, audited reads, unrecorded bodies and using Secrets in workloads.
func TestKubernetesSecrets(t *testing.T) {
	f := newInfraFixture(t, "kubesecret", nil)
	k := newKubeAPI(f)
	k.PutJSON(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop"},"spec":{"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"name":"web","image":"web:1"}]}}}}`)
	cluster := f.addCluster("secrets", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	viewer := f.user("sec-viewer", "viewer")
	dev := f.user("sec-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "sec-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}

	// Typed forms.
	f.call(f.admin, "POST", base+"/namespaces/shop/secrets", map[string]any{"name": "db", "data": map[string]string{"DB_URL": "postgres://app:hunter2@db/app"}}, 200)
	f.call(f.admin, "POST", base+"/namespaces/shop/secrets", map[string]any{"name": "pull", "type": "kubernetes.io/dockerconfigjson", "registry": map[string]string{"server": "ghcr.io", "username": "bot", "password": "ghp_token"}}, 200)
	f.call(f.admin, "POST", base+"/namespaces/shop/secrets", map[string]any{"name": "pull2", "type": "kubernetes.io/dockerconfigjson", "registry": map[string]string{"server": "ghcr.io"}}, 400)
	f.call(f.admin, "POST", base+"/namespaces/shop/secrets", map[string]any{"name": "web-tls", "type": "kubernetes.io/tls", "tls": map[string]string{"certificate": "-----BEGIN CERTIFICATE-----\nAA\n-----END CERTIFICATE-----\n", "key": "-----BEGIN PRIVATE KEY-----\nBB\n-----END PRIVATE KEY-----\n"}}, 200)
	f.call(f.admin, "POST", base+"/namespaces/shop/secrets", map[string]any{"name": "odd", "type": "example.com/custom"}, 400)
	f.call(viewer, "POST", base+"/namespaces/shop/secrets", map[string]any{"name": "x", "data": map[string]string{"A": "1"}}, 403)
	db := k.Get("v1", "Secret", "shop", "db")
	if raw, _ := base64.StdEncoding.DecodeString(db["data"].(map[string]any)["DB_URL"].(string)); string(raw) != "postgres://app:hunter2@db/app" || db["type"] != "Opaque" {
		t.Fatalf("secret %+v", db)
	}
	pull := k.Get("v1", "Secret", "shop", "pull")
	cfg, _ := base64.StdEncoding.DecodeString(pull["data"].(map[string]any)[".dockerconfigjson"].(string))
	if pull["type"] != "kubernetes.io/dockerconfigjson" || !strings.Contains(string(cfg), `"ghcr.io"`) || !strings.Contains(string(cfg), base64.StdEncoding.EncodeToString([]byte("bot:ghp_token"))) {
		t.Fatalf("pull secret %s", cfg)
	}

	type detail struct {
		Data      map[string]string
		Version   string `json:"resourceVersion"`
		Hidden    bool
		CanReveal bool
		CanEdit   bool
		YAML      string
	}
	var d detail
	// Administrators read values; helpdesk and users see keys only.
	f.decode(f.call(f.admin, "GET", base+"/namespaces/shop/secrets/db", nil, 200), &d)
	if d.Data["DB_URL"] != "postgres://app:hunter2@db/app" || d.Hidden || !d.CanReveal {
		t.Fatalf("admin %+v", d)
	}
	d = detail{}
	f.decode(f.call(viewer, "GET", base+"/namespaces/shop/secrets/db", nil, 200), &d)
	if !d.Hidden || d.Data["DB_URL"] != "" || d.CanEdit || strings.Contains(d.YAML, "cG9zdGdyZXM") {
		t.Fatalf("viewer %+v", d)
	}
	d = detail{}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/secrets/db", nil, 200), &d)
	if !d.Hidden || !d.CanEdit {
		t.Fatalf("dev %+v", d)
	}
	raw := f.call(dev, "GET", base+"/namespaces/shop/objects/Secret/db", nil, 200)
	if strings.Contains(string(raw), "cG9zdGdyZXM") || !strings.Contains(string(raw), `"hidden":true`) {
		t.Fatalf("object %s", raw)
	}
	// Users change Secrets without reading them.
	f.call(dev, "PATCH", base+"/namespaces/shop/secrets/db", map[string]any{"set": map[string]string{"API_KEY": "abc"}, "resourceVersion": d.Version}, 200)
	data := k.Get("v1", "Secret", "shop", "db")["data"].(map[string]any)
	if data["API_KEY"] != base64.StdEncoding.EncodeToString([]byte("abc")) || data["DB_URL"] == nil {
		t.Fatalf("patched %+v", data)
	}
	// Manifest previews hide values from them too.
	var res struct {
		Changes []struct{ Before, After string }
	}
	f.decode(f.call(dev, "POST", base+"/apply", map[string]any{"yaml": "apiVersion: v1\nkind: Secret\nmetadata: {name: db, namespace: shop}\nstringData: {DB_URL: other}\n", "dryRun": true}, 200), &res)
	if strings.Contains(res.Changes[0].Before, "cG9zdGdyZXM") || !strings.Contains(res.Changes[0].Before, "(hidden)") {
		t.Fatalf("preview %+v", res)
	}
	// The cluster can let users read values.
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"showSecrets": true, "version": m.Settings.Version}, 200)
	d = detail{}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/secrets/db", nil, 200), &d)
	if d.Hidden || d.Data["API_KEY"] != "abc" {
		t.Fatalf("dev with showSecrets %+v", d)
	}
	d = detail{}
	f.decode(f.call(viewer, "GET", base+"/namespaces/shop/secrets/db", nil, 200), &d)
	if !d.Hidden {
		t.Fatal("helpdesk reads values")
	}

	// Used as files and as an image pull Secret.
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "Secret", "name": "web-tls", "as": "files", "mountPath": "/etc/tls"}, 200)
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "Secret", "name": "db", "as": "keys", "keys": map[string]string{"DB_URL": "DATABASE_URL"}}, 200)
	spec := k.Get("apps/v1", "Deployment", "shop", "web")["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if spec["volumes"].([]any)[0].(map[string]any)["secret"].(map[string]any)["secretName"] != "web-tls" ||
		spec["containers"].([]any)[0].(map[string]any)["env"].([]any)[0].(map[string]any)["valueFrom"].(map[string]any)["secretKeyRef"].(map[string]any)["name"] != "db" {
		t.Fatalf("template %+v", spec)
	}
	var used struct{ UsedBy []struct{ Name, How string } }
	f.decode(f.call(f.admin, "GET", base+"/namespaces/shop/secrets/web-tls", nil, 200), &used)
	if len(used.UsedBy) != 1 || used.UsedBy[0].How != "files" {
		t.Fatalf("used by %+v", used)
	}

	// Values never reach the audit trail; reads that show values are recorded.
	var leaked, reads int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE details::text LIKE '%hunter2%' OR details::text LIKE '%ghp_token%' OR details::text LIKE '%"abc"%'`).Scan(&leaked)
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='kubernetes.secret.read'`).Scan(&reads)
	if leaked != 0 || reads < 3 {
		t.Fatalf("leaked %d reads %d", leaked, reads)
	}
}
