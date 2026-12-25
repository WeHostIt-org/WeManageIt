package server

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// helmSecret encodes a release the way Helm stores it.
func helmSecret(ns, name string, version int, status string, config map[string]any) string {
	rec := map[string]any{"name": name, "namespace": ns, "version": version,
		"info":     map[string]any{"status": status, "last_deployed": time.Date(2026, 10, version, 9, 0, 0, 0, time.UTC), "description": "Upgrade complete", "notes": "Visit the shop."},
		"chart":    map[string]any{"metadata": map[string]any{"name": "postgresql", "version": "15.5." + string(rune('0'+version)), "appVersion": "17.0"}},
		"config":   config,
		"manifest": "apiVersion: v1\nkind: Secret\nmetadata:\n  name: shop-db\ndata:\n  password: c2VjcmV0\n---\napiVersion: apps/v1\nkind: StatefulSet\nmetadata:\n  name: shop-db\n"}
	raw, _ := json.Marshal(rec)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(raw)
	zw.Close()
	inner := base64.StdEncoding.EncodeToString(gz.Bytes())
	data := base64.StdEncoding.EncodeToString([]byte(inner))
	doc, _ := json.Marshal(map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "helm.sh/release.v1",
		"metadata": map[string]any{"name": "sh.helm.release.v1." + name + ".v" + string(rune('0'+version)), "namespace": ns, "labels": map[string]any{"owner": "helm", "name": name}},
		"data":     map[string]any{"release": data}})
	return string(doc)
}

