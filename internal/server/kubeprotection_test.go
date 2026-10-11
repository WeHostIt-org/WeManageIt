package server

import (
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSnapshots is an in-memory Kubernetes API with CSI snapshots: claims,
// a stateful set's scale, volume snapshots and contents, namespaces and
// jobs, recording what was changed.
type fakeSnapshots struct {
	mu         sync.Mutex
	replicas   int
	objects    map[string]map[string]any
	actions    []string
	checkFails bool
}

func (k *fakeSnapshots) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer cluster-token" {
		http.Error(w, `{"message":"Unauthorized"}`, 401)
		return
	}
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	missing := func() { w.WriteHeader(404); reply(map[string]string{"message": "not found"}) }
	var body map[string]any
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
	}
	name := func() string {
		meta, _ := body["metadata"].(map[string]any)
		s, _ := meta["name"].(string)
		return s
	}
	p := r.URL.Path
	const snaps = "/apis/snapshot.storage.k8s.io/v1/"
	switch {
	case strings.HasPrefix(p, "/api/v1/namespaces/shop/persistentvolumeclaims/"):
		reply(map[string]any{"spec": map[string]any{"storageClassName": "csi-rbd"}, "status": map[string]any{"phase": "Bound"}})
	case p == "/apis/apps/v1/namespaces/shop/statefulsets/db/scale":
		if r.Method == "PATCH" {
			spec := body["spec"].(map[string]any)
			k.replicas = int(spec["replicas"].(float64))
			k.actions = append(k.actions, "scale db "+itoa(k.replicas))
		}
		reply(map[string]any{"spec": map[string]any{"replicas": k.replicas}})
	case p == "/apis/apps/v1/namespaces/shop/statefulsets/db":
		reply(map[string]any{"status": map[string]any{"replicas": k.replicas}})
	case strings.HasPrefix(p, snaps+"namespaces/") && strings.Contains(p, "/volumesnapshots"):
		ns := strings.Split(strings.TrimPrefix(p, snaps+"namespaces/"), "/")[0]
		switch r.Method {
		case "POST":
			k.objects["vs/"+ns+"/"+name()] = body
			k.actions = append(k.actions, "snapshot "+ns+"/"+name())
			reply(body)
		case "DELETE":
			key := "vs/" + ns + "/" + p[strings.LastIndex(p, "/")+1:]
			if _, ok := k.objects[key]; !ok {
				missing()
				return
			}
			delete(k.objects, key)
			k.actions = append(k.actions, "delete snapshot "+strings.TrimPrefix(key, "vs/"))
			reply(map[string]any{})
		default:
			n := p[strings.LastIndex(p, "/")+1:]
			if _, ok := k.objects["vs/"+ns+"/"+n]; !ok {
				missing()
				return
			}
			reply(map[string]any{"status": map[string]any{"readyToUse": true, "restoreSize": "10Gi", "boundVolumeSnapshotContentName": "snapcontent-" + n}})
		}
	case strings.HasPrefix(p, snaps+"volumesnapshotcontents"):
		switch r.Method {
		case "POST":
			spec := body["spec"].(map[string]any)
			source := spec["source"].(map[string]any)
			k.actions = append(k.actions, "content "+name()+" "+source["snapshotHandle"].(string)+" "+spec["deletionPolicy"].(string))
			k.objects["vsc/"+name()] = body
			reply(body)
		case "DELETE":
			k.actions = append(k.actions, "delete content "+p[strings.LastIndex(p, "/")+1:])
			reply(map[string]any{})
		default:
			n := strings.TrimPrefix(p[strings.LastIndex(p, "/")+1:], "snapcontent-")
			reply(map[string]any{"spec": map[string]any{"driver": "rbd.csi.ceph.com", "volumeSnapshotClassName": "csi-rbd-snap"}, "status": map[string]any{"snapshotHandle": "handle-" + n}})
		}
	case p == "/api/v1/namespaces" && r.Method == "POST":
		k.objects["ns/"+name()] = body
		k.actions = append(k.actions, "namespace "+name())
		reply(body)
	case strings.HasPrefix(p, "/api/v1/namespaces/") && strings.Count(p, "/") == 4:
		ns := strings.TrimPrefix(p, "/api/v1/namespaces/")
		if _, ok := k.objects["ns/"+ns]; !ok {
			missing()
			return
		}
		if r.Method == "DELETE" {
			delete(k.objects, "ns/"+ns)
			k.actions = append(k.actions, "delete namespace "+ns)
		}
		reply(map[string]any{})
	case strings.Contains(p, "/persistentvolumeclaims"):
		ns := strings.Split(strings.TrimPrefix(p, "/api/v1/namespaces/"), "/")[0]
		if r.Method == "POST" {
			spec := body["spec"].(map[string]any)
			source := spec["dataSource"].(map[string]any)
			k.objects["pvc/"+ns+"/"+name()] = body
			k.actions = append(k.actions, "claim "+ns+"/"+name()+" from "+source["name"].(string)+" "+spec["storageClassName"].(string))
			reply(body)
			return
		}
		if _, ok := k.objects["pvc/"+ns+"/"+p[strings.LastIndex(p, "/")+1:]]; !ok {
			missing()
			return
		}
		reply(map[string]any{})
	case strings.HasSuffix(p, "/jobs") && r.Method == "POST":
		spec := body["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		c := spec["containers"].([]any)[0].(map[string]any)
		cmd := []string{}
		for _, a := range c["command"].([]any) {
			cmd = append(cmd, a.(string))
		}
		mounts := []string{}
		for _, m := range c["volumeMounts"].([]any) {
			mounts = append(mounts, m.(map[string]any)["mountPath"].(string))
		}
		k.actions = append(k.actions, "check "+c["image"].(string)+" "+strings.Join(cmd, " ")+" at "+strings.Join(mounts, ","))
		reply(body)
	case strings.HasSuffix(p, "/jobs/wmi-check"):
		status := map[string]int{"succeeded": 1}
		if k.checkFails {
			status = map[string]int{"failed": 1}
		}
		reply(map[string]any{"status": status})
	case strings.HasSuffix(p, "/pods"):
		reply(map[string]any{"items": []any{map[string]any{"metadata": map[string]string{"name": "wmi-check-x1"}}}})
	case strings.HasSuffix(p, "/log"):
		w.Write([]byte("database system is ready; 42 orders\n"))
	default:
		missing()
	}
}


