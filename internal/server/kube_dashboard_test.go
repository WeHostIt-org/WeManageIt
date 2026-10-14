package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestKubernetesDashboard covers the cluster-wide overviews: workload and
// application rollout health (with Jobs and CronJobs), Services with ready
// endpoints, Ingresses, ConfigMaps and Secrets without values, and volumes.
func TestKubernetesDashboard(t *testing.T) {
	f := newInfraFixture(t, "kubedash", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop","labels":{"app.kubernetes.io/part-of":"storefront"}},"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"image":"shop/web:2"}]}}},"status":{"readyReplicas":1,"updatedReplicas":2,"availableReplicas":1}}`,
		`{"apiVersion":"apps/v1","kind":"StatefulSet","metadata":{"name":"db","namespace":"shop","labels":{"app.kubernetes.io/part-of":"storefront"}},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"db"}},"template":{"spec":{"containers":[{"image":"postgres:17"}]}}},"status":{"readyReplicas":1,"updatedReplicas":1,"availableReplicas":1}}`,
		`{"apiVersion":"apps/v1","kind":"DaemonSet","metadata":{"name":"agent","namespace":"kube-system"},"spec":{"selector":{"matchLabels":{"app":"agent"}},"template":{"spec":{"containers":[{"image":"agent:1"}]}}},"status":{"desiredNumberScheduled":1,"numberReady":1,"updatedNumberScheduled":1,"numberAvailable":1}}`,
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"idle","namespace":"default"},"spec":{"replicas":0,"selector":{"matchLabels":{"app":"idle"}},"template":{"spec":{"containers":[{"image":"idle:1"}]}}}}`,
		`{"apiVersion":"batch/v1","kind":"Job","metadata":{"name":"migrate","namespace":"shop"},"spec":{"completions":1,"template":{"spec":{"containers":[{"image":"shop/migrate:2"}]}}},"status":{"failed":3,"conditions":[{"type":"Failed","status":"True","reason":"BackoffLimitExceeded","message":"Job has reached the specified backoff limit"}]}}`,
		`{"apiVersion":"batch/v1","kind":"CronJob","metadata":{"name":"report","namespace":"shop"},"spec":{"schedule":"0 3 * * *","jobTemplate":{"spec":{"template":{"spec":{"containers":[{"image":"shop/report:1"}]}}}}},"status":{"lastScheduleTime":"2026-10-13T03:00:00Z","lastSuccessfulTime":"2026-10-13T03:01:00Z"}}`,
		`{"apiVersion":"batch/v1","kind":"Job","metadata":{"name":"report-29","namespace":"shop","labels":{"job-name":"report-29"},"ownerReferences":[{"kind":"CronJob","name":"report","controller":true}]},"spec":{"completions":1,"template":{"spec":{"containers":[{"image":"shop/report:1"}]}}},"status":{"succeeded":1}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"report-29-x","namespace":"shop","labels":{"job-name":"report-29"}},"spec":{"containers":[{"name":"report","image":"shop/report:1"}]},"status":{"phase":"Succeeded"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"db-0","namespace":"shop","labels":{"app":"db"}},"spec":{"containers":[{"name":"db","image":"postgres:17"}],"volumes":[{"name":"data","persistentVolumeClaim":{"claimName":"data-db-0"}}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Service","metadata":{"name":"web","namespace":"shop"},"spec":{"type":"LoadBalancer","clusterIP":"10.0.0.9","selector":{"app":"web"},"ports":[{"port":80,"protocol":"TCP","nodePort":30080}]},"status":{"loadBalancer":{"ingress":[{"ip":"203.0.113.7"}]}}}`,
		`{"apiVersion":"v1","kind":"Service","metadata":{"name":"db","namespace":"shop"},"spec":{"type":"ClusterIP","clusterIP":"10.0.0.10","selector":{"app":"db"},"ports":[{"port":5432,"protocol":"TCP"}]}}`,
		`{"apiVersion":"discovery.k8s.io/v1","kind":"EndpointSlice","metadata":{"name":"web-abc","namespace":"shop","labels":{"kubernetes.io/service-name":"web"}},"endpoints":[{"conditions":{"ready":true}},{"conditions":{"ready":false}}]}`,
		`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"web","namespace":"shop"},"spec":{"ingressClassName":"nginx","tls":[{"hosts":["shop.example.com"]}],"rules":[{"host":"shop.example.com","http":{"paths":[{"path":"/","backend":{"service":{"name":"web","port":{"number":80}}}}]}}]},"status":{"loadBalancer":{"ingress":[{"hostname":"lb.example.com"}]}}}`,
		`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"web-config","namespace":"shop"},"data":{"LOG_LEVEL":"debug","site.conf":"server {}"}}`,
		`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"db-credentials","namespace":"shop"},"type":"Opaque","data":{"password":"c3VwZXItc2VjcmV0"}}`,
		`{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"data-db-0","namespace":"shop"},"spec":{"storageClassName":"longhorn","accessModes":["ReadWriteOnce"],"volumeName":"pv-1","resources":{"requests":{"storage":"10Gi"}}},"status":{"phase":"Bound","capacity":{"storage":"10Gi"}}}`,
		`{"apiVersion":"v1","kind":"PersistentVolume","metadata":{"name":"pv-1"},"spec":{"capacity":{"storage":"10Gi"},"storageClassName":"longhorn","accessModes":["ReadWriteOnce"],"persistentVolumeReclaimPolicy":"Delete","claimRef":{"namespace":"shop","name":"data-db-0"}},"status":{"phase":"Bound"}}`,
		`{"apiVersion":"v1","kind":"PersistentVolume","metadata":{"name":"pv-free"},"spec":{"capacity":{"storage":"5Gi"}},"status":{"phase":"Available"}}`,
	)
	cluster := f.addCluster("dash", k)
	viewer := f.user("dash-viewer", "viewer")
	base := "/api/environments/" + cluster + "/kubernetes/"

	var wl struct {
		Workloads []struct {
			Kind, Name, Namespace, State, App, Schedule string
			Problems                                    []string
		}
		Health struct{ Healthy, Progressing, Failing, Idle int }
		Apps   []struct {
			Name, State string
			Workloads   []string
		}
		Missing []string
	}
	f.decode(f.call(viewer, "GET", base+"workloads", nil, 200), &wl)
	states := map[string]string{}
	for _, w := range wl.Workloads {
		states[w.Kind+"/"+w.Name] = w.State
	}
	if len(wl.Workloads) != 6 || states["Deployment/web"] != "progressing" || states["StatefulSet/db"] != "healthy" || states["DaemonSet/agent"] != "healthy" ||
		states["Deployment/idle"] != "idle" || states["Job/migrate"] != "failing" || states["CronJob/report"] != "healthy" || states["Job/report-29"] != "" {
		t.Fatalf("workloads %+v", wl.Workloads)
	}
	if wl.Health.Healthy != 3 || wl.Health.Progressing != 1 || wl.Health.Failing != 1 || wl.Health.Idle != 1 || len(wl.Missing) != 0 {
		t.Fatalf("health %+v missing %v", wl.Health, wl.Missing)
	}
	if len(wl.Apps) != 1 || wl.Apps[0].Name != "storefront" || wl.Apps[0].State != "progressing" || len(wl.Apps[0].Workloads) != 2 {
		t.Fatalf("apps %+v", wl.Apps)
	}
	f.decode(f.call(viewer, "GET", base+"workloads?namespace=default", nil, 200), &wl)
	if len(wl.Workloads) != 1 || wl.Workloads[0].Name != "idle" {
		t.Fatalf("filtered %+v", wl.Workloads)
	}
	f.call(viewer, "GET", base+"workloads?namespace=Bad_NS", nil, 400)

	// A CronJob's detail lists its runs and their pods.
	var cron struct {
		Workload struct{ Schedule, State string }
		Jobs     []struct{ Name, State string }
		Pods     []struct{ Name string }
	}
	f.decode(f.call(viewer, "GET", base+"namespaces/shop/workloads/CronJob/report", nil, 200), &cron)
	if cron.Workload.Schedule != "0 3 * * *" || len(cron.Jobs) != 1 || cron.Jobs[0].State != "healthy" || len(cron.Pods) != 1 || cron.Pods[0].Name != "report-29-x" {
		t.Fatalf("cron %+v", cron)
	}
	var job struct {
		Workload struct {
			State    string
			Problems []string
		}
	}
	f.decode(f.call(viewer, "GET", base+"namespaces/shop/workloads/Job/migrate", nil, 200), &job)
	if job.Workload.State != "failing" || !strings.Contains(job.Workload.Problems[0], "BackoffLimitExceeded") {
		t.Fatalf("job %+v", job)
	}

	var services []struct {
		Name, Type, ClusterIP string
		External              []string
		Endpoints             *int
	}
	f.decode(f.call(viewer, "GET", base+"services?namespace=shop", nil, 200), &services)
	if len(services) != 2 || services[1].Name != "web" || services[1].External[0] != "203.0.113.7" || *services[1].Endpoints != 1 || *services[0].Endpoints != 0 {
		t.Fatalf("services %+v", services)
	}
	var ingresses []struct {
		Name, Class string
		TLS         []string
		Addresses   []string
		Paths       []struct{ Host, Path, Service, Port string }
	}
	f.decode(f.call(viewer, "GET", base+"ingresses", nil, 200), &ingresses)
	if len(ingresses) != 1 || ingresses[0].Class != "nginx" || ingresses[0].TLS[0] != "shop.example.com" || ingresses[0].Addresses[0] != "lb.example.com" || ingresses[0].Paths[0].Service != "web" || ingresses[0].Paths[0].Port != "80" {
		t.Fatalf("ingresses %+v", ingresses)
	}
	raw := f.call(viewer, "GET", base+"configmaps", nil, 200)
	if strings.Contains(string(raw), "debug") || !strings.Contains(string(raw), `"keys":["LOG_LEVEL","site.conf"]`) {
		t.Fatalf("configmaps %s", raw)
	}
	raw = f.call(viewer, "GET", base+"secrets?namespace=shop", nil, 200)
	if strings.Contains(string(raw), "c3VwZXIt") || !strings.Contains(string(raw), `"keys":["password"]`) || !strings.Contains(string(raw), `"type":"Opaque"`) {
		t.Fatalf("secrets %s", raw)
	}
	var storage struct {
		Claims []struct {
			Name, Volume, Requested string
			UsedBy                  []string
		}
		Volumes []struct{ Name, Claim, ReclaimPolicy string }
	}
	f.decode(f.call(viewer, "GET", base+"storage", nil, 200), &storage)
	if len(storage.Claims) != 1 || storage.Claims[0].UsedBy[0] != "db-0" || storage.Claims[0].Volume != "pv-1" || len(storage.Volumes) != 2 || storage.Volumes[0].Claim != "shop/data-db-0" {
		t.Fatalf("storage %+v", storage)
	}
	f.decode(f.call(viewer, "GET", base+"storage?namespace=shop", nil, 200), &storage)
	if len(storage.Volumes) != 1 {
		t.Fatalf("filtered volumes %+v", storage.Volumes)
	}
	// Kinds the connection cannot list are named, not fatal.
	k.Deny = func(r *http.Request) string {
		if strings.Contains(r.URL.Path, "cronjobs") {
			return "cronjobs is forbidden"
		}
		return ""
	}
	f.decode(f.call(viewer, "GET", base+"workloads", nil, 200), &wl)
	if len(wl.Missing) != 1 || wl.Missing[0] != "CronJob" {
		t.Fatalf("missing %v", wl.Missing)
	}
}
