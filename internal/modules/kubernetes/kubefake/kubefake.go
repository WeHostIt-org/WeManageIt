// Package kubefake is an in-memory Kubernetes API server for tests: API
// discovery, list (cluster-wide and per namespace, with label and field
// selectors), get, create, replace, merge and server-side apply patches,
// delete (a namespace takes its objects with it) and dry runs. It records
// every request so tests can check what was sent, including impersonation.
package kubefake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Resource is one kind the fake serves.
type Resource struct {
	Group, Version, Name, Kind string
	Namespaced                 bool
}

// GroupVersion is "v1" for the core group and "group/version" otherwise.
func (r Resource) GroupVersion() string {
	if r.Group == "" {
		return r.Version
	}
	return r.Group + "/" + r.Version
}

// Builtin are the kinds served by default.
var Builtin = []Resource{
	{"", "v1", "namespaces", "Namespace", false},
	{"", "v1", "nodes", "Node", false},
	{"", "v1", "persistentvolumes", "PersistentVolume", false},
	{"", "v1", "pods", "Pod", true},
	{"", "v1", "services", "Service", true},
	{"", "v1", "configmaps", "ConfigMap", true},
	{"", "v1", "secrets", "Secret", true},
	{"", "v1", "persistentvolumeclaims", "PersistentVolumeClaim", true},
	{"", "v1", "events", "Event", true},
	{"", "v1", "resourcequotas", "ResourceQuota", true},
	{"", "v1", "limitranges", "LimitRange", true},
	{"", "v1", "serviceaccounts", "ServiceAccount", true},
	{"apps", "v1", "deployments", "Deployment", true},
	{"apps", "v1", "statefulsets", "StatefulSet", true},
	{"apps", "v1", "daemonsets", "DaemonSet", true},
	{"apps", "v1", "replicasets", "ReplicaSet", true},
	{"batch", "v1", "jobs", "Job", true},
	{"batch", "v1", "cronjobs", "CronJob", true},
	{"networking.k8s.io", "v1", "ingresses", "Ingress", true},
	{"networking.k8s.io", "v1", "ingressclasses", "IngressClass", false},
	{"networking.k8s.io", "v1", "networkpolicies", "NetworkPolicy", true},
	{"discovery.k8s.io", "v1", "endpointslices", "EndpointSlice", true},
	{"storage.k8s.io", "v1", "storageclasses", "StorageClass", false},
	{"rbac.authorization.k8s.io", "v1", "roles", "Role", true},
	{"rbac.authorization.k8s.io", "v1", "rolebindings", "RoleBinding", true},
	{"rbac.authorization.k8s.io", "v1", "clusterroles", "ClusterRole", false},
	{"rbac.authorization.k8s.io", "v1", "clusterrolebindings", "ClusterRoleBinding", false},
	{"admissionregistration.k8s.io", "v1", "validatingadmissionpolicies", "ValidatingAdmissionPolicy", false},
	{"admissionregistration.k8s.io", "v1", "validatingadmissionpolicybindings", "ValidatingAdmissionPolicyBinding", false},
	{"admissionregistration.k8s.io", "v1", "validatingwebhookconfigurations", "ValidatingWebhookConfiguration", false},
	{"apiextensions.k8s.io", "v1", "customresourcedefinitions", "CustomResourceDefinition", false},
}

// Request is one recorded call.
type Request struct {
	Method, Path, Query, ContentType string
	Header                           http.Header
	Body                             []byte
}

// Server is the fake API server.
type Server struct {
	*httptest.Server
	Token   string
	Version string

	mu        sync.Mutex
	resources []Resource
	objects   map[string]map[string]any // key: group/resource/namespace/name
	requests  []Request
	serial    int
	handle    func(w http.ResponseWriter, r *http.Request) bool
	deny      func(r *http.Request) string
}

// New starts a TLS fake API server accepting the bearer token.
func New(token string) *Server {
	s := &Server{Token: token, Version: "v1.31.2", resources: append([]Resource{}, Builtin...), objects: map[string]map[string]any{}}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	return s
}

// Handle sets what answers before the store; it returns false to fall
// through. Like Deny it may be set while Core's background reads arrive.
func (s *Server) Handle(f func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handle = f
}

// Deny sets what refuses requests: with 403 when it returns a message.
func (s *Server) Deny(f func(r *http.Request) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deny = f
}

// AddResource serves another kind, such as a custom resource.
func (s *Server) AddResource(r Resource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources = append(s.resources, r)
}

func (s *Server) find(group, version, name string) (Resource, bool) {
	for _, r := range s.resources {
		if r.Group == group && r.Version == version && r.Name == name {
			return r, true
		}
	}
	return Resource{}, false
}

