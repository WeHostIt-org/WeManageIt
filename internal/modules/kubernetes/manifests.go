package kubernetes

import (
	buf "bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Manifests: YAML in, objects applied with server-side apply. Every object
// is checked against the person's role in its namespace, the cluster's
// rules and the governance policies of its environment groups before
// anything is sent, and a dry run shows what would change.

// ParseManifests reads YAML or JSON documents, flattening List kinds.
// Namespaced objects without a namespace get ns.
func ParseManifests(text, ns string) ([]map[string]any, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	out := []map[string]any{}
	for n := 1; ; n++ {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Document %d: %v", n, err)
		}
		if doc == nil {
			continue
		}
		doc = normalize(doc).(map[string]any)
		if kind, _ := doc["kind"].(string); strings.HasSuffix(kind, "List") {
			items, _ := doc["items"].([]any)
			for _, it := range items {
				if o, ok := it.(map[string]any); ok {
					out = append(out, o)
				}
			}
			continue
		}
		out = append(out, doc)
	}
	if len(out) == 0 {
		return nil, errors.New("The manifest has no objects")
	}
	if len(out) > 200 {
		return nil, errors.New("At most 200 objects at a time")
	}
	for i, o := range out {
		api, kind, _, name := identity(o)
		if api == "" || kind == "" {
			return nil, fmt.Errorf("Object %d needs apiVersion and kind", i+1)
		}
		if !dnsName.MatchString(name) {
			return nil, fmt.Errorf("%s %d needs a valid metadata.name", kind, i+1)
		}
		md, _ := o["metadata"].(map[string]any)
		if s, _ := md["namespace"].(string); s != "" && !dnsLabel.MatchString(s) {
			return nil, fmt.Errorf("%s %s: invalid namespace %q", kind, name, s)
		}
		// Server-managed fields would conflict with apply.
		for _, f := range []string{"resourceVersion", "uid", "creationTimestamp", "managedFields", "generation", "selfLink"} {
			delete(md, f)
		}
		delete(o, "status")
		if ns != "" && md["namespace"] == nil && !clusterScoped[kind] {
			md["namespace"] = ns
		}
	}
	return out, nil
}

// normalize turns YAML maps into JSON-compatible ones.
func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalize(x)
		}
		return t
	case map[any]any:
		m := map[string]any{}
		for k, x := range t {
			m[fmt.Sprint(k)] = normalize(x)
		}
		return m
	case []any:
		for i, x := range t {
			t[i] = normalize(x)
		}
	}
	return v
}

// clusterScoped kinds need a cluster administrator; so do the namespaced
// kinds that grant access or set limits.
var clusterScoped = map[string]bool{"Namespace": true, "Node": true, "PersistentVolume": true, "ClusterRole": true, "ClusterRoleBinding": true,
	"CustomResourceDefinition": true, "StorageClass": true, "IngressClass": true, "PriorityClass": true, "RuntimeClass": true, "CSIDriver": true,
	"ValidatingWebhookConfiguration": true, "MutatingWebhookConfiguration": true, "ValidatingAdmissionPolicy": true, "ValidatingAdmissionPolicyBinding": true,
	"APIService": true, "VolumeSnapshotClass": true}

var adminKinds = map[string]bool{"Role": true, "RoleBinding": true, "ResourceQuota": true, "LimitRange": true}

// objectNamespace is where an object lives ("" for cluster objects).
func objectNamespace(o map[string]any) string {
	_, kind, ns, _ := identity(o)
	if clusterScoped[kind] {
		return ""
	}
	if ns == "" {
		return "default"
	}
	return ns
}

// authorizeObjects checks the person's role for each object.
func authorizeObjects(a Access, objects []map[string]any) error {
	for _, o := range objects {
		_, kind, _, name := identity(o)
		ns := objectNamespace(o)
		verb := VerbDeploy
		if ns == "" || adminKinds[kind] {
			verb = VerbManage
		}
		if !a.Can(verb, ns) {
			where := "namespace " + ns
			if ns == "" {
				where = "the cluster"
			}
			return fmt.Errorf("Your role does not allow changing %s %s in %s", kind, name, where)
		}
	}
	return nil
}

