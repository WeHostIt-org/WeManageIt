package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/kubernetes/kubefake"
)

// TestKubernetesMetrics covers node resources (capacity, requests, limits
// and usage), namespace usage, sampled history from the Metrics API and
// charts from Prometheus.
func TestKubernetesMetrics(t *testing.T) {
	f := newInfraFixture(t, "kubemetrics", nil)
	k := newKubeAPI(f)
	k.AddResource(kubefake.Resource{Group: "metrics.k8s.io", Version: "v1beta1", Name: "nodes", Kind: "NodeMetrics"})
	k.AddResource(kubefake.Resource{Group: "metrics.k8s.io", Version: "v1beta1", Name: "pods", Kind: "PodMetrics", Namespaced: true})
	k.PutJSON(
		`{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-2"},"spec":{"unschedulable":true,"taints":[{"key":"dedicated","value":"db","effect":"NoSchedule"}]},"status":{"capacity":{"cpu":"2","memory":"4Gi","pods":"110"},"allocatable":{"cpu":"2","memory":"4Gi","pods":"110"},"conditions":[{"type":"Ready","status":"True"},{"type":"MemoryPressure","status":"True"}]}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"web-1","namespace":"shop"},"spec":{"nodeName":"node-1","containers":[{"name":"web","resources":{"requests":{"cpu":"250m","memory":"256Mi"},"limits":{"cpu":"1","memory":"512Mi"}}}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"db-0","namespace":"default"},"spec":{"nodeName":"node-2","containers":[{"name":"db","resources":{"requests":{"cpu":"500m","memory":"1Gi"}}}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"done","namespace":"shop"},"spec":{"nodeName":"node-1","containers":[{"name":"x","resources":{"requests":{"cpu":"2"}}}]},"status":{"phase":"Succeeded"}}`,
		`{"apiVersion":"metrics.k8s.io/v1beta1","kind":"NodeMetrics","metadata":{"name":"node-1"},"usage":{"cpu":"1200m","memory":"3Gi"}}`,
		`{"apiVersion":"metrics.k8s.io/v1beta1","kind":"NodeMetrics","metadata":{"name":"node-2"},"usage":{"cpu":"300m","memory":"1Gi"}}`,
		`{"apiVersion":"metrics.k8s.io/v1beta1","kind":"PodMetrics","metadata":{"name":"web-1","namespace":"shop"},"containers":[{"name":"web","usage":{"cpu":"180m","memory":"200Mi"}}]}`,
	)
	cluster := f.addCluster("metrics", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("metrics-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "metrics-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "version": m.Settings.Version}, 200)

	var res struct {
		Metrics string
		Nodes   []struct {
			Name                      string
			Ready, Unschedulable      bool
			Conditions, Taints        []string
			CPU, RequestCPU, LimitCPU float64
			Memory, RequestMemory     int64
			Pods, PodLimit            int
			UsageCPU                  *float64
			UsageMemory               *int64
		}
		Namespaces []struct {
			Name       string
			Pods       int
			RequestCPU float64
			UsageCPU   *float64
		}
	}
	f.decode(f.call(f.admin, "GET", base+"/resources", nil, 200), &res)
	if res.Metrics != "metrics-server" || len(res.Nodes) != 2 {
		t.Fatalf("resources %+v", res)
	}
	n1, n2 := res.Nodes[0], res.Nodes[1]
	if n1.CPU != 3.8 || n1.RequestCPU != 0.25 || n1.LimitCPU != 1 || n1.Pods != 1 || *n1.UsageCPU != 1.2 || *n1.UsageMemory != 3<<30 {
		t.Fatalf("node-1 %+v", n1)
	}
	if !n2.Unschedulable || n2.Conditions[0] != "MemoryPressure" || n2.Taints[0] != "dedicated=db:NoSchedule" || n2.PodLimit != 110 || n2.RequestMemory != 1<<30 {
		t.Fatalf("node-2 %+v", n2)
	}
	if len(res.Namespaces) != 2 || res.Namespaces[1].Name != "shop" || res.Namespaces[1].Pods != 1 || *res.Namespaces[1].UsageCPU != 0.18 {
		t.Fatalf("namespaces %+v", res.Namespaces)
	}
	// People with only namespace roles see their namespaces' usage.
	res.Namespaces = nil
	f.decode(f.call(dev, "GET", base+"/resources", nil, 200), &res)
	if len(res.Namespaces) != 1 || res.Namespaces[0].Name != "shop" {
		t.Fatalf("dev namespaces %+v", res.Namespaces)
	}

	// The loop samples the Metrics API; charts read the samples.
	f.app.Kubernetes.SampleEvery = time.Millisecond
	f.app.Kubernetes.Start(f.ctx)
	deadline := time.Now().Add(30 * time.Second)
	var samples int
	for time.Now().Before(deadline) && samples < 4 {
		f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM kube_metrics`).Scan(&samples)
		time.Sleep(100 * time.Millisecond)
	}
	if samples < 4 {
		t.Fatalf("samples %d", samples)
	}
	type series struct {
		Source   string
		CPU      []struct{ Value *float64 }
		Memory   []struct{ Value *float64 }
		CPUMax   float64
		MemMax   int64 `json:"memoryMax"`
		Problems []string
	}
	var s series
	f.decode(f.call(f.admin, "GET", base+"/metrics?scope=cluster&range=1h", nil, 200), &s)
	if s.Source != "metrics-server" || len(s.CPU) != 1 || *s.CPU[0].Value != 1.5 || s.CPUMax != 5.8 {
		t.Fatalf("cluster series %+v", s)
	}
	f.call(f.admin, "GET", base+"/metrics?scope=cluster&range=2y", nil, 400)
	f.call(dev, "GET", base+"/metrics?scope=cluster", nil, 403)
	f.call(dev, "GET", base+"/metrics?scope=namespace&name=default", nil, 403)
	s = series{}
	f.decode(f.call(dev, "GET", base+"/metrics?scope=namespace&name=shop&range=6h", nil, 200), &s)
	if len(s.CPU) != 1 || *s.CPU[0].Value != 0.18 {
		t.Fatalf("namespace series %+v", s)
	}
	s = series{}
	f.decode(f.call(dev, "GET", base+"/metrics?scope=pod&name=shop/web-1", nil, 200), &s)
	if len(s.CPU) != 0 || !strings.Contains(s.Problems[0], "needs Prometheus") {
		t.Fatalf("pod series without Prometheus %+v", s)
	}

	// Prometheus answers charts once connected.
	var mu sync.Mutex
	queries := []string{}
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer prom-token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"status":"error","error":"unauthorized"}`)
			return
		}
		mu.Lock()
		queries = append(queries, r.URL.Query().Get("query"))
		mu.Unlock()
		now := time.Now().Unix()
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[%d,"0.5"],[%d,"NaN"],[%d,"0.7"]]}]}}`, now-120, now-60, now)
	}))
	t.Cleanup(prom.Close)
	f.call(dev, "PUT", base+"/prometheus", map[string]any{"url": prom.URL}, 403)
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": "ftp://x"}, 400)
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": prom.URL, "token": "wrong"}, 502)
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": prom.URL, "token": "prom-token"}, 200)
	s = series{}
	f.decode(f.call(dev, "GET", base+"/metrics?scope=pod&name=shop/web-1&range=24h", nil, 200), &s)
	if s.Source != "prometheus" || len(s.CPU) != 3 || s.CPU[1].Value != nil || *s.CPU[2].Value != 0.7 {
		t.Fatalf("prometheus series %+v", s)
	}
	mu.Lock()
	last := queries[len(queries)-2]
	mu.Unlock()
	if !strings.Contains(last, `namespace="shop",pod="web-1"`) || !strings.Contains(last, "container_cpu_usage_seconds_total") {
		t.Fatalf("query %s", last)
	}
	raw := f.call(f.admin, "GET", base+"/resources", nil, 200)
	if !strings.Contains(string(raw), `"hasToken":true`) || strings.Contains(string(raw), "prom-token") {
		t.Fatalf("prometheus setting %s", raw)
	}
	// The stored token stays with its host (security record 17, M-14): the
	// same address keeps it, a new one does not receive it, and cloud
	// metadata is never Prometheus.
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": prom.URL}, 200)
	var seen []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	t.Cleanup(other.Close)
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": other.URL}, 200)
	mu.Lock()
	if len(seen) == 0 || strings.Contains(strings.Join(seen, ","), "prom-token") {
		t.Fatalf("stored token sent to a new host: %v", seen)
	}
	mu.Unlock()
	raw = f.call(f.admin, "GET", base+"/resources", nil, 200)
	if strings.Contains(string(raw), `"hasToken":true`) {
		t.Fatalf("token kept for a new host: %s", raw)
	}
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": "http://169.254.169.254/", "token": "x"}, 502)
	// An empty address removes it, with the history kept.
	f.call(f.admin, "PUT", base+"/prometheus", map[string]any{"url": ""}, 200)
	s = series{}
	f.decode(f.call(f.admin, "GET", base+"/metrics?scope=node&name=node-1", nil, 200), &s)
	if s.Source != "metrics-server" || s.CPUMax != 3.8 || len(s.CPU) != 1 {
		t.Fatalf("node series %+v", s)
	}
}
