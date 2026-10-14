package server

import (
	"strings"
	"testing"
)

// TestKubernetesStorage covers storage classes and their capabilities,
// the cluster's storage rules, claims with sizing and expansion, storage
// overcommit and attaching claims to workloads.
func TestKubernetesStorage(t *testing.T) {
	f := newInfraFixture(t, "kubestorage", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"longhorn","annotations":{"storageclass.kubernetes.io/is-default-class":"true"}},"provisioner":"driver.longhorn.io","allowVolumeExpansion":true}`,
		`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"local-path"},"provisioner":"rancher.io/local-path","volumeBindingMode":"WaitForFirstConsumer"}`,
		`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"mystery"},"provisioner":"example.com/csi"}`,
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop"},"spec":{"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"name":"web","image":"web:1"}]}}}}`,
	)
	cluster := f.addCluster("storage", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("st-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "st-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}

	var classes []struct {
		Name, Provisioner                       string
		Default, Expansion, ModesKnown, Enabled bool
		AccessModes                             []string
		Claimed                                 int64
	}
	f.decode(f.call(dev, "GET", base+"/storageclasses", nil, 200), &classes)
	if len(classes) != 3 || classes[0].Name != "local-path" || classes[0].Expansion || strings.Join(classes[1].AccessModes, ",") != "ReadWriteOnce,ReadWriteMany,ReadWriteOncePod" || !classes[1].Default || classes[2].ModesKnown {
		t.Fatalf("classes %+v", classes)
	}

	// Claims: validation, capabilities and creation.
	f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "data", "size": "lots"}, 400)
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "shared", "storageClass": "local-path", "size": "5Gi", "accessModes": []string{"ReadWriteMany"}}, 409)); !strings.Contains(msg, "does not support ReadWriteMany") {
		t.Fatal(msg)
	}
	f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "data", "size": "10Gi"}, 200)
	f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "cache", "storageClass": "local-path", "size": "1Gi"}, 200)
	if k.Get("v1", "PersistentVolumeClaim", "shop", "data")["spec"].(map[string]any)["resources"].(map[string]any)["requests"].(map[string]any)["storage"] != "10Gi" {
		t.Fatal("claim not created")
	}

	// Resizing respects expansion and never shrinks.
	f.call(dev, "PUT", base+"/namespaces/shop/claims/data/size", map[string]any{"size": "20Gi"}, 200)
	if msg := string(f.call(dev, "PUT", base+"/namespaces/shop/claims/data/size", map[string]any{"size": "5Gi"}, 409)); !strings.Contains(msg, "cannot shrink") {
		t.Fatal(msg)
	}
	if msg := string(f.call(dev, "PUT", base+"/namespaces/shop/claims/cache/size", map[string]any{"size": "2Gi"}, 409)); !strings.Contains(msg, "does not allow volume expansion") {
		t.Fatal(msg)
	}

	// Rules: a disabled class, a maximum size, capacity and overcommit.
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"storageClasses": map[string]any{"longhorn": map[string]any{"accessModes": []string{"ReadWriteSometimes"}}}, "version": m.Settings.Version}, 400)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"overcommitLimit": 1, "storageClasses": map[string]any{
		"local-path": map[string]any{"disabled": true},
		"longhorn":   map[string]any{"maxSize": "50Gi", "capacity": "100Gi"},
		"mystery":    map[string]any{"accessModes": []string{"ReadWriteOnce", "ReadWriteMany"}},
	}, "version": m.Settings.Version}, 200)
	f.decode(f.call(dev, "GET", base+"/storageclasses", nil, 200), &classes)
	if len(classes) != 2 || classes[0].Name != "longhorn" || classes[0].Claimed != 20<<30 || !classes[1].ModesKnown {
		t.Fatalf("classes after rules %+v", classes)
	}
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "more", "storageClass": "local-path", "size": "1Gi"}, 409)); !strings.Contains(msg, "not offered") {
		t.Fatal(msg)
	}
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "huge", "size": "60Gi"}, 409)); !strings.Contains(msg, "larger than the 50Gi") {
		t.Fatal(msg)
	}
	f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "logs", "size": "50Gi"}, 200)
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "extra", "size": "40Gi"}, 409)); !strings.Contains(msg, "add up to 110.0 GiB") {
		t.Fatal(msg)
	}
	f.call(dev, "POST", base+"/namespaces/shop/claims", map[string]any{"name": "shared", "storageClass": "mystery", "size": "1Gi", "accessModes": []string{"ReadWriteMany"}}, 200)
	// StatefulSet templates are checked too, through YAML.
	sts := "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: db, namespace: shop}\nspec:\n  selector: {matchLabels: {app: db}}\n  template: {spec: {containers: [{name: db, image: 'postgres:17'}]}}\n  volumeClaimTemplates:\n  - metadata: {name: data}\n    spec: {storageClassName: local-path, accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}\n"
	f.call(dev, "POST", base+"/apply", map[string]any{"yaml": sts}, 409)
	// Administrators may still use a disabled class.
	f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": sts}, 200)

	// Attaching and detaching.
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/claims", map[string]any{"claim": "missing", "mountPath": "/data"}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/claims", map[string]any{"claim": "data", "mountPath": "data"}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/claims", map[string]any{"claim": "data", "mountPath": "/var/lib/web"}, 200)
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/claims", map[string]any{"claim": "data", "mountPath": "/var/lib/web"}, 409)
	f.call(dev, "POST", base+"/namespaces/shop/workloads/Deployment/web/claims", map[string]any{"claim": "data", "mountPath": "/backup", "readOnly": true, "subPath": "snapshots"}, 200)
	spec := k.Get("apps/v1", "Deployment", "shop", "web")["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if len(spec["volumes"].([]any)) != 1 || len(spec["containers"].([]any)[0].(map[string]any)["volumeMounts"].([]any)) != 2 {
		t.Fatalf("attached %+v", spec)
	}
	f.call(dev, "DELETE", base+"/namespaces/shop/workloads/Deployment/web/claims/cache", nil, 404)
	f.call(dev, "DELETE", base+"/namespaces/shop/workloads/Deployment/web/claims/data", nil, 200)
	spec = k.Get("apps/v1", "Deployment", "shop", "web")["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if len(spec["volumes"].([]any)) != 0 || len(spec["containers"].([]any)[0].(map[string]any)["volumeMounts"].([]any)) != 0 || k.Get("v1", "PersistentVolumeClaim", "shop", "data") == nil {
		t.Fatalf("detached %+v", spec)
	}
}