// checkObjects applies the cluster's own rules and the environment's
// governance policies.
func (m *Module) checkObjects(ctx context.Context, env string, a Access, objects []map[string]any) error {
	if err := m.clusterRules(ctx, env, a, objects); err != nil {
		return err
	}
	if m.Policy != nil {
		findings, err := m.Policy(ctx, env, objects)
		if err != nil {
			return errors.New("Could not read governance policies")
		}
		if len(findings) > 0 {
			if len(findings) > 5 {
				findings = append(findings[:5], fmt.Sprintf("and %d more", len(findings)-5))
			}
			return errors.New("Blocked by governance policy: " + strings.Join(findings, "; "))
		}
	}
	return nil
}

// Change is one object a manifest creates or changes.
type Change struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	// Action is create, update or unchanged.
	Action string `json:"action"`
	// Before and After are the object as YAML, without server-managed
	// fields; Secret values are hidden unless the person may read them.
	Before string `json:"before,omitempty"`
	After  string `json:"after"`
}

// clean drops fields people did not write, for comparison.
func clean(o map[string]any) map[string]any {
	if o == nil {
		return nil
	}
	b, _ := json.Marshal(o)
	var c map[string]any
	_ = json.Unmarshal(b, &c)
	delete(c, "status")
	if md, ok := c["metadata"].(map[string]any); ok {
		for _, f := range []string{"resourceVersion", "uid", "creationTimestamp", "managedFields", "generation", "selfLink"} {
			delete(md, f)
		}
		if ann, ok := md["annotations"].(map[string]any); ok {
			delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
			delete(ann, "deployment.kubernetes.io/revision")
			if len(ann) == 0 {
				delete(md, "annotations")
			}
		}
	}
	return c
}

// maskSecret hides Secret values.
func maskSecret(o map[string]any) map[string]any {
	if o == nil {
		return nil
	}
	if kind, _ := o["kind"].(string); kind != "Secret" {
		return o
	}
	for _, field := range []string{"data", "stringData"} {
		if d, ok := o[field].(map[string]any); ok {
			for k := range d {
				d[k] = "(hidden)"
			}
		}
	}
	return o
}

func toYAML(o map[string]any) string {
	if o == nil {
		return ""
	}
	var out buf.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	_ = enc.Encode(o)
	return out.String()
}

// ApplyOptions change how Apply sends objects.
type ApplyOptions struct {
	DryRun bool
	// Show reports each object's before and after (Secret values masked
	// unless Reveal).
	Show   bool
	Reveal bool
}