func (s *Server) byKind(apiVersion, kind string) (Resource, bool) {
	for _, r := range s.resources {
		if r.GroupVersion() == apiVersion && r.Kind == kind {
			return r, true
		}
	}
	return Resource{}, false
}

func key(r Resource, ns, name string) string {
	if !r.Namespaced {
		ns = ""
	}
	return r.Group + "/" + r.Name + "/" + ns + "/" + name
}

// Put stores objects as they are (filling in metadata), for test setup.
func (s *Server) Put(objects ...map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range objects {
		r, ok := s.byKind(str(o["apiVersion"]), str(o["kind"]))
		if !ok {
			panic(fmt.Sprintf("kubefake: unknown kind %v %v", o["apiVersion"], o["kind"]))
		}
		md := meta(o)
		if r.Namespaced && str(md["namespace"]) == "" {
			md["namespace"] = "default"
		}
		s.stamp(o)
		s.objects[key(r, str(md["namespace"]), str(md["name"]))] = o
	}
}

// PutJSON is Put for objects written as JSON.
func (s *Server) PutJSON(docs ...string) {
	for _, d := range docs {
		var o map[string]any
		if err := json.Unmarshal([]byte(d), &o); err != nil {
			panic("kubefake: " + err.Error() + ": " + d)
		}
		s.Put(o)
	}
}

// Get returns a stored object, or nil.
func (s *Server) Get(apiVersion, kind, ns, name string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byKind(apiVersion, kind)
	if !ok {
		return nil
	}
	if r.Namespaced && ns == "" {
		ns = "default"
	}
	return clone(s.objects[key(r, ns, name)])
}

// List returns the stored objects of a kind, in any namespace when ns is
// empty.
func (s *Server) List(apiVersion, kind, ns string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byKind(apiVersion, kind)
	if !ok {
		return nil
	}
	return s.list(r, ns, "", "")
}

// Requests returns the recorded calls; Reset clears them.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request{}, s.requests...)
}

func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = nil
}

// Writes are the recorded calls that change something.
func (s *Server) Writes() []Request {
	out := []Request{}
	for _, r := range s.Requests() {
		if r.Method != "GET" && !strings.Contains(r.Query, "dryRun") {
			out = append(out, r)
		}
	}
	return out
}

func str(v any) string { s, _ := v.(string); return s }

func meta(o map[string]any) map[string]any {
	md, _ := o["metadata"].(map[string]any)
	if md == nil {
		md = map[string]any{}
		o["metadata"] = md
	}
	return md
}

func clone(o map[string]any) map[string]any {
	if o == nil {
		return nil
	}
	b, _ := json.Marshal(o)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func (s *Server) stamp(o map[string]any) {
	md := meta(o)
	s.serial++
	md["resourceVersion"] = strconv.Itoa(s.serial)
	if str(md["uid"]) == "" {
		md["uid"] = fmt.Sprintf("uid-%d", s.serial)
	}
	if str(md["creationTimestamp"]) == "" {
		md["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
	}
}

func status(w http.ResponseWriter, code int, reason, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "message": msg, "code": code})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, ContentType: r.Header.Get("Content-Type"), Header: r.Header.Clone(), Body: body})
	handle, deny := s.handle, s.deny
	s.mu.Unlock()
	if s.Token != "" && r.Header.Get("Authorization") != "Bearer "+s.Token {
		status(w, 401, "Unauthorized", "Unauthorized")
		return
	}
	if deny != nil {
		if msg := deny(r); msg != "" {
			status(w, 403, "Forbidden", msg)
			return
		}
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if handle != nil && handle(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	p := strings.Trim(r.URL.Path, "/")
	switch {
	case p == "version":
		_ = json.NewEncoder(w).Encode(map[string]string{"gitVersion": s.Version, "platform": "linux/amd64", "major": "1", "minor": "31"})
		return
	case p == "api":
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "APIVersions", "versions": []string{"v1"}})
		return
	case p == "apis":
		s.groups(w)
		return
	}
	parts := strings.Split(p, "/")
	var group, version string
	switch {
	case parts[0] == "api" && len(parts) >= 2:
		version, parts = parts[1], parts[2:]
	case parts[0] == "apis" && len(parts) >= 3:
		group, version, parts = parts[1], parts[2], parts[3:]
	default:
		status(w, 404, "NotFound", "the server could not find the requested resource")
		return
	}
	if len(parts) == 0 {
		s.discovery(w, group, version)
		return
	}
	ns := ""
	if parts[0] == "namespaces" && len(parts) >= 3 {
		ns, parts = parts[1], parts[2:]
	}
	s.mu.Lock()
	res, ok := s.find(group, version, parts[0])
	s.mu.Unlock()
	if !ok {
		status(w, 404, "NotFound", "the server could not find the requested resource")
		return
	}
	name, sub := "", ""
	if len(parts) > 1 {
		name = parts[1]
	}
	if len(parts) > 2 {
		sub = parts[2]
	}
	// A namespaced list or object under /namespaces/{ns} for a cluster
	// kind, or a namespace's own path.
	if res.Name == "namespaces" && ns != "" {
		name, ns = ns, ""
	}
	s.object(w, r, body, res, ns, name, sub)
}

