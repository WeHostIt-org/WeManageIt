package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestConnectionMethods covers Kubernetes environments (kubeconfig import and
// token connections) and the listing of asynchronous agents.
func TestConnectionMethods(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cluster-token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"kind":"Status","message":"Unauthorized"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.30.4","platform":"linux/arm64"}`)
		case "/api/v1/nodes":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"b-worker","labels":{"node-role.kubernetes.io/worker":""}},"status":{"capacity":{"cpu":"3800m","memory":"4Gi"},"conditions":[{"type":"Ready","status":"False"}],"nodeInfo":{"kubeletVersion":"v1.30.4"}}},{"metadata":{"name":"a-control","labels":{"node-role.kubernetes.io/control-plane":""}},"status":{"capacity":{"cpu":"2","memory":"2Gi"},"conditions":[{"type":"Ready","status":"True"}],"nodeInfo":{"kubeletVersion":"v1.30.4"}}}]}`)
		case "/api/v1/namespaces":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"kube-system"}},{"metadata":{"name":"default"}}]}`)
		case "/api/v1/pods":
			fmt.Fprint(w, `{"metadata":{"continue":"more"},"items":[{"status":{"phase":"Running"}},{"status":{"phase":"Running"}},{"status":{"phase":"Failed"}}]}`)
		// The shop namespace: a Deployment with a crash-looping pod and a
		// Helm-managed StatefulSet.
		case "/apis/apps/v1/namespaces/shop/deployments":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"web","namespace":"shop","annotations":{"deployment.kubernetes.io/revision":"7"}},"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"image":"shop/web:2"}]}}},"status":{"replicas":2,"readyReplicas":1,"updatedReplicas":2,"availableReplicas":1,"conditions":[{"type":"Available","status":"False","reason":"MinimumReplicasUnavailable","message":"Deployment does not have minimum availability."}]}}]}`)
		case "/apis/apps/v1/namespaces/shop/deployments/web":
			fmt.Fprint(w, `{"metadata":{"name":"web","namespace":"shop","annotations":{"deployment.kubernetes.io/revision":"7"}},"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"image":"shop/web:2"}]}}},"status":{"readyReplicas":1,"updatedReplicas":2,"availableReplicas":1}}`)
		case "/apis/apps/v1/namespaces/shop/statefulsets":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"db","namespace":"shop","labels":{"app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-name":"shop-db"}},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"db"}},"template":{"spec":{"containers":[{"image":"postgres:17"}]}}},"status":{"readyReplicas":1,"updatedReplicas":1,"availableReplicas":1,"currentRevision":"db-5d8"}}]}`)
		case "/apis/apps/v1/namespaces/shop/daemonsets":
			fmt.Fprint(w, `{"items":[]}`)
		case "/api/v1/namespaces/shop/pods":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"web-1","labels":{"app":"web"},"ownerReferences":[{"kind":"ReplicaSet","name":"web-7c9","controller":true}]},"spec":{"nodeName":"b-worker","containers":[{"name":"web","image":"shop/web:2"}]},"status":{"phase":"Running","containerStatuses":[{"name":"web","ready":false,"restartCount":4,"state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastTerminationState":{"terminated":{"reason":"Error","exitCode":1}}}]}},{"metadata":{"name":"db-0","labels":{"app":"db"}},"spec":{"nodeName":"a-control","containers":[{"name":"db","image":"postgres:17"}]},"status":{"phase":"Running","containerStatuses":[{"name":"db","ready":true,"restartCount":0,"state":{"running":{}}}]}}]}`)
		case "/api/v1/namespaces/shop/pods/web-1":
			fmt.Fprint(w, `{"metadata":{"name":"web-1","labels":{"app":"web"}},"spec":{"nodeName":"b-worker","containers":[{"name":"web","image":"shop/web:2","resources":{"requests":{"cpu":"100m"},"limits":{"memory":"256Mi"}}}]},"status":{"phase":"Running","podIP":"10.1.0.7","qosClass":"Burstable","conditions":[{"type":"Ready","status":"False","reason":"ContainersNotReady"}],"containerStatuses":[{"name":"web","imageID":"docker.io/shop/web@sha256:abc","ready":false,"restartCount":4,"state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastTerminationState":{"terminated":{"reason":"Error","exitCode":1}}}]}}`)
		case "/api/v1/namespaces/shop/pods/web-1/log":
			if r.URL.Query().Get("container") != "web" {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			if r.URL.Query().Get("previous") == "true" {
				fmt.Fprint(w, "panic: config missing\n")
			} else {
				fmt.Fprint(w, "starting\nlistening on :8080\n")
			}
		case "/api/v1/namespaces/shop/services":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"web"},"spec":{"type":"NodePort","selector":{"app":"web"},"ports":[{"port":80,"protocol":"TCP","nodePort":30080}]}}]}`)
		case "/apis/networking.k8s.io/v1/namespaces/shop/ingresses":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"web"},"spec":{"ingressClassName":"nginx","rules":[{"host":"shop.example.com"}]}}]}`)
		case "/api/v1/namespaces/shop/persistentvolumeclaims":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"data-db-0"},"spec":{"storageClassName":"longhorn"},"status":{"phase":"Bound","capacity":{"storage":"10Gi"}}}]}`)
		case "/api/v1/namespaces/shop/events":
			fmt.Fprint(w, `{"items":[{"type":"Warning","reason":"BackOff","message":"Back-off restarting failed container","count":12,"lastTimestamp":"2026-10-12T09:00:00Z"}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}))

	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "connections_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{1}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator, viewer := client(), client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "conn-admin", "password": "conn-long-password", "setupToken": "setup"}, 200)
	for name, role := range map[string]string{"conn-operator": "operator", "conn-viewer": "viewer"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": role}, 201)
	}
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "conn-operator", "password": "conn-operator-password"}, 200)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "conn-viewer", "password": "conn-viewer-password"}, 200)

	// Kubeconfig import: contexts are listed, then one is imported after a live check.
	kubeconfig := fmt.Sprintf("apiVersion: v1\nkind: Config\ncurrent-context: prod\nclusters:\n- name: c\n  cluster:\n    server: %s\n    certificate-authority-data: %s\nusers:\n- name: u\n  user:\n    token: cluster-token\n- name: bad\n  user:\n    token: wrong-token\n- name: eks\n  user:\n    exec: {command: aws}\ncontexts:\n- name: prod\n  context: {cluster: c, user: u}\n- name: stale\n  context: {cluster: c, user: bad}\n- name: eks\n  context: {cluster: c, user: eks}\n",
		api.URL, base64.StdEncoding.EncodeToString([]byte(ca)))
	call(viewer, "POST", "/api/kubeconfig/contexts", map[string]string{"kubeconfig": kubeconfig}, 403)
	var contexts []struct{ Name, Auth, Problem string }
	json.Unmarshal(call(admin, "POST", "/api/kubeconfig/contexts", map[string]string{"kubeconfig": kubeconfig}, 200), &contexts)
	if len(contexts) != 3 || contexts[0].Auth != "token" || !strings.Contains(contexts[2].Problem, "plugin") {
		t.Fatalf("contexts %+v", contexts)
	}
	if msg := string(call(admin, "POST", "/api/kubeconfig/import", map[string]any{"kubeconfig": kubeconfig, "context": "stale"}, 502)); !strings.Contains(msg, "rejected the credentials") {
		t.Fatal(msg)
	}
	call(admin, "POST", "/api/kubeconfig/import", map[string]any{"kubeconfig": kubeconfig, "context": "eks"}, 400)
	// Its review reads the cluster, says what would be stored and saves
	// nothing.
	call(viewer, "POST", "/api/kubeconfig/review", map[string]any{"kubeconfig": kubeconfig, "name": "production"}, 403)
	call(admin, "POST", "/api/kubeconfig/review", map[string]any{"kubeconfig": kubeconfig, "context": "eks"}, 400)
	var review platform.Review
	json.Unmarshal(call(admin, "POST", "/api/kubeconfig/review", map[string]any{"kubeconfig": kubeconfig, "context": "stale"}, 200), &review)
	if !review.Blocked {
		t.Fatalf("a cluster that refuses the credentials is not blocked: %+v", review)
	}
	reviewed := call(admin, "POST", "/api/kubeconfig/review", map[string]any{"kubeconfig": kubeconfig, "name": "production"}, 200)
	review = platform.Review{}
	json.Unmarshal(reviewed, &review)
	if review.Blocked || len(review.Changes) == 0 || review.Changes[0].Name != "production" || review.Changes[0].Effect != "create" || bytes.Contains(reviewed, []byte("cluster-token")) {
		t.Fatalf("kubeconfig review %s", reviewed)
	}
	if listed := call(admin, "GET", "/api/environments", nil, 200); bytes.Contains(listed, []byte("production")) {
		t.Fatalf("the review saved the cluster: %s", listed)
	}
	var cluster struct{ ID, Name, Kind string }
	json.Unmarshal(call(admin, "POST", "/api/kubeconfig/import", map[string]any{"kubeconfig": kubeconfig, "name": "production", "tags": []string{"k8s"}}, 200), &cluster)
	if cluster.Kind != "kubernetes" || cluster.Name != "production" {
		t.Fatalf("imported %+v", cluster)
	}

	// Manual token connection, with validation.
	call(admin, "POST", "/api/environments", map[string]any{"name": "plain", "kind": "kubernetes", "endpoint": "http://k8s.example.com", "tls": map[string]string{"token": "x"}}, 400)
	call(admin, "POST", "/api/environments", map[string]any{"name": "nocreds", "kind": "kubernetes", "endpoint": api.URL}, 400)
	call(admin, "POST", "/api/environments", map[string]any{"name": "weird", "kind": "swarm", "endpoint": api.URL}, 400)
	var manual struct{ ID, Kind string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "staging", "kind": "kubernetes", "endpoint": api.URL, "tls": map[string]string{"ca": ca, "token": "cluster-token"}}, 200), &manual)
	listed := call(viewer, "GET", "/api/environments", nil, 200)
	if bytes.Contains(listed, []byte("cluster-token")) || !bytes.Contains(listed, []byte(`"kind":"kubernetes"`)) {
		t.Fatalf("listing: %s", listed)
	}
	// Updates keep the kind.
	call(admin, "PUT", "/api/environments/"+manual.ID, map[string]any{"name": "staging", "kind": "docker", "endpoint": api.URL}, 200)

	// Health and overview.
	var health struct {
		OS                        string
		CPUs, Containers, Running int
		Memory                    int64
		Version                   string
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+cluster.ID+"/health", nil, 200), &health)
	if health.OS != "Kubernetes · 2 node(s)" || health.CPUs != 6 || health.Memory != 6<<30 || health.Containers != 3 || health.Running != 2 || health.Version != "v1.30.4" {
		t.Fatalf("health %+v", health)
	}
	var overview struct {
		Version string
		Nodes   []struct {
			Name  string
			Ready bool
			Roles []string
		}
		Namespaces []string
		Pods       map[string]int
		PodTotal   int
		Truncated  bool
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes", nil, 200), &overview)
	if overview.Nodes[0].Name != "a-control" || !overview.Nodes[0].Ready || overview.Nodes[1].Ready || overview.Nodes[1].Roles[0] != "worker" || strings.Join(overview.Namespaces, ",") != "default,kube-system" || overview.Pods["Failed"] != 1 || !overview.Truncated {
		t.Fatalf("overview %+v", overview)
	}

	// Namespace, workload and pod drill-down keeps Kubernetes terms.
	var ns struct {
		Workloads []struct {
			Kind, Name, Revision, Manager string
			Desired, Ready                int
			Problems                      []string
		}
		Pods []struct {
			Name, Ready, Node, Owner, Reason string
			Restarts                         int
		}
		Services []struct {
			Name  string
			Ports []string
		}
		Ingresses []struct{ Hosts []string }
		Claims    []struct{ Name, Phase, Capacity string }
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop", nil, 200), &ns)
	if len(ns.Workloads) != 2 || ns.Workloads[0].Name != "db" || ns.Workloads[0].Kind != "StatefulSet" || ns.Workloads[0].Manager != "Helm release shop-db" || ns.Workloads[0].Revision != "db-5d8" ||
		ns.Workloads[1].Revision != "7" || ns.Workloads[1].Desired != 2 || ns.Workloads[1].Ready != 1 || len(ns.Workloads[1].Problems) != 1 {
		t.Fatalf("workloads %+v", ns.Workloads)
	}
	if ns.Pods[1].Name != "web-1" || ns.Pods[1].Ready != "0/1" || ns.Pods[1].Restarts != 4 || ns.Pods[1].Reason != "CrashLoopBackOff" || ns.Pods[1].Owner != "ReplicaSet/web-7c9" ||
		ns.Services[0].Ports[0] != "80/TCP (node 30080)" || ns.Ingresses[0].Hosts[0] != "shop.example.com" || ns.Claims[0].Capacity != "10Gi" {
		t.Fatalf("namespace %+v", ns)
	}
	call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/Bad_NS", nil, 400)
	var wl struct {
		Workload struct{ Name string }
		Pods     []struct{ Name string }
		Events   []struct {
			Reason string
			Count  int
		}
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/workloads/Deployment/web", nil, 200), &wl)
	if len(wl.Pods) != 1 || wl.Pods[0].Name != "web-1" || wl.Events[0].Reason != "BackOff" || wl.Events[0].Count != 12 {
		t.Fatalf("workload %+v", wl)
	}
	call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/workloads/ReplicaSet/web", nil, 400)
	var pod struct {
		Node, IP, QoS string
		Containers    []struct {
			Name, ImageID, State, Reason, LastReason string
			LastExitCode                             *int
			Requests, Limits                         map[string]string
		}
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/pods/web-1", nil, 200), &pod)
	if c := pod.Containers[0]; pod.Node != "b-worker" || pod.QoS != "Burstable" || c.State != "waiting" || c.Reason != "CrashLoopBackOff" || c.LastReason != "Error" ||
		c.LastExitCode == nil || *c.LastExitCode != 1 || c.ImageID != "docker.io/shop/web@sha256:abc" || c.Limits["memory"] != "256Mi" {
		t.Fatalf("pod %+v", pod)
	}
	// Logs name the container; the previous instance is a separate read.
	var logs struct{ Logs string }
	call(viewer, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/pods/web-1/logs?container=web", nil, 403)
	json.Unmarshal(call(admin, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/pods/web-1/logs?container=web", nil, 200), &logs)
	if !strings.Contains(logs.Logs, "listening on :8080") {
		t.Fatalf("logs %q", logs.Logs)
	}
	json.Unmarshal(call(admin, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/pods/web-1/logs?container=web&previous=true", nil, 200), &logs)
	if !strings.Contains(logs.Logs, "panic: config missing") {
		t.Fatalf("previous logs %q", logs.Logs)
	}
	call(admin, "GET", "/api/environments/"+manual.ID+"/kubernetes/namespaces/shop/pods/web-1/logs", nil, 400)

	// Docker features refuse clusters with a clear message.
	docker := struct{ ID string }{}
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock"}, 200), &docker)
	call(viewer, "GET", "/api/environments/"+docker.ID+"/kubernetes", nil, 400)
	if msg := string(call(viewer, "GET", "/api/environments/"+cluster.ID+"/containers", nil, 502)); !strings.Contains(msg, "is a Kubernetes cluster") {
		t.Fatal(msg)
	}
	if msg := string(call(admin, "POST", "/api/stacks", map[string]any{"environmentId": cluster.ID, "name": "web", "definition": "services: {}\n"}, 400)); !strings.Contains(msg, "need a Docker environment") {
		t.Fatal(msg)
	}

	// Asynchronous servers: listed with their mode, online within their check-in window.
	agentID := platform.ID()
	for _, stmt := range []string{
		`INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-01','agent://'||$1::text,'{}')`,
		`INSERT INTO agents(id,last_seen,mode,checkin_seconds,snapshot_at) VALUES($1,now()-interval '3 minutes','async',300,now()-interval '3 minutes')`,
	} {
		if _, err = db.Exec(ctx, stmt, agentID); err != nil {
			t.Fatal(err)
		}
	}
	var servers []struct {
		ID, Mode       string
		CheckinSeconds int
		Online, Asleep bool
	}
	json.Unmarshal(call(viewer, "GET", "/api/agents", nil, 200), &servers)
	if len(servers) != 1 || servers[0].Mode != "async" || servers[0].CheckinSeconds != 300 || !servers[0].Online || !servers[0].Asleep {
		t.Fatalf("async server %+v", servers)
	}
	var envs []struct {
		ID         string
		Connection *struct {
			Mode   string
			Asleep bool
		}
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments", nil, 200), &envs)
	for _, e := range envs {
		if e.ID == agentID && (e.Connection == nil || e.Connection.Mode != "async" || !e.Connection.Asleep) {
			t.Fatalf("environment connection %+v", e.Connection)
		}
	}
	// Interactive Docker calls fail fast with the check-in schedule and wake it.
	if msg := string(call(viewer, "GET", "/api/environments/"+agentID+"/containers", nil, 502)); !strings.Contains(msg, "checks in every 5m0s") {
		t.Fatal(msg)
	}
	var wake bool
	db.QueryRow(ctx, `SELECT wake FROM agents WHERE id=$1`, agentID).Scan(&wake)
	if !wake {
		t.Fatal("live request did not ask the server to wake")
	}
	call(viewer, "POST", "/api/agents/"+agentID+"/wake", nil, 403)
	call(operator, "POST", "/api/agents/"+agentID+"/wake", nil, 200)
	db.Exec(ctx, `UPDATE agents SET mode='standard' WHERE id=$1`, agentID)
	call(operator, "POST", "/api/agents/"+agentID+"/wake", nil, 400)
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('environment.kubeconfig.import','agent.wake')`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("audits %d", audits)
	}
}
