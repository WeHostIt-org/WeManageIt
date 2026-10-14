package server

import (
	"strings"
	"testing"
	"time"
)

// TestKubernetesAccess covers cluster roles: the fallback from instance
// roles, restricted clusters, namespace-limited entries for people and
// groups, server permissions, resource mode, the default namespace rule
// and the RBAC bindings that mirror them in the cluster.
func TestKubernetesAccess(t *testing.T) {
	f := newInfraFixture(t, "kubeaccess", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop"},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"image":"web:1"}]}}},"status":{"readyReplicas":1,"updatedReplicas":1}}`,
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"api","namespace":"default"},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"api"}},"template":{"spec":{"containers":[{"image":"api:1"}]}}},"status":{"readyReplicas":1,"updatedReplicas":1}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"web-1","namespace":"shop"},"spec":{"containers":[{"name":"web","image":"web:1"}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"api-1","namespace":"default"},"spec":{"containers":[{"name":"api","image":"api:1"}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"PersistentVolume","metadata":{"name":"pv-1"},"spec":{"capacity":{"storage":"1Gi"}},"status":{"phase":"Available"}}`,
	)
	cluster := f.addCluster("access", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	operator := f.user("ka-operator", "operator")
	viewer := f.user("ka-viewer", "viewer")
	dev := f.user("ka-dev", "viewer")
	member := f.user("ka-member", "viewer")
	infra := f.user("ka-infra", "viewer")
	ids := map[string]string{}
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		ids[u.Username] = u.ID
	}

	type me struct {
		Me struct {
			Role       string
			Admin      bool
			Namespaces map[string][]string
			Cluster    []string
			Grants     []struct{ Role, Source string }
		}
		Settings struct {
			Restricted, Bindings, DefaultNamespaceAdminOnly, ShowSecrets bool
			Version                                                       int
		}
		Entries []struct{ ID, Principal, Name, Role string }
	}
	var m me
	// Unrestricted: instance roles carry over.
	m = me{}
	f.decode(f.call(viewer, "GET", base+"/access", nil, 200), &m)
	if m.Me.Role != "helpdesk" || strings.Join(m.Me.Namespaces["shop"], ",") != "read,logs" || len(m.Entries) != 0 {
		t.Fatalf("viewer %+v", m)
	}
	m = me{}
	f.decode(f.call(operator, "GET", base+"/access", nil, 200), &m)
	if m.Me.Role != "operator" || !strings.Contains(strings.Join(m.Me.Cluster, ","), "exec") {
		t.Fatalf("operator %+v", m.Me)
	}
	m = me{}
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	if !m.Me.Admin || len(m.Me.Cluster) != 7 {
		t.Fatalf("admin %+v", m.Me)
	}
	var overview struct {
		Namespaces []string
		PodTotal   int
	}
	f.decode(f.call(viewer, "GET", base, nil, 200), &overview)
	if len(overview.Namespaces) != 3 || overview.PodTotal != 2 {
		t.Fatalf("viewer overview %+v", overview)
	}

	// Only cluster administrators change access.
	f.call(operator, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "user"}, 403)
	f.call(operator, "PUT", base+"/settings", map[string]any{"restricted": true}, 403)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "boss"}, 400)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:nobody", "role": "user"}, 400)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "admin", "namespaces": []string{"shop"}}, 400)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "user", "namespaces": []string{"Bad_NS"}}, 400)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "user", "expiresAt": time.Now().Add(-time.Hour)}, 400)

	// Restricted: only entries, permissions and administrators.
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "version": 5}, 409)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "version": 0}, 200)
	f.call(viewer, "GET", base, nil, 403)
	f.call(viewer, "GET", base+"/workloads", nil, 403)
	f.call(operator, "GET", base+"/namespaces/shop", nil, 403)

	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "user", "namespaces": []string{"shop"}}, 200)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "user", "namespaces": []string{"shop"}}, 409)
	f.decode(f.call(dev, "GET", base, nil, 200), &overview)
	if strings.Join(overview.Namespaces, ",") != "shop" || overview.PodTotal != 1 {
		t.Fatalf("dev overview %+v", overview)
	}
	var wl struct {
		Workloads []struct{ Name string }
		Health    struct{ Healthy int }
	}
	f.decode(f.call(dev, "GET", base+"/workloads", nil, 200), &wl)
	if len(wl.Workloads) != 1 || wl.Workloads[0].Name != "web" || wl.Health.Healthy != 1 {
		t.Fatalf("dev workloads %+v", wl)
	}
	f.call(dev, "GET", base+"/workloads?namespace=default", nil, 403)
	f.call(dev, "GET", base+"/namespaces/default", nil, 403)
	f.call(dev, "GET", base+"/namespaces/shop", nil, 200)
	f.call(dev, "POST", base+"/access", map[string]any{"principal": "user:" + ids["ka-dev"], "role": "admin"}, 403)
	var storage struct {
		Volumes       []any
		VolumesHidden bool
	}
	f.decode(f.call(dev, "GET", base+"/storage", nil, 200), &storage)
	if len(storage.Volumes) != 0 || !storage.VolumesHidden {
		t.Fatalf("dev storage %+v", storage)
	}
	m = me{}
	f.decode(f.call(dev, "GET", base+"/access", nil, 200), &m)
	if m.Me.Role != "" || strings.Join(m.Me.Namespaces["shop"], ",") != "read,logs,exec,operate,deploy" || len(m.Me.Namespaces["default"]) != 0 || len(m.Entries) != 0 {
		t.Fatalf("dev access %+v", m)
	}

	// A group's entry reaches its members.
	var group struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "team-default"}, 200), &group)
	f.call(f.admin, "PUT", "/api/iam/groups/"+group.ID+"/members/"+ids["ka-member"], nil, 200)
	f.call(member, "GET", base, nil, 403)
	f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "group:" + group.ID, "role": "helpdesk", "namespaces": []string{"default"}}, 200)
	m = me{}
	f.decode(f.call(member, "GET", base+"/access", nil, 200), &m)
	if strings.Join(m.Me.Namespaces["default"], ",") != "read,logs" || m.Me.Grants[0].Source != "group team-default" {
		t.Fatalf("member access %+v", m.Me)
	}

	// Write on the cluster through a server permission administers it.
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + ids["ka-infra"], "kind": "server", "target": cluster, "level": "write"}, 200)
	m = me{}
	f.decode(f.call(infra, "GET", base+"/access", nil, 200), &m)
	if m.Me.Role != "admin" || !strings.Contains(m.Me.Grants[0].Source, "write permission") {
		t.Fatalf("infra access %+v", m.Me)
	}

	// Resource mode: an access entry still reaches the cluster.
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	f.call(dev, "GET", base+"/workloads?namespace=shop", nil, 200)
	f.call(viewer, "GET", base, nil, 403)
	settings["mode"], settings["version"] = "roles", settings["version"].(float64)+1
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)

	// Bindings mirror the roles in the cluster.
	m = me{}
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	if len(m.Entries) != 2 {
		t.Fatalf("entries %+v", m.Entries)
	}
	var plan struct {
		ClusterRoles []map[string]any
		Bindings     []struct {
			Kind     string
			Metadata struct{ Name, Namespace string }
			Subjects []struct{ Kind, Name string }
		}
	}
	f.decode(f.call(f.admin, "GET", base+"/access/bindings", nil, 200), &plan)
	if len(plan.ClusterRoles) != 4 || len(plan.Bindings) != 6 || plan.Bindings[4].Metadata.Namespace != "default" || plan.Bindings[4].Subjects[0].Name != "wemanageit:ns:default:helpdesk" ||
		plan.Bindings[5].Metadata.Namespace != "shop" || plan.Bindings[5].Subjects[0].Name != "wemanageit:ns:shop:user" {
		t.Fatalf("plan %+v", plan.Bindings)
	}
	if len(k.Writes()) != 0 {
		t.Fatal("previewing bindings wrote to the cluster")
	}
	var res struct{ Applied, Removed int }
	f.decode(f.call(f.admin, "POST", base+"/access/sync", nil, 200), &res)
	if res.Applied != 10 || len(k.List("rbac.authorization.k8s.io/v1", "ClusterRole", "")) != 4 || k.Get("rbac.authorization.k8s.io/v1", "RoleBinding", "shop", "wemanageit:user") == nil {
		t.Fatalf("sync %+v", res)
	}
	// With bindings kept in step, removing an entry removes its binding.
	m = me{}
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": true, "bindings": true, "version": m.Settings.Version}, 200)
	for _, e := range m.Entries {
		if strings.HasPrefix(e.Principal, "group:") {
			var out struct{ Problem string }
			f.decode(f.call(f.admin, "DELETE", base+"/access/"+e.ID, nil, 200), &out)
			if out.Problem != "" {
				t.Fatal(out.Problem)
			}
		}
	}
	if k.Get("rbac.authorization.k8s.io/v1", "RoleBinding", "default", "wemanageit:helpdesk") != nil || k.Get("rbac.authorization.k8s.io/v1", "RoleBinding", "shop", "wemanageit:user") == nil {
		t.Fatal("stale binding kept")
	}
	f.call(member, "GET", base, nil, 403)

	// The default namespace kept to administrators.
	m = me{}
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"restricted": false, "defaultNamespaceAdminOnly": true, "bindings": true, "version": m.Settings.Version}, 200)
	f.decode(f.call(viewer, "GET", base, nil, 200), &overview)
	if strings.Join(overview.Namespaces, ",") != "kube-system,shop" || overview.PodTotal != 1 {
		t.Fatalf("default hidden %+v", overview)
	}
	f.call(viewer, "GET", base+"/namespaces/default", nil, 403)
	f.decode(f.call(viewer, "GET", base+"/workloads", nil, 200), &wl)
	if len(wl.Workloads) != 1 {
		t.Fatalf("viewer workloads %+v", wl)
	}
	// Cluster-wide roles are now bound namespace by namespace.
	if k.Get("rbac.authorization.k8s.io/v1", "RoleBinding", "kube-system", "wemanageit:helpdesk") == nil || k.Get("rbac.authorization.k8s.io/v1", "RoleBinding", "default", "wemanageit:helpdesk") != nil {
		t.Fatal("default namespace bindings")
	}
	var audits int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'kubernetes.%'`).Scan(&audits)
	if audits < 6 {
		t.Fatalf("audits %d", audits)
	}
}