// TestKubernetesVolumeProtection snapshots a namespace's claims with
// writers stopped, runs an isolated restore drill with an application
// check, restores into another namespace, and keeps the newest sets.
func TestKubernetesVolumeProtection(t *testing.T) {
	f := newBackupFixture(t)
	f.app.Kubernetes.Poll = 20 * time.Millisecond
	fake := &fakeSnapshots{replicas: 3, objects: map[string]map[string]any{"ns/shop": {}}}
	api := httptest.NewTLSServer(fake)
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}))
	cluster := idFrom(f.call("POST", "/api/environments", map[string]any{"name": "prod-k8s", "kind": "kubernetes", "endpoint": api.URL, "tls": map[string]string{"ca": ca, "token": "cluster-token"}}, 200))
	base := "/api/environments/" + cluster + "/kubernetes/protection"
	plan := map[string]any{"name": "orders-db", "namespace": "shop", "pvcs": []string{"data", "wal"}, "mode": "quiesce", "workloads": []string{}, "keep": 1}
	f.call("POST", base, plan, 400)
	plan["workloads"] = []string{"statefulset/db"}
	plan["verify"] = map[string]any{"image": "postgres:16", "command": []string{"sh", "-c", "pg_ctl -D /restore/data/pgdata start && psql -c 'select count(*) from orders'"}}
	id := idFrom(f.call("POST", base, plan, 200))
	f.call("POST", "/api/kubernetes-protection/"+id+"/drill", map[string]any{}, 409)

	// Snapshot with the writers stopped, and scaled back afterwards.
	state, output := f.wait(f.call("POST", "/api/kubernetes-protection/"+id+"/snapshot", nil, 202))
	for _, want := range []string{"Scaled statefulset/db from 3 to 0", "of data is ready (10Gi)", "of wal is ready (10Gi)", "Scaled statefulset/db back to 3."} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("snapshot %s lacks %q:\n%s", state, want, output)
		}
	}
	type plans []struct {
		Verified bool
		Runs     []struct {
			ID, Kind, Status, Consistency string
			Snapshots                     []struct {
				PVC, Snapshot, RestoreSize, StorageClass string
				Ready                                    bool
			}
		}
	}
	var listed plans
	json.Unmarshal(f.call("GET", base, nil, 200), &listed)
	run := listed[0].Runs[0]
	if listed[0].Verified || !strings.HasPrefix(run.Consistency, "consistent: the workloads") || len(run.Snapshots) != 2 || !run.Snapshots[0].Ready || run.Snapshots[0].StorageClass != "csi-rbd" {
		t.Fatalf("snapshot run %+v", listed)
	}

	// A drill restores into an isolated namespace and runs the check.
	fake.mu.Lock()
	fake.actions = nil
	fake.mu.Unlock()
	state, output = f.wait(f.call("POST", "/api/kubernetes-protection/"+id+"/drill", map[string]any{}, 202))
	if state != "succeeded" || !strings.Contains(output, "Check output:\ndatabase system is ready; 42 orders") || !strings.Contains(output, "Removed the drill namespace wmi-drill-") {
		t.Fatalf("drill %s:\n%s", state, output)
	}
	fake.mu.Lock()
	actions := strings.Join(fake.actions, "\n")
	fake.mu.Unlock()
	drillNS := "wmi-drill-"
	for _, want := range []string{"namespace " + drillNS, "content wmi-", " handle-" + run.Snapshots[0].Snapshot + " Retain", "claim " + drillNS, "/data from " + run.Snapshots[0].Snapshot + " csi-rbd",
		"check postgres:16 sh -c pg_ctl -D /restore/data/pgdata start && psql -c 'select count(*) from orders' at /restore/data,/restore/wal", "delete namespace " + drillNS, "delete content wmi-"} {
		if !strings.Contains(actions, want) {
			t.Fatalf("drill actions lack %q:\n%s", want, actions)
		}
	}
	json.Unmarshal(f.call("GET", base, nil, 200), &listed)
	if !listed[0].Verified || listed[0].Runs[0].Consistency != "verified: restored into an isolated namespace and the application check passed" {
		t.Fatalf("after drill %+v", listed[0])
	}

	// A failing check fails the drill, and its namespace is still removed.
	fake.mu.Lock()
	fake.checkFails = true
	fake.mu.Unlock()
	state, output = f.wait(f.call("POST", "/api/kubernetes-protection/"+id+"/drill", map[string]any{}, 202))
	if state != "failed" || !strings.Contains(output, "The check failed") || !strings.Contains(output, "Removed the drill namespace") {
		t.Fatalf("failing drill %s:\n%s", state, output)
	}

	// Restore into another namespace, as claims of the same names.
	state, output = f.wait(f.call("POST", "/api/kubernetes-protection/"+id+"/restore", map[string]any{"targetNamespace": "shop-restored"}, 202))
	if state != "succeeded" || !strings.Contains(output, "Restored data, wal into shop-restored.") {
		t.Fatalf("restore %s:\n%s", state, output)
	}
	state, output = f.wait(f.call("POST", "/api/kubernetes-protection/"+id+"/restore", map[string]any{"targetNamespace": "shop-restored"}, 202))
	if state != "failed" || !strings.Contains(output, "shop-restored already has a claim data") {
		t.Fatalf("second restore %s:\n%s", state, output)
	}

	// Keep 1: the next set replaces the first.
	time.Sleep(1100 * time.Millisecond)
	state, output = f.wait(f.call("POST", "/api/kubernetes-protection/"+id+"/snapshot", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "Removed the snapshot set of "+run.ID[:8]) {
		t.Fatalf("pruning snapshot %s:\n%s", state, output)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if _, ok := fake.objects["vs/shop/"+run.Snapshots[0].Snapshot]; ok {
		t.Fatal("the old snapshot was kept")
	}
}
