package kubernetes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"wemanageit/internal/platform"
)

// WeManageIt roles in the cluster's own authorization. Each role is a
// ClusterRole, wemanageit:<role>. Requests made for a person (the API
// proxy and the kubectl shell) impersonate the user wemanageit:<username>
// with groups naming their roles:
//
//	wemanageit:cluster:<role>   bound cluster-wide by a ClusterRoleBinding
//	wemanageit:ns:<ns>:<role>   bound in one namespace by a RoleBinding
//
// so the cluster enforces the same roles and namespaces WeManageIt does.

const (
	managedLabel  = "app.kubernetes.io/managed-by"
	managedValue  = "wemanageit"
	purposeLabel  = "wemanageit.io/purpose"
	purposeAccess = "access"
)

var (
	readResources = []string{"pods", "pods/log", "services", "endpoints", "configmaps", "persistentvolumeclaims", "events", "resourcequotas", "limitranges", "serviceaccounts", "replicationcontrollers"}
	workloadRes   = []string{"deployments", "statefulsets", "daemonsets", "replicasets"}
	batchRes      = []string{"jobs", "cronjobs"}
	netRes        = []string{"ingresses", "networkpolicies"}
	readVerbs     = []any{"get", "list", "watch"}
	writeVerbs    = []any{"get", "list", "watch", "create", "update", "patch", "delete"}
)

func anyList(v []string) []any {
	out := make([]any, len(v))
	for i, s := range v {
		out[i] = s
	}
	return out
}

func rule(groups []string, resources []string, verbs []any) map[string]any {
	return map[string]any{"apiGroups": anyList(groups), "resources": anyList(resources), "verbs": verbs}
}

func labels(extra map[string]any) map[string]any {
	l := map[string]any{managedLabel: managedValue, purposeLabel: purposeAccess}
	for k, v := range extra {
		l[k] = v
	}
	return l
}

// ClusterRoles are the four roles as Kubernetes ClusterRoles.
func ClusterRoles() []map[string]any {
	read := []any{
		rule([]string{""}, readResources, readVerbs),
		rule([]string{"apps"}, workloadRes, readVerbs),
		rule([]string{"batch"}, batchRes, readVerbs),
		rule([]string{"networking.k8s.io"}, netRes, readVerbs),
		rule([]string{"discovery.k8s.io"}, []string{"endpointslices"}, readVerbs),
		rule([]string{"autoscaling"}, []string{"horizontalpodautoscalers"}, readVerbs),
		rule([]string{"metrics.k8s.io"}, []string{"pods"}, []any{"get", "list"}),
	}
	operate := append(slices.Clone(read),
		rule([]string{""}, []string{"pods/exec", "pods/attach", "pods/portforward"}, []any{"get", "create"}),
		rule([]string{""}, []string{"pods"}, []any{"delete"}),
		rule([]string{"apps"}, []string{"deployments", "statefulsets", "daemonsets"}, []any{"patch"}),
		rule([]string{"apps"}, []string{"deployments/scale", "statefulsets/scale"}, []any{"get", "update", "patch"}),
		rule([]string{"batch"}, []string{"jobs", "cronjobs"}, []any{"create", "patch"}),
	)
	deploy := append(slices.Clone(operate),
		rule([]string{""}, []string{"services", "configmaps", "persistentvolumeclaims"}, writeVerbs),
		rule([]string{""}, []string{"secrets"}, []any{"create", "update", "patch", "delete"}),
		rule([]string{"apps"}, workloadRes, writeVerbs),
		rule([]string{"batch"}, batchRes, writeVerbs),
		rule([]string{"networking.k8s.io"}, []string{"ingresses"}, writeVerbs),
		rule([]string{"autoscaling"}, []string{"horizontalpodautoscalers"}, writeVerbs),
	)
	admin := []any{rule([]string{"*"}, []string{"*"}, []any{"*"}), map[string]any{"nonResourceURLs": []any{"*"}, "verbs": []any{"*"}}}
	out := []map[string]any{}
	for _, r := range []struct {
		name  string
		rules []any
	}{{"helpdesk", read}, {"operator", operate}, {"user", deploy}, {"admin", admin}} {
		out = append(out, map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
			"metadata": map[string]any{"name": "wemanageit:" + r.name, "labels": labels(nil)}, "rules": r.rules})
	}
	return out
}

func clusterGroup(role string) string     { return "wemanageit:cluster:" + role }
func nsGroup(ns, role string) string      { return "wemanageit:ns:" + ns + ":" + role }
func impersonatedUser(name string) string { return "wemanageit:" + name }

// ImpersonationGroups are the groups a person's requests carry: their
// cluster-wide role, and their role in each namespace where it is higher.
func ImpersonationGroups(a Access, namespaces []string) []string {
	if a.Admin {
		return []string{clusterGroup("admin")}
	}
	out := []string{}
	wide := ""
	if a.Wide() {
		wide = a.RoleIn("")
		out = append(out, clusterGroup(wide))
	}
	for _, ns := range namespaces {
		if role := a.RoleIn(ns); role != "" && roleRank(role) > roleRank(wide) {
			out = append(out, nsGroup(ns, role))
		}
	}
	return out
}