// ApplyObjects applies objects (Namespaces first) and reports what
// changed; with DryRun nothing is stored.
func (m *Module) ApplyObjects(ctx context.Context, envID string, objects []map[string]any, opt ApplyOptions, out io.Writer) ([]Change, error) {
	e, c, err := m.Environments.Get(ctx, envID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	if e.Kind != "kubernetes" {
		return nil, fmt.Errorf("%s is not a Kubernetes cluster", e.Name)
	}
	ordered := make([]map[string]any, 0, len(objects))
	for _, first := range []bool{true, false} {
		for _, o := range objects {
			if kind, _ := o["kind"].(string); (kind == "Namespace") == first {
				ordered = append(ordered, o)
			}
		}
	}
	if !opt.DryRun {
		if err := m.admit(ctx, envID, ordered, out); err != nil {
			return nil, err
		}
		if err := m.admitImages(ctx, envID, ordered); err != nil {
			return nil, err
		}
	}
	cache := map[string]map[string]resourceInfo{}
	changes := []Change{}
	for _, o := range ordered {
		apiVersion, kind, namespace, name := identity(o)
		info, base, err := m.discover(ctx, e, c, apiVersion, kind, cache)
		if err != nil {
			return changes, err
		}
		if info.namespaced && namespace == "" {
			namespace = "default"
			o["metadata"].(map[string]any)["namespace"] = namespace
		}
		if !info.namespaced {
			namespace = ""
		}
		path := objectPath(base, info, namespace, name)
		var before map[string]any
		if opt.Show {
			if err := m.request(ctx, e, c, "GET", path, "", nil, &before); err != nil {
				if !notFound(err) {
					return changes, fmt.Errorf("%s %s: %w", kind, name, err)
				}
				before = nil
			}
		}
		q := "?fieldManager=wemanageit&force=true"
		if opt.DryRun {
			q += "&dryRun=All"
		}
		var after map[string]any
		if err = m.request(ctx, e, c, "PATCH", path+q, "application/apply-patch+yaml", o, &after); err != nil {
			return changes, fmt.Errorf("%s %s: %w", kind, name, err)
		}
		ch := Change{Kind: kind, Name: name, Namespace: namespace, Action: "update"}
		if opt.Show {
			b, a := clean(before), clean(after)
			if !opt.Reveal {
				b, a = maskSecret(b), maskSecret(a)
			}
			ch.Before, ch.After = toYAML(b), toYAML(a)
			switch {
			case before == nil:
				ch.Action = "create"
			case ch.Before == ch.After:
				ch.Action = "unchanged"
			}
		}
		changes = append(changes, ch)
		if out != nil && !opt.DryRun {
			where := ""
			if namespace != "" {
				where = " in " + namespace
			}
			fmt.Fprintf(out, "Applied %s %s%s.\n", kind, name, where)
		}
	}
	return changes, nil
}

// ApplyInput applies YAML manifests.
type ApplyInput struct {
	YAML string `json:"yaml"`
	// URL reads the manifest from an https address instead.
	URL       string `json:"url"`
	Namespace string `json:"namespace"`
	DryRun    bool   `json:"dryRun"`
}

type ApplyResult struct {
	Changes []Change `json:"changes"`
	DryRun  bool     `json:"dryRun"`
}

// prepare parses and checks a manifest for the request's person.
func (m *Module) prepare(r *http.Request, e environments.Environment, text, ns string) ([]map[string]any, Access, int, error) {
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if ns != "" && !dnsLabel.MatchString(ns) {
		return nil, a, 400, errors.New("Invalid namespace")
	}
	objects, err := ParseManifests(text, firstOf(ns, "default"))
	if err != nil {
		return nil, a, 400, err
	}
	if err = authorizeObjects(a, objects); err != nil {
		return nil, a, 403, err
	}
	if err = m.checkObjects(r.Context(), e.ID, a, objects); err != nil {
		return nil, a, 409, err
	}
	return objects, a, 0, nil
}

func (m *Module) applyManifest(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	var in ApplyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.YAML) > 1<<20 {
		platform.Error(w, 400, "Manifests are at most 1 MiB")
		return
	}
	via := "editor"
	if in.URL != "" {
		text, err := m.fetchManifest(r.Context(), in.URL)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		in.YAML, via = text, "url"
	}
	objects, a, code, err := m.prepare(r, e, in.YAML, in.Namespace)
	if err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	if err := a.gitOnlyObjects(via, objects); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	reveal := true
	for _, o := range objects {
		if objectNamespace(o) != "" && !a.Can(VerbSecrets, objectNamespace(o)) {
			reveal = false
		}
	}
	changes, err := m.ApplyObjects(r.Context(), e.ID, objects, ApplyOptions{DryRun: in.DryRun, Show: true, Reveal: reveal}, nil)
	if err != nil {
		platform.Error(w, writeStatus(err), err.Error())
		return
	}
	if !in.DryRun {
		names := []string{}
		for _, c := range changes {
			names = append(names, c.Kind+"/"+strings.Trim(c.Namespace+"/"+c.Name, "/"))
		}
		details := map[string]any{"objects": names}
		if in.URL != "" {
			details["url"] = in.URL
		}
		m.auditDetails(r, "kubernetes.apply", e.ID, details)
	}
	platform.JSON(w, 200, ApplyResult{Changes: changes, DryRun: in.DryRun})
}

// ObjectView is one object for viewing and editing as YAML.
type ObjectView struct {
	Object  map[string]any `json:"object"`
	YAML    string         `json:"yaml"`
	Manager string         `json:"manager,omitempty"`
	// Hidden is set when Secret values were left out.
	Hidden bool `json:"hidden"`
}