// TestKubernetesApplications covers applications from the guided form:
// previews, the objects made, editing, inspecting, stacks, removal,
// restart and scale, webhooks and Helm releases.
func TestKubernetesApplications(t *testing.T) {
	f := newInfraFixture(t, "kubeapps", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"longhorn","annotations":{"storageclass.kubernetes.io/is-default-class":"true"}},"provisioner":"driver.longhorn.io","allowVolumeExpansion":true}`,
		`{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"uploads","namespace":"shop"},"spec":{"accessModes":["ReadWriteMany"],"resources":{"requests":{"storage":"5Gi"}}}}`,
		helmSecret("shop", "shop-db", 1, "superseded", map[string]any{"auth": map[string]any{"password": "hunter2"}}),
		helmSecret("shop", "shop-db", 2, "deployed", map[string]any{"auth": map[string]any{"password": "hunter3"}}),
	)
	cluster := f.addCluster("apps", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("app-dev", "viewer")
	operator := f.user("app-operator", "operator")
	viewer := f.user("app-viewer", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "app-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}

	spec := map[string]any{
		"name": "web", "kind": "Deployment", "image": "registry.example.com/shop/web:2.4", "replicas": 2, "stack": "storefront",
		"env":     []map[string]any{{"name": "MODE", "value": "production"}, {"name": "DB_PASSWORD", "from": "Secret", "source": "db", "key": "password"}},
		"envFrom": []map[string]any{{"from": "ConfigMap", "source": "web-config", "prefix": "WEB_"}},
		"ports":   []map[string]any{{"name": "http", "port": 8080}},
		"expose":  "ClusterIP",
		"ingress": map[string]any{"host": "shop.example.com", "tls": true},
		"volumes": []map[string]any{
			{"name": "data", "type": "claim", "size": "10Gi", "mountPath": "/var/lib/web"},
			{"name": "uploads", "type": "existing", "source": "uploads", "mountPath": "/uploads"},
			{"name": "tmp", "type": "scratch", "mountPath": "/tmp"},
		},
		"resources": map[string]any{"requestCpu": "100m", "limitMemory": "512Mi"},
		"health":    map[string]any{"path": "/healthz", "port": 8080},
	}
	// Validation and permissions.
	bad := map[string]any{"name": "Web", "kind": "Deployment", "image": "x"}
	f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": bad}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": map[string]any{"name": "d", "kind": "DaemonSet", "image": "x:1", "volumes": []map[string]any{{"name": "v", "type": "claim", "size": "1Gi", "mountPath": "/v"}}}}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": map[string]any{"name": "e", "kind": "Deployment", "image": "x:1", "expose": "ClusterIP"}}, 400)
	f.call(viewer, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": spec}, 403)

	// A preview stores nothing.
	var res struct {
		Changes []struct{ Kind, Name, Action string }
		Removed []struct{ Kind, Name string }
		Kept    []struct{ Kind, Name string }
	}
	f.decode(f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": spec, "dryRun": true}, 200), &res)
	if len(res.Changes) != 4 || res.Changes[0].Kind != "PersistentVolumeClaim" || res.Changes[0].Name != "web-data" || k.Get("apps/v1", "Deployment", "shop", "web") != nil {
		t.Fatalf("preview %+v", res)
	}
	f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": spec}, 200)
	f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": spec}, 409)
	dep := k.Get("apps/v1", "Deployment", "shop", "web")
	md := dep["metadata"].(map[string]any)
	tpl := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	ct := tpl["containers"].([]any)[0].(map[string]any)
	if md["labels"].(map[string]any)["app.kubernetes.io/part-of"] != "storefront" || md["annotations"].(map[string]any)["wemanageit.io/application-spec"] == nil ||
		ct["env"].([]any)[1].(map[string]any)["valueFrom"].(map[string]any)["secretKeyRef"].(map[string]any)["key"] != "password" ||
		ct["envFrom"].([]any)[0].(map[string]any)["prefix"] != "WEB_" || len(tpl["volumes"].([]any)) != 3 || ct["readinessProbe"] == nil {
		t.Fatalf("deployment %+v", dep)
	}
	if k.Get("v1", "PersistentVolumeClaim", "shop", "web-data") == nil || k.Get("v1", "Service", "shop", "web") == nil || k.Get("networking.k8s.io/v1", "Ingress", "shop", "web") == nil {
		t.Fatal("objects missing")
	}

	// Listed with its stack and URL, and inspected with its form.
	var apps []struct {
		Name, Stack, Kind string
		Editable          bool
		Services, URLs    []string
	}
	f.decode(f.call(dev, "GET", base+"/applications?namespace=shop", nil, 200), &apps)
	if len(apps) != 1 || apps[0].Stack != "storefront" || !apps[0].Editable || apps[0].Services[0] != "web" || apps[0].URLs[0] != "https://shop.example.com/" {
		t.Fatalf("apps %+v", apps)
	}
	var detail struct {
		Spec    *struct{ Image string }
		Objects []struct{ Kind, Name string }
	}
	f.decode(f.call(viewer, "GET", base+"/namespaces/shop/applications/web", nil, 200), &detail)
	if detail.Spec == nil || detail.Spec.Image != "registry.example.com/shop/web:2.4" || len(detail.Objects) != 4 {
		t.Fatalf("detail %+v", detail)
	}

	// Editing: the Ingress and the new claim go away; the claim is kept.
	delete(spec, "ingress")
	spec["volumes"] = []map[string]any{{"name": "tmp", "type": "scratch", "mountPath": "/tmp"}}
	spec["image"] = "registry.example.com/shop/web:2.5"
	f.decode(f.call(dev, "PUT", base+"/namespaces/shop/applications/web", map[string]any{"spec": spec}, 200), &res)
	if len(res.Removed) != 1 || res.Removed[0].Kind != "Ingress" || len(res.Kept) != 1 || res.Kept[0].Name != "web-data" {
		t.Fatalf("edit %+v", res)
	}
	if k.Get("networking.k8s.io/v1", "Ingress", "shop", "web") != nil || k.Get("v1", "PersistentVolumeClaim", "shop", "web-data") == nil {
		t.Fatal("edit did not remove the Ingress or kept no claim")
	}
	spec["kind"] = "StatefulSet"
	f.call(dev, "PUT", base+"/namespaces/shop/applications/web", map[string]any{"spec": spec}, 409)
	spec["kind"] = "Deployment"

	// A StatefulSet keeps one claim per replica.
	f.call(dev, "POST", base+"/namespaces/shop/applications", map[string]any{"spec": map[string]any{"name": "cache", "kind": "StatefulSet", "image": "redis:7", "replicas": 1, "stack": "storefront",
		"ports": []map[string]any{{"port": 6379}}, "expose": "ClusterIP", "volumes": []map[string]any{{"name": "data", "type": "claim", "size": "1Gi", "mountPath": "/data"}}}}, 200)
	sts := k.Get("apps/v1", "StatefulSet", "shop", "cache")["spec"].(map[string]any)
	if len(sts["volumeClaimTemplates"].([]any)) != 1 || sts["serviceName"] != "cache" || k.Get("v1", "PersistentVolumeClaim", "shop", "cache-data") != nil {
		t.Fatalf("statefulset %+v", sts)
	}

	// Restart and scale need the operator role.
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/restart", nil, 403)
	f.call(operator, "POST", base+"/namespaces/shop/workloads/Deployment/web/restart", nil, 200)
	f.call(operator, "POST", base+"/namespaces/shop/workloads/Deployment/web/scale", map[string]any{"replicas": 3}, 200)
	f.call(operator, "POST", base+"/namespaces/shop/workloads/Deployment/web/scale", map[string]any{"replicas": -1}, 400)
	f.call(operator, "POST", base+"/namespaces/shop/workloads/Deployment/web/explode", nil, 404)
	dep = k.Get("apps/v1", "Deployment", "shop", "web")
	if dep["spec"].(map[string]any)["replicas"].(float64) != 3 || dep["spec"].(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)["annotations"].(map[string]any)["kubectl.kubernetes.io/restartedAt"] == nil {
		t.Fatalf("operated %+v", dep["spec"])
	}

	// Webhooks: a restart and an image roll, with their tokens.
	var hook struct{ ID, Token, Path string }
	f.decode(f.call(dev, "POST", base+"/namespaces/shop/applications/web/webhooks", map[string]any{"action": "image"}, 200), &hook)
	deliver := func(token string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", f.srv.URL+hook.Path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Token", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out bytes.Buffer
		out.ReadFrom(res.Body)
		if res.StatusCode != want {
			t.Fatalf("deliver: %d %s", res.StatusCode, out.String())
		}
		return out.Bytes()
	}
	deliver("wmik_wrong", map[string]string{"image": "registry.example.com/shop/web:2.6"}, 404)
	deliver(hook.Token, map[string]string{"image": "registry.example.com/shop/web:2.6"}, 200)
	deliver(hook.Token, map[string]string{"image": "registry.example.com/shop/web:2.7"}, 429)
	if img := k.Get("apps/v1", "Deployment", "shop", "web")["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any); img["image"] != "registry.example.com/shop/web:2.6" || img["ports"] == nil {
		t.Fatalf("image roll %+v", img)
	}
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_webhooks SET last_used_at=now()-interval '1 minute'`)
	if msg := string(deliver(hook.Token, map[string]string{"image": "evil.example.com/miner:1"}, 409)); !strings.Contains(msg, "only rolls to new tags") {
		t.Fatal(msg)
	}
	var appDetail struct {
		Hooks []struct{ ID, Action, LastResult string }
	}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/applications/web", nil, 200), &appDetail)
	if len(appDetail.Hooks) != 1 || !strings.Contains(appDetail.Hooks[0].LastResult, "only rolls") {
		t.Fatalf("hooks %+v", appDetail.Hooks)
	}
	// A roll is a deployment, so deploy policies hold it.
	f.clusterPolicy("Pinned", "image-tag", "block", map[string]any{"environments": []string{cluster}}, "latest")
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_webhooks SET last_used_at=now()-interval '1 minute'`)
	if msg := string(deliver(hook.Token, map[string]string{"image": "registry.example.com/shop/web:latest"}, 409)); !strings.Contains(msg, "Blocked by deploy policy") {
		t.Fatal(msg)
	}
	f.call(dev, "DELETE", base+"/namespaces/shop/applications/web/webhooks/"+hook.ID, nil, 200)
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_webhooks SET last_used_at=NULL`)
	deliver(hook.Token, map[string]string{}, 404)

	// Helm releases, with values only for those who may read Secrets.
	var releases []struct {
		Name, Status, ChartVersion string
		Revision                   int
	}
	f.decode(f.call(dev, "GET", base+"/helm/releases", nil, 200), &releases)
	if len(releases) != 1 || releases[0].Revision != 2 || releases[0].Status != "deployed" || releases[0].ChartVersion != "15.5.2" {
		t.Fatalf("releases %+v", releases)
	}
	var rel struct {
		History      []struct{ Revision int }
		Values       string
		ValuesHidden bool
		Manifest     string
		Objects      []struct{ Kind, Name string }
		Notes        string
	}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/helm/releases/shop-db", nil, 200), &rel)
	if len(rel.History) != 2 || !rel.ValuesHidden || strings.Contains(rel.Values, "hunter3") || strings.Contains(rel.Manifest, "c2VjcmV0") || len(rel.Objects) != 2 || rel.Notes != "Visit the shop." {
		t.Fatalf("release for dev %+v", rel)
	}
	rel.Values = ""
	f.decode(f.call(f.admin, "GET", base+"/namespaces/shop/helm/releases/shop-db", nil, 200), &rel)
	if !strings.Contains(rel.Values, "hunter3") || !strings.Contains(rel.Manifest, "c2VjcmV0") {
		t.Fatalf("release for admin %+v", rel)
	}
	f.call(dev, "GET", base+"/namespaces/shop/helm/releases/missing", nil, 404)

	// Removing keeps claims unless asked; a stack goes in one step.
	var removed struct{ Removed, Kept []struct{ Kind, Name string } }
	f.decode(f.call(dev, "DELETE", base+"/namespaces/shop/applications/web", nil, 200), &removed)
	if len(removed.Removed) != 2 || len(removed.Kept) != 1 || k.Get("apps/v1", "Deployment", "shop", "web") != nil || k.Get("v1", "PersistentVolumeClaim", "shop", "web-data") == nil {
		t.Fatalf("removed %+v", removed)
	}
	f.call(dev, "DELETE", base+"/namespaces/shop/stacks/nothing", nil, 404)
	f.decode(f.call(dev, "DELETE", base+"/namespaces/shop/stacks/storefront?claims=true", nil, 200), &removed)
	if k.Get("apps/v1", "StatefulSet", "shop", "cache") != nil || k.Get("v1", "Service", "shop", "cache") != nil {
		t.Fatalf("stack removed %+v", removed)
	}
}