func (s *Server) groups(w http.ResponseWriter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	groups := []map[string]any{}
	for _, r := range s.resources {
		if r.Group == "" || seen[r.GroupVersion()] {
			continue
		}
		seen[r.GroupVersion()] = true
		gv := map[string]string{"groupVersion": r.GroupVersion(), "version": r.Version}
		groups = append(groups, map[string]any{"name": r.Group, "versions": []any{gv}, "preferredVersion": gv})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"kind": "APIGroupList", "groups": groups})
}

func (s *Server) discovery(w http.ResponseWriter, group, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []map[string]any{}
	for _, r := range s.resources {
		if r.Group == group && r.Version == version {
			list = append(list, map[string]any{"name": r.Name, "kind": r.Kind, "namespaced": r.Namespaced, "verbs": []string{"get", "list", "create", "update", "patch", "delete"}})
		}
	}
	if len(list) == 0 {
		status(w, 404, "NotFound", "the server could not find the requested resource")
		return
	}
	gv := version
	if group != "" {
		gv = group + "/" + version
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"kind": "APIResourceList", "groupVersion": gv, "resources": list})
}

// list filters stored objects; the lock is held.
func (s *Server) list(r Resource, ns, labels, fields string) []map[string]any {
	prefix := r.Group + "/" + r.Name + "/"
	keys := []string{}
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := []map[string]any{}
	for _, k := range keys {
		o := s.objects[k]
		md := meta(o)
		if ns != "" && r.Namespaced && str(md["namespace"]) != ns {
			continue
		}
		if !selects(md, labels) || !fieldMatch(o, fields) {
			continue
		}
		out = append(out, clone(o))
	}
	return out
}

func selects(md map[string]any, selector string) bool {
	if selector == "" {
		return true
	}
	labels, _ := md["labels"].(map[string]any)
	for _, term := range strings.Split(selector, ",") {
		k, v, eq := strings.Cut(term, "=")
		if eq {
			if str(labels[k]) != v {
				return false
			}
		} else if _, ok := labels[k]; !ok {
			return false
		}
	}
	return true
}

func fieldMatch(o map[string]any, selector string) bool {
	if selector == "" {
		return true
	}
	for _, term := range strings.Split(selector, ",") {
		k, v, _ := strings.Cut(term, "=")
		var cur any = o
		for _, part := range strings.Split(k, ".") {
			m, _ := cur.(map[string]any)
			cur = m[part]
		}
		if fmt.Sprint(cur) != v {
			return false
		}
	}
	return true
}