// desiredBindings are the bindings the access entries and settings need.
func (m *Module) desiredBindings(ctx context.Context, env string, namespaces []string) []map[string]any {
	s := m.Settings(ctx, env)
	out := []map[string]any{}
	for _, role := range Roles {
		out = append(out, map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
			"metadata": map[string]any{"name": clusterGroup(role), "labels": labels(nil)},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "wemanageit:" + role},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": clusterGroup(role)}}})
	}
	need := map[string]map[string]bool{}
	add := func(ns, role string) {
		if need[ns] == nil {
			need[ns] = map[string]bool{}
		}
		need[ns][role] = true
	}
	for _, e := range m.entries(ctx, env) {
		for _, ns := range e.Namespaces {
			add(ns, e.Role)
		}
	}
	// With the default namespace kept to administrators, cluster-wide
	// roles are bound namespace by namespace, leaving default out.
	if s.DefaultNamespaceAdminOnly {
		for _, ns := range namespaces {
			if ns != "default" {
				for _, role := range Roles[:3] {
					add(ns, role)
				}
			}
		}
	}
	keys := []string{}
	for ns := range need {
		keys = append(keys, ns)
	}
	sort.Strings(keys)
	for _, ns := range keys {
		for _, role := range Roles {
			if !need[ns][role] {
				continue
			}
			out = append(out, map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
				"metadata": map[string]any{"name": "wemanageit:" + role, "namespace": ns, "labels": labels(nil)},
				"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "wemanageit:" + role},
				"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": nsGroup(ns, role)}}})
		}
	}
	return out
}

// BindingPlan is what syncing would apply and remove.
type BindingPlan struct {
	ClusterRoles []map[string]any `json:"clusterRoles"`
	Bindings     []map[string]any `json:"bindings"`
	Stale        []string         `json:"stale"`
}

type SyncResult struct {
	Applied int      `json:"applied"`
	Removed int      `json:"removed"`
	Log     []string `json:"log"`
}

func (m *Module) namespaceNames(ctx context.Context, k *kube) ([]string, error) {
	var list struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
		} `json:"items"`
	}
	if err := k.do(ctx, "GET", "/api/v1/namespaces", nil, &list); err != nil {
		return nil, err
	}
	out := []string{}
	for _, n := range list.Items {
		out = append(out, n.Metadata.Name)
	}
	sort.Strings(out)
	return out, nil
}

// plan works out the bindings to apply and the managed ones to remove.
func (m *Module) plan(ctx context.Context, k *kube) (BindingPlan, error) {
	namespaces, err := m.namespaceNames(ctx, k)
	if err != nil {
		return BindingPlan{}, err
	}
	p := BindingPlan{ClusterRoles: ClusterRoles(), Bindings: m.desiredBindings(ctx, k.e.ID, namespaces), Stale: []string{}}
	want := map[string]bool{}
	for _, b := range p.Bindings {
		_, kind, ns, name := identity(b)
		want[kind+"/"+ns+"/"+name] = true
	}
	selector := url.QueryEscape(managedLabel + "=" + managedValue + "," + purposeLabel + "=" + purposeAccess)
	for _, kind := range []string{"ClusterRoleBinding", "RoleBinding"} {
		var list struct {
			Items []struct {
				Metadata struct{ Name, Namespace string } `json:"metadata"`
			} `json:"items"`
		}
		if err := k.do(ctx, "GET", "/apis/rbac.authorization.k8s.io/v1/"+strings.ToLower(kind)+"s?labelSelector="+selector, nil, &list); err != nil {
			return p, err
		}
		for _, i := range list.Items {
			if !want[kind+"/"+i.Metadata.Namespace+"/"+i.Metadata.Name] {
				p.Stale = append(p.Stale, kind+"/"+strings.Trim(i.Metadata.Namespace+"/"+i.Metadata.Name, "/"))
			}
		}
	}
	return p, nil
}

// SyncBindings applies the ClusterRoles and bindings and removes stale
// managed bindings.
func (m *Module) SyncBindings(ctx context.Context, env string) (SyncResult, error) {
	out := SyncResult{Log: []string{}}
	e, c, err := m.Environments.Get(ctx, env)
	if err != nil {
		return out, err
	}
	k := &kube{m: m, e: e, c: c, poll: m.poll()}
	p, err := m.plan(ctx, k)
	if err != nil {
		return out, err
	}
	var buf strings.Builder
	if err = m.Apply(ctx, env, append(p.ClusterRoles, p.Bindings...), &buf); err != nil {
		return out, err
	}
	out.Applied = len(p.ClusterRoles) + len(p.Bindings)
	for _, s := range p.Stale {
		kind, rest, _ := strings.Cut(s, "/")
		ns, name, found := strings.Cut(rest, "/")
		path := "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/" + url.PathEscape(rest)
		if found {
			path = "/apis/rbac.authorization.k8s.io/v1/namespaces/" + ns + "/rolebindings/" + url.PathEscape(name)
		}
		if err := k.do(ctx, "DELETE", path, nil, nil); err != nil && !notFound(err) {
			return out, fmt.Errorf("%s: %w", s, err)
		}
		out.Removed++
		out.Log = append(out.Log, "Removed "+kind+" "+rest+".")
	}
	out.Log = append(strings.Split(strings.TrimSpace(buf.String()), "\n"), out.Log...)
	return out, nil
}

// syncAfterChange keeps the bindings in step when the cluster asks for
// it, and returns a problem to show, if any.
func (m *Module) syncAfterChange(r *http.Request, env string) string {
	if !m.Settings(r.Context(), env).Bindings {
		return ""
	}
	if _, err := m.SyncBindings(r.Context(), env); err != nil {
		platform.Audit(m.DB, r, "kubernetes.access.sync", env, "failure")
		return "Saved, but the cluster's role bindings could not be updated: " + err.Error()
	}
	platform.Audit(m.DB, r, "kubernetes.access.sync", env, "success")
	return ""
}

func (m *Module) bindings(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	p, err := m.plan(r.Context(), &kube{m: m, e: e, c: c})
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) syncBindings(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	res, err := m.SyncBindings(r.Context(), e.ID)
	if err != nil {
		platform.Audit(m.DB, r, "kubernetes.access.sync", e.ID, "failure")
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "kubernetes.access.sync", e.ID, "success")
	platform.JSON(w, 200, res)
}
