package server

import (
	"strings"
	"testing"
)

// TestKubernetesNamespaces covers creating namespaces with quotas,
// container defaults and access; the capacity and overcommit limit;
// changing quotas and access; and deleting namespaces.
func TestKubernetesNamespaces(t *testing.T) {
	f := newInfraFixture(t, "kubens", nil)
	k := newKubeAPI(f)
	cluster := f.addCluster("ns", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("ns-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	devID := ""
	for _, u := range users {
		if u.Username == "ns-dev" {
			devID = u.ID
		}
	}
	var group struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "team-payments"}, 200), &group)

	// Validation, and only cluster administrators create namespaces.
	f.call(dev, "POST", base+"/namespaces", map[string]any{"name": "payments"}, 403)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "Payments"}, 400)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "payments", "quota": map[string]any{"cpu": "lots"}}, 400)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "payments", "defaults": map[string]any{"limitCpu": "500m", "requestCpu": "1"}}, 400)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "payments", "labels": map[string]string{"bad key!": "x"}}, 400)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "payments", "access": []map[string]string{{"principal": "group:" + group.ID, "role": "admin"}}}, 400)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "shop"}, 409)

	f.call(f.admin, "POST", base+"/namespaces", map[string]any{
		"name": "payments", "labels": map[string]string{"team": "payments"},
		"quota":    map[string]any{"cpu": "2", "memory": "4Gi", "pods": 20, "storage": "50Gi"},
		"defaults": map[string]any{"requestCpu": "100m", "requestMemory": "128Mi", "limitCpu": "500m", "limitMemory": "512Mi", "maxCpu": "2"},
		"access":   []map[string]string{{"principal": "group:" + group.ID, "role": "user"}, {"principal": "user:" + devID, "role": "helpdesk"}},
	}, 200)
	ns := k.Get("v1", "Namespace", "", "payments")
	labels := ns["metadata"].(map[string]any)["labels"].(map[string]any)
	if labels["team"] != "payments" || labels["app.kubernetes.io/managed-by"] != "wemanageit" {
		t.Fatalf("namespace %+v", ns)
	}
	quota := k.Get("v1", "ResourceQuota", "payments", "wemanageit-quota")
	hard := quota["spec"].(map[string]any)["hard"].(map[string]any)
	if hard["requests.cpu"] != "2" || hard["requests.memory"] != "4Gi" || hard["pods"] != "20" || hard["requests.storage"] != "50Gi" {
		t.Fatalf("quota %+v", hard)
	}
	limits := k.Get("v1", "LimitRange", "payments", "wemanageit-limits")["spec"].(map[string]any)["limits"].([]any)[0].(map[string]any)
	if limits["defaultRequest"].(map[string]any)["cpu"] != "100m" || limits["max"].(map[string]any)["cpu"] != "2" {
		t.Fatalf("limits %+v", limits)
	}

	type nsList struct {
		Namespaces []struct {
			Name     string
			System   bool
			Quota    *struct{ CPU, Memory string }
			Defaults *struct{ RequestCPU, MaxCPU string }
			Quotas   []struct{ Name string }
			Access   []struct {
				Name, Role string
				Group      bool
			}
			Verbs []string
		}
		Capacity *struct {
			CPU, QuotaCPU float64
			Memory        int64
			Unbounded     int
		}
	}
	var list nsList
	f.decode(f.call(f.admin, "GET", base+"/namespaces", nil, 200), &list)
	if len(list.Namespaces) != 4 || list.Namespaces[0].Name != "default" || !list.Namespaces[0].System {
		t.Fatalf("namespaces %+v", list.Namespaces)
	}
	p := list.Namespaces[2]
	if p.Name != "payments" || p.Quota.CPU != "2" || p.Defaults.MaxCPU != "2" || len(p.Access) != 2 || p.Access[0].Name != "ns-dev" || p.Access[0].Role != "helpdesk" || !p.Access[1].Group {
		t.Fatalf("payments %+v", p)
	}
	// One node of 3.8 allocatable CPUs; payments promises 2; shop has no quota.
	if list.Capacity == nil || list.Capacity.CPU != 3.8 || list.Capacity.QuotaCPU != 2 || list.Capacity.Unbounded != 1 {
		t.Fatalf("capacity %+v", list.Capacity)
	}
	// The helpdesk entry shows dev only payments, without capacity.
	list = nsList{}
	f.decode(f.call(dev, "GET", base+"/namespaces", nil, 200), &list)
	if len(list.Namespaces) != 4 {
		t.Fatalf("unrestricted viewer sees %d", len(list.Namespaces))
	}
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "overcommitLimit": 20, "version": m.Settings.Version}, 400)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "overcommitLimit": 1, "version": m.Settings.Version}, 200)
	list = nsList{}
	f.decode(f.call(dev, "GET", base+"/namespaces", nil, 200), &list)
	if len(list.Namespaces) != 1 || list.Namespaces[0].Name != "payments" || strings.Join(list.Namespaces[0].Verbs, ",") != "read,logs" || list.Capacity != nil {
		t.Fatalf("dev namespaces %+v", list)
	}

	// The overcommit limit refuses quotas past what the nodes offer.
	if msg := string(f.call(f.admin, "PUT", base+"/namespaces/shop/limits", map[string]any{"quota": map[string]any{"cpu": "2", "memory": "1Gi"}}, 409)); !strings.Contains(msg, "overcommit limit is 100%") {
		t.Fatal(msg)
	}
	f.call(f.admin, "PUT", base+"/namespaces/shop/limits", map[string]any{"quota": map[string]any{"cpu": "1500m", "memory": "1Gi"}}, 200)
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "big", "quota": map[string]any{"memory": "16Gi"}}, 409)
	if k.Get("v1", "Namespace", "", "big") != nil {
		t.Fatal("refused namespace created")
	}
	// Changing payments' own quota counts its old one out.
	f.call(f.admin, "PUT", base+"/namespaces/payments/limits", map[string]any{"quota": map[string]any{"cpu": "2300m", "memory": "4Gi"}, "defaults": map[string]any{}}, 200)
	if k.Get("v1", "LimitRange", "payments", "wemanageit-limits") != nil || k.Get("v1", "ResourceQuota", "payments", "wemanageit-quota")["spec"].(map[string]any)["hard"].(map[string]any)["requests.cpu"] != "2300m" {
		t.Fatal("limits not replaced")
	}
	f.call(dev, "PUT", base+"/namespaces/payments/limits", map[string]any{}, 403)

	// Namespace access is replaced as a whole.
	f.call(f.admin, "PUT", base+"/namespaces/payments/access", map[string]any{"access": []map[string]string{{"principal": "user:" + devID, "role": "user"}}}, 200)
	list = nsList{}
	f.decode(f.call(dev, "GET", base+"/namespaces", nil, 200), &list)
	if strings.Join(list.Namespaces[0].Verbs, ",") != "read,logs,exec,operate,deploy" || len(list.Namespaces[0].Access) != 1 {
		t.Fatalf("after access change %+v", list.Namespaces)
	}

	// Deleting needs the name typed and refuses system namespaces.
	f.call(f.admin, "DELETE", base+"/namespaces/kube-system?confirm=kube-system", nil, 400)
	f.call(f.admin, "DELETE", base+"/namespaces/payments", nil, 400)
	f.call(dev, "DELETE", base+"/namespaces/payments?confirm=payments", nil, 403)
	f.call(f.admin, "DELETE", base+"/namespaces/payments?confirm=payments", nil, 200)
	if k.Get("v1", "Namespace", "", "payments") != nil || k.Get("v1", "ResourceQuota", "payments", "wemanageit-quota") != nil {
		t.Fatal("namespace not deleted")
	}
	f.call(dev, "GET", base+"/namespaces", nil, 403)
	f.call(f.admin, "DELETE", base+"/namespaces/payments?confirm=payments", nil, 404)
}