func (s *Server) object(w http.ResponseWriter, r *http.Request, body []byte, res Resource, ns, name, sub string) {
	q := r.URL.Query()
	dry := q.Get("dryRun") == "All"
	s.mu.Lock()
	defer s.mu.Unlock()
	if res.Namespaced && ns != "" && res.Name != "namespaces" {
		if _, ok := s.objects[key(Resource{Name: "namespaces"}, "", ns)]; !ok && r.Method != "GET" {
			status(w, 404, "NotFound", fmt.Sprintf("namespaces %q not found", ns))
			return
		}
	}
	k := key(res, ns, name)
	switch {
	case r.Method == "GET" && name == "":
		items := s.list(res, ns, q.Get("labelSelector"), q.Get("fieldSelector"))
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": res.Kind + "List", "apiVersion": res.GroupVersion(), "metadata": map[string]any{"resourceVersion": strconv.Itoa(s.serial)}, "items": items})
	case r.Method == "GET":
		o, ok := s.objects[k]
		if !ok {
			status(w, 404, "NotFound", fmt.Sprintf("%s %q not found", res.Name, name))
			return
		}
		if sub == "status" || sub == "" {
			_ = json.NewEncoder(w).Encode(o)
			return
		}
		status(w, 404, "NotFound", "unknown subresource "+sub)
	case r.Method == "POST" && name == "":
		var o map[string]any
		if err := json.Unmarshal(body, &o); err != nil {
			status(w, 400, "BadRequest", "invalid JSON: "+err.Error())
			return
		}
		md := meta(o)
		if res.Namespaced {
			md["namespace"] = ns
		}
		if str(md["name"]) == "" && str(md["generateName"]) != "" {
			md["name"] = str(md["generateName"]) + strconv.Itoa(s.serial+1)
		}
		k = key(res, ns, str(md["name"]))
		if _, ok := s.objects[k]; ok {
			status(w, 409, "AlreadyExists", fmt.Sprintf("%s %q already exists", res.Name, md["name"]))
			return
		}
		o["apiVersion"], o["kind"] = res.GroupVersion(), res.Kind
		s.stamp(o)
		if !dry {
			s.objects[k] = o
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(o)
	case r.Method == "PUT":
		var o map[string]any
		if err := json.Unmarshal(body, &o); err != nil {
			status(w, 400, "BadRequest", "invalid JSON")
			return
		}
		old, ok := s.objects[k]
		if !ok {
			status(w, 404, "NotFound", fmt.Sprintf("%s %q not found", res.Name, name))
			return
		}
		if rv := str(meta(o)["resourceVersion"]); rv != "" && rv != str(meta(old)["resourceVersion"]) {
			status(w, 409, "Conflict", "the object has been modified; please apply your changes to the latest version and try again")
			return
		}
		meta(o)["uid"], meta(o)["creationTimestamp"] = meta(old)["uid"], meta(old)["creationTimestamp"]
		if res.Namespaced {
			meta(o)["namespace"] = ns
		}
		o["apiVersion"], o["kind"] = res.GroupVersion(), res.Kind
		s.stamp(o)
		if !dry {
			s.objects[k] = o
		}
		_ = json.NewEncoder(w).Encode(o)
	case r.Method == "PATCH":
		var patch map[string]any
		if err := json.Unmarshal(body, &patch); err != nil {
			status(w, 400, "BadRequest", "patches must be JSON in this fake")
			return
		}
		old, ok := s.objects[k]
		apply := strings.HasPrefix(r.Header.Get("Content-Type"), "application/apply-patch")
		if !ok && !apply {
			status(w, 404, "NotFound", fmt.Sprintf("%s %q not found", res.Name, name))
			return
		}
		var o map[string]any
		if apply {
			// Server-side apply: the applied fields are merged into the
			// object, keeping fields other managers set (this fake does
			// not track field ownership, so it never removes fields).
			o = clone(patch)
			if ok {
				o = merge(clone(old), patch).(map[string]any)
			}
		} else if strings.HasPrefix(r.Header.Get("Content-Type"), "application/strategic-merge-patch") {
			o = strategic(clone(old), patch).(map[string]any)
		} else {
			o = merge(clone(old), patch).(map[string]any)
		}
		if res.Namespaced {
			meta(o)["namespace"] = ns
		}
		meta(o)["name"] = name
		o["apiVersion"], o["kind"] = res.GroupVersion(), res.Kind
		s.stamp(o)
		if !dry {
			s.objects[k] = o
		}
		if !ok {
			w.WriteHeader(201)
		}
		_ = json.NewEncoder(w).Encode(o)
	case r.Method == "DELETE" && name != "":
		o, ok := s.objects[k]
		if !ok {
			status(w, 404, "NotFound", fmt.Sprintf("%s %q not found", res.Name, name))
			return
		}
		if !dry {
			delete(s.objects, k)
			if res.Name == "namespaces" {
				for other := range s.objects {
					if strings.Contains(other, "/"+name+"/") && strings.Count(other, "/") == 3 && strings.Split(other, "/")[2] == name {
						delete(s.objects, other)
					}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(o)
	default:
		status(w, 405, "MethodNotAllowed", "method not allowed")
	}
}

// strategic is a merge patch that merges lists of objects by name, as
// Kubernetes does for containers, ports and volumes.
func strategic(dst any, patch any) any {
	if pl, ok := patch.([]any); ok {
		dl, ok := dst.([]any)
		if !ok || len(pl) == 0 {
			return patch
		}
		out := append([]any{}, dl...)
		for _, p := range pl {
			pm, ok := p.(map[string]any)
			name, named := pm["name"].(string)
			if !ok || !named {
				return patch
			}
			found := false
			for i, d := range out {
				if dm, ok := d.(map[string]any); ok && dm["name"] == name {
					out[i], found = strategic(dm, pm), true
				}
			}
			if !found {
				out = append(out, pm)
			}
		}
		return out
	}
	p, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	d, ok := dst.(map[string]any)
	if !ok {
		d = map[string]any{}
	}
	for k, v := range p {
		if v == nil {
			delete(d, k)
			continue
		}
		d[k] = strategic(d[k], v)
	}
	return d
}

// merge applies a JSON merge patch.
func merge(dst any, patch any) any {
	p, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	d, ok := dst.(map[string]any)
	if !ok {
		d = map[string]any{}
	}
	for k, v := range p {
		if v == nil {
			delete(d, k)
			continue
		}
		d[k] = merge(d[k], v)
	}
	return d
}