// objectRef resolves {kind} (and ?apiVersion) in a namespace path.
func (m *Module) objectRef(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, string, string, Access, bool) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return e, c, "", "", Access{}, false
	}
	ns, name := r.PathValue("ns"), r.PathValue("name")
	if !dnsLabel.MatchString(ns) || !dnsName.MatchString(name) {
		platform.Error(w, 400, "Invalid namespace or name")
		return e, c, "", "", Access{}, false
	}
	verb := VerbRead
	if r.Method != "GET" {
		verb = VerbDeploy
	}
	a, ok := m.allow(w, r, e.ID, verb, ns)
	return e, c, ns, name, a, ok
}

var kindVersions = map[string]string{"ConfigMap": "v1", "Secret": "v1", "Service": "v1", "PersistentVolumeClaim": "v1", "Pod": "v1", "ServiceAccount": "v1",
	"Deployment": "apps/v1", "StatefulSet": "apps/v1", "DaemonSet": "apps/v1", "ReplicaSet": "apps/v1", "Job": "batch/v1", "CronJob": "batch/v1",
	"Ingress": "networking.k8s.io/v1", "NetworkPolicy": "networking.k8s.io/v1", "HorizontalPodAutoscaler": "autoscaling/v2",
	"ResourceQuota": "v1", "LimitRange": "v1", "Role": "rbac.authorization.k8s.io/v1", "RoleBinding": "rbac.authorization.k8s.io/v1"}

func (m *Module) readObject(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, apiVersion, kind, ns, name string) (map[string]any, string, error) {
	info, base, err := m.discover(ctx, e, c, apiVersion, kind, map[string]map[string]resourceInfo{})
	if err != nil {
		return nil, "", err
	}
	path := objectPath(base, info, ns, name)
	var o map[string]any
	if _, err := m.get(ctx, e, c, path, &o); err != nil {
		return nil, path, err
	}
	return o, path, nil
}

func (m *Module) getObject(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("kind")
	apiVersion := firstOf(r.URL.Query().Get("apiVersion"), kindVersions[kind])
	if apiVersion == "" || clusterScoped[kind] {
		platform.Error(w, 400, "Name the apiVersion of "+kind)
		return
	}
	o, _, err := m.readObject(r.Context(), e, c, apiVersion, kind, ns, name)
	if err != nil {
		if notFound(err) || strings.Contains(err.Error(), "Not Found") {
			platform.Error(w, 404, kind+" not found")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	view := ObjectView{Manager: manager(metaOf(o))}
	o = clean(o)
	if kind == "Secret" {
		if a.Can(VerbSecrets, ns) {
			m.auditDetails(r, "kubernetes.secret.read", e.ID, map[string]string{"namespace": ns, "name": name})
		} else {
			o, view.Hidden = maskSecret(o), true
		}
	}
	view.Object, view.YAML = o, toYAML(o)
	platform.JSON(w, 200, view)
}

// metaOf decodes an object's metadata.
func metaOf(o map[string]any) meta {
	var md meta
	b, _ := json.Marshal(o["metadata"])
	_ = json.Unmarshal(b, &md)
	return md
}

func (m *Module) deleteObject(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("kind")
	apiVersion := firstOf(r.URL.Query().Get("apiVersion"), kindVersions[kind])
	if apiVersion == "" || clusterScoped[kind] {
		platform.Error(w, 400, "Name the apiVersion of "+kind)
		return
	}
	if adminKinds[kind] && !a.Can(VerbManage, ns) {
		platform.Error(w, 403, "Only cluster administrators remove "+kind+" objects")
		return
	}
	o, path, err := m.readObject(r.Context(), e, c, apiVersion, kind, ns, name)
	if err != nil {
		platform.Error(w, 404, kind+" not found")
		return
	}
	if mgr := manager(metaOf(o)); mgr != "" && r.URL.Query().Get("override") != "true" {
		platform.Error(w, 409, kind+" "+name+" is managed by "+mgr+"; remove it there, or confirm the override")
		return
	}
	if err := m.request(r.Context(), e, c, "DELETE", path+"?propagationPolicy=Background", "", nil, nil); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.delete", e.ID, map[string]string{"kind": kind, "namespace": ns, "name": name})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// sortedKeys lists a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
