package server

import (
	"strings"
	"testing"
)

// TestKubernetesConfigMaps covers ConfigMaps from forms and YAML, editing
// them, where they are used, attaching them to workloads as variables and
// files, deleting them, and the manifest checks shared by every apply.
func TestKubernetesConfigMaps(t *testing.T) {
	f := newInfraFixture(t, "kubecm", nil)
	k := newKubeAPI(f)
	k.PutJSON(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop"},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"web"}},"template":{"metadata":{"labels":{"app":"web"}},"spec":{"containers":[{"name":"web","image":"web:1"},{"name":"sidecar","image":"proxy:1"}]}}}}`,
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"chart","namespace":"shop","labels":{"app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-name":"chart"}},"spec":{"selector":{"matchLabels":{"app":"chart"}},"template":{"spec":{"containers":[{"name":"c","image":"c:1"}]}}}}`)
	cluster := f.addCluster("cm", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	viewer := f.user("cm-viewer", "viewer")

	// Form: validation, permission and creation.
	f.call(viewer, "POST", base+"/namespaces/shop/configmaps", map[string]any{"name": "web-config", "data": map[string]string{"A": "1"}}, 403)
	f.call(f.admin, "POST", base+"/namespaces/shop/configmaps", map[string]any{"name": "Web", "data": map[string]string{}}, 400)
	f.call(f.admin, "POST", base+"/namespaces/shop/configmaps", map[string]any{"name": "web-config", "data": map[string]string{"bad key": "1"}}, 400)
	f.call(f.admin, "POST", base+"/namespaces/shop/configmaps", map[string]any{"name": "web-config", "data": map[string]string{"LOG_LEVEL": "info", "site.conf": "server {}"}, "labels": map[string]string{"app": "web"}}, 200)
	f.call(f.admin, "POST", base+"/namespaces/shop/configmaps", map[string]any{"name": "web-config", "data": map[string]string{}}, 409)
	cm := k.Get("v1", "ConfigMap", "shop", "web-config")
	if cm["data"].(map[string]any)["LOG_LEVEL"] != "info" {
		t.Fatalf("configmap %+v", cm)
	}

	// YAML: dry run first, then apply, with before and after.
	manifest := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: worker-config\ndata:\n  QUEUE: jobs\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: web-config\n  namespace: shop\ndata:\n  LOG_LEVEL: debug\n"
	var res struct {
		DryRun  bool
		Changes []struct{ Kind, Name, Namespace, Action, Before, After string }
	}
	f.decode(f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": manifest, "namespace": "shop", "dryRun": true}, 200), &res)
	if !res.DryRun || len(res.Changes) != 2 || res.Changes[0].Action != "create" || res.Changes[1].Action != "update" || !strings.Contains(res.Changes[1].Before, "LOG_LEVEL: info") || !strings.Contains(res.Changes[1].After, "LOG_LEVEL: debug") {
		t.Fatalf("dry run %+v", res)
	}
	if k.Get("v1", "ConfigMap", "shop", "worker-config") != nil {
		t.Fatal("dry run created the ConfigMap")
	}
	f.decode(f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": manifest, "namespace": "shop"}, 200), &res)
	if k.Get("v1", "ConfigMap", "shop", "worker-config") == nil || k.Get("v1", "ConfigMap", "shop", "web-config")["data"].(map[string]any)["LOG_LEVEL"] != "debug" {
		t.Fatal("apply did not store")
	}
	for _, bad := range []string{"", "kind: ConfigMap\nmetadata: {name: x}\n", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: Bad_Name}\n", "a: [unclosed"} {
		f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": bad}, 400)
	}
	// Viewers may not apply; cluster objects need a cluster administrator.
	f.call(viewer, "POST", base+"/apply", map[string]any{"yaml": manifest, "namespace": "shop"}, 403)
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "cm-viewer" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}
	f.call(viewer, "POST", base+"/apply", map[string]any{"yaml": "apiVersion: v1\nkind: Namespace\nmetadata: {name: sneaky}\n"}, 403)
	f.call(viewer, "POST", base+"/apply", map[string]any{"yaml": "apiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding\nmetadata: {name: me, namespace: shop}\nroleRef: {kind: ClusterRole, name: admin, apiGroup: rbac.authorization.k8s.io}\n"}, 403)
	f.call(viewer, "POST", base+"/apply", map[string]any{"yaml": manifest, "namespace": "default"}, 403)
	f.call(viewer, "POST", base+"/apply", map[string]any{"yaml": manifest, "namespace": "shop"}, 200)

	// Detail with values and users; editing keeps other keys.
	var detail struct {
		Data      map[string]string
		Version   string `json:"resourceVersion"`
		YAML      string
		UsedBy    []struct{ Kind, Name, How string }
		CanEdit   bool
		Hidden    bool
		Immutable bool
	}
	f.decode(f.call(viewer, "GET", base+"/namespaces/shop/configmaps/web-config", nil, 200), &detail)
	if detail.Data["site.conf"] != "server {}" || !detail.CanEdit || detail.Hidden || len(detail.UsedBy) != 0 || !strings.Contains(detail.YAML, "kind: ConfigMap") {
		t.Fatalf("detail %+v", detail)
	}
	f.call(viewer, "PATCH", base+"/namespaces/shop/configmaps/web-config", map[string]any{"set": map[string]string{"NEW": "1"}, "remove": []string{"site.conf"}, "resourceVersion": "1"}, 409)
	f.call(viewer, "PATCH", base+"/namespaces/shop/configmaps/web-config", map[string]any{"set": map[string]string{"NEW": "1"}, "remove": []string{"site.conf"}, "resourceVersion": detail.Version}, 200)
	data := k.Get("v1", "ConfigMap", "shop", "web-config")["data"].(map[string]any)
	if data["NEW"] != "1" || data["site.conf"] != nil || data["LOG_LEVEL"] != "debug" {
		t.Fatalf("edited %+v", data)
	}

	// Attaching as variables and files rolls the workload's template.
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "ConfigMap", "name": "missing", "as": "env"}, 400)
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "ConfigMap", "name": "web-config", "as": "files", "mountPath": "relative"}, 400)
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "ConfigMap", "name": "web-config", "as": "env", "prefix": "WEB_", "container": "web"}, 200)
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "ConfigMap", "name": "web-config", "as": "env", "container": "web"}, 409)
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "ConfigMap", "name": "worker-config", "as": "keys", "keys": map[string]string{"QUEUE": "JOB_QUEUE"}, "container": "sidecar"}, 200)
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/web/attach", map[string]any{"source": "ConfigMap", "name": "web-config", "as": "files", "mountPath": "/etc/web"}, 200)
	f.call(viewer, "POST", base+"/namespaces/shop/workloads/Deployment/chart/attach", map[string]any{"source": "ConfigMap", "name": "web-config", "as": "env"}, 409)
	dep := k.Get("apps/v1", "Deployment", "shop", "web")
	spec := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	web, sidecar := spec["containers"].([]any)[0].(map[string]any), spec["containers"].([]any)[1].(map[string]any)
	if web["envFrom"].([]any)[0].(map[string]any)["prefix"] != "WEB_" || sidecar["env"].([]any)[0].(map[string]any)["name"] != "JOB_QUEUE" ||
		len(web["volumeMounts"].([]any)) != 1 || len(sidecar["volumeMounts"].([]any)) != 1 || spec["volumes"].([]any)[0].(map[string]any)["configMap"].(map[string]any)["name"] != "web-config" {
		t.Fatalf("template %+v", spec)
	}
	f.decode(f.call(viewer, "GET", base+"/namespaces/shop/configmaps/web-config", nil, 200), &detail)
	if len(detail.UsedBy) != 2 || detail.UsedBy[0].How != "env" || detail.UsedBy[1].How != "files" {
		t.Fatalf("used by %+v", detail.UsedBy)
	}

	// Objects as YAML, and deletion.
	var view struct {
		YAML    string
		Manager string
	}
	f.decode(f.call(viewer, "GET", base+"/namespaces/shop/objects/Deployment/chart", nil, 200), &view)
	if view.Manager != "Helm release chart" || strings.Contains(view.YAML, "resourceVersion") {
		t.Fatalf("view %+v", view)
	}
	f.call(viewer, "GET", base+"/namespaces/shop/objects/Widget/x", nil, 400)
	f.call(viewer, "DELETE", base+"/namespaces/shop/objects/Deployment/chart", nil, 409)
	f.call(viewer, "DELETE", base+"/namespaces/shop/objects/ConfigMap/worker-config", nil, 200)
	f.call(viewer, "GET", base+"/namespaces/shop/configmaps/worker-config", nil, 404)
	f.call(viewer, "DELETE", base+"/namespaces/default/objects/ConfigMap/x", nil, 403)
}
