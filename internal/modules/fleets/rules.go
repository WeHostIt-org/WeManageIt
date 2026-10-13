package fleets

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/registries"
)

// Rules are what a governance policy requires of the environments in its
// groups. Empty rules allow everything.
type Rules struct {
	Registries RegistryRules   `json:"registries"`
	Docker     DockerRules     `json:"docker"`
	Kubernetes KubernetesRules `json:"kubernetes"`
	// SelfService limits what non-administrators deploy from the
	// application catalog.
	SelfService SelfServiceRules `json:"selfService"`
}

// RegistryRules govern where images come from.
type RegistryRules struct {
	// Allowed are registry hosts (docker.io, ghcr.io, registry.example.org);
	// empty allows any.
	Allowed       []string `json:"allowed"`
	RequireDigest bool     `json:"requireDigest"`
	ForbidLatest  bool     `json:"forbidLatest"`
}

// DockerRules are Docker setup policies for Compose deployments.
type DockerRules struct {
	ForbidPrivileged     bool     `json:"forbidPrivileged"`
	ForbidHostNamespaces bool     `json:"forbidHostNamespaces"`
	ForbidBindMounts     bool     `json:"forbidBindMounts"`
	AllowedBindPaths     []string `json:"allowedBindPaths"`
	ForbidDevices        bool     `json:"forbidDevices"`
	ForbidCapabilities   bool     `json:"forbidCapabilities"`
	ForbidSysctls        bool     `json:"forbidSysctls"`
	RequireRestartPolicy bool     `json:"requireRestartPolicy"`
	RequireMemoryLimit   bool     `json:"requireMemoryLimit"`
	RequiredLabels       []string `json:"requiredLabels"`
}

// KubernetesRules are Kubernetes setup policies for manifests and the
// workloads running in a cluster.
type KubernetesRules struct {
	ForbidDefaultNamespace bool     `json:"forbidDefaultNamespace"`
	AllowedNamespaces      []string `json:"allowedNamespaces"`
	ForbidPrivileged       bool     `json:"forbidPrivileged"`
	ForbidHostNamespaces   bool     `json:"forbidHostNamespaces"`
	ForbidHostPath         bool     `json:"forbidHostPath"`
	RequireResourceLimits  bool     `json:"requireResourceLimits"`
	RequireNonRoot         bool     `json:"requireNonRoot"`
	AllowedServiceTypes    []string `json:"allowedServiceTypes"`
	RequiredLabels         []string `json:"requiredLabels"`
}

// SelfServiceRules are guardrails for catalog deployments by people who are
// not administrators.
type SelfServiceRules struct {
	// Disabled stops self-service deployments to the group.
	Disabled bool `json:"disabled"`
	// MaxPerUser limits each person's catalog deployments in the group; 0
	// is unlimited.
	MaxPerUser int `json:"maxPerUser"`
	// AllowedCatalogs limits which catalogs deploy here; empty allows all.
	AllowedCatalogs []string `json:"allowedCatalogs"`
	// RequireApproval holds deployments until an administrator approves.
	RequireApproval bool `json:"requireApproval"`
	// NamePrefix is required at the start of project or namespace names.
	NamePrefix string `json:"namePrefix"`
}

// Finding is one way a definition or workload breaks a rule.
type Finding struct {
	Rule     string `json:"rule"`
	Resource string `json:"resource"`
	Message  string `json:"message"`
}

func (r *Rules) normalize() error {
	r.Registries.Allowed = normalizeHosts(r.Registries.Allowed)
	r.Docker.AllowedBindPaths = unique(r.Docker.AllowedBindPaths)
	r.Docker.RequiredLabels = unique(r.Docker.RequiredLabels)
	r.Kubernetes.AllowedNamespaces = unique(r.Kubernetes.AllowedNamespaces)
	r.Kubernetes.AllowedServiceTypes = unique(r.Kubernetes.AllowedServiceTypes)
	r.Kubernetes.RequiredLabels = unique(r.Kubernetes.RequiredLabels)
	r.SelfService.AllowedCatalogs = unique(r.SelfService.AllowedCatalogs)
	r.SelfService.NamePrefix = strings.TrimSpace(r.SelfService.NamePrefix)
	for _, p := range r.Docker.AllowedBindPaths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
			return fmt.Errorf("Allowed bind paths must be absolute and clean, such as /srv/data; %q is not", p)
		}
	}
	for _, t := range r.Kubernetes.AllowedServiceTypes {
		switch t {
		case "ClusterIP", "NodePort", "LoadBalancer", "ExternalName":
		default:
			return fmt.Errorf("Unknown service type %q", t)
		}
	}
	if r.SelfService.MaxPerUser < 0 || r.SelfService.MaxPerUser > 1000 {
		return errors.New("Limit self-service deployments to 0–1000 per person")
	}
	if len(r.SelfService.NamePrefix) > 20 {
		return errors.New("Keep the name prefix to 20 characters")
	}
	if len(r.Registries.Allowed)+len(r.Docker.AllowedBindPaths)+len(r.Docker.RequiredLabels)+len(r.Kubernetes.AllowedNamespaces)+len(r.Kubernetes.RequiredLabels) > 200 {
		return errors.New("Use at most 200 list entries across the rules")
	}
	return nil
}

func normalizeHosts(hosts []string) []string {
	out := []string{}
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
		h = strings.TrimRight(h, "/")
		switch h {
		case "docker.io", "index.docker.io", "registry-1.docker.io", "hub.docker.com":
			h = "docker.io"
		}
		if h != "" {
			out = append(out, h)
		}
	}
	return unique(out)
}

// CheckImage applies registry rules to one image reference.
func (r RegistryRules) CheckImage(resource, image string) []Finding {
	out := []Finding{}
	if image == "" {
		return out
	}
	if strings.Contains(image, "$") {
		if len(r.Allowed) > 0 || r.RequireDigest || r.ForbidLatest {
			out = append(out, Finding{"registries", resource, "Image " + image + " is set from a variable, so its registry cannot be verified"})
		}
		return out
	}
	if len(r.Allowed) > 0 {
		host := registries.ImageHost(image)
		ok := false
		for _, a := range r.Allowed {
			ok = ok || host == a
		}
		if !ok {
			out = append(out, Finding{"registries", resource, fmt.Sprintf("Image %s comes from %s, which is not an allowed registry (%s)", image, host, strings.Join(r.Allowed, ", "))})
		}
	}
	name, digest, _ := strings.Cut(image, "@")
	if r.RequireDigest && digest == "" {
		out = append(out, Finding{"registries", resource, "Image " + image + " is not pinned by digest"})
	}
	tag := ""
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		tag = name[i+1:]
	}
	if r.ForbidLatest && digest == "" && (tag == "" || tag == "latest") {
		out = append(out, Finding{"registries", resource, "Image " + image + " uses the latest tag"})
	}
	return out
}

// CheckCompose applies registry and Docker rules to Compose files. Files
// that are not valid YAML are reported rather than skipped.
func (r Rules) CheckCompose(files ...string) []Finding {
	out := []Finding{}
	services := map[string]map[string]any{}
	for _, f := range files {
		var doc struct {
			Services map[string]map[string]any `yaml:"services"`
		}
		if err := yaml.Unmarshal([]byte(f), &doc); err != nil {
			return append(out, Finding{"compose", "", "The Compose file is not valid YAML: " + err.Error()})
		}
		for name, s := range doc.Services {
			if services[name] == nil {
				services[name] = map[string]any{}
			}
			for k, v := range s {
				services[name][k] = v
			}
		}
	}
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	d := r.Docker
	for _, name := range names {
		s := services[name]
		res := "service " + name
		add := func(rule, msg string) { out = append(out, Finding{rule, res, msg}) }
		if image, _ := s["image"].(string); image != "" {
			out = append(out, r.Registries.CheckImage(res, image)...)
		}
		if d.ForbidPrivileged {
			if b, _ := s["privileged"].(bool); b {
				add("docker.privileged", "Runs privileged")
			}
			for _, opt := range strings2(s["security_opt"]) {
				if strings.HasSuffix(opt, "unconfined") || strings.HasSuffix(opt, "=unconfined") {
					add("docker.privileged", "Disables a security profile ("+opt+")")
				}
			}
		}
		if d.ForbidHostNamespaces {
			for _, key := range []string{"network_mode", "pid", "ipc", "userns_mode", "uts"} {
				if v, _ := s[key].(string); v == "host" {
					add("docker.hostNamespaces", "Shares the host's "+strings.TrimSuffix(key, "_mode")+" namespace")
				}
			}
		}
		if d.ForbidBindMounts || len(d.AllowedBindPaths) > 0 {
			for _, src := range bindSources(s["volumes"]) {
				if d.ForbidBindMounts && !allowedPath(src, d.AllowedBindPaths) {
					add("docker.bindMounts", "Mounts host path "+src)
				}
			}
		}
		if d.ForbidDevices && (len(strings2(s["devices"])) > 0 || s["device_cgroup_rules"] != nil) {
			add("docker.devices", "Maps host devices")
		}
		if d.ForbidCapabilities && len(strings2(s["cap_add"])) > 0 {
			add("docker.capabilities", "Adds capabilities "+strings.Join(strings2(s["cap_add"]), ", "))
		}
		if d.ForbidSysctls && s["sysctls"] != nil {
			add("docker.sysctls", "Sets kernel parameters (sysctls)")
		}
		if d.RequireRestartPolicy {
			restart, _ := s["restart"].(string)
			deploy, _ := s["deploy"].(map[string]any)
			if (restart == "" || restart == "no") && (deploy == nil || deploy["restart_policy"] == nil) {
				add("docker.restartPolicy", "Has no restart policy")
			}
		}
		if d.RequireMemoryLimit && s["mem_limit"] == nil && !hasPath(s, "deploy", "resources", "limits", "memory") {
			add("docker.memoryLimit", "Has no memory limit")
		}
		labels := labelSet(s["labels"])
		for _, l := range d.RequiredLabels {
			if _, ok := labels[l]; !ok {
				add("docker.labels", "Is missing label "+l)
			}
		}
	}
	return out
}

func strings2(v any) []string {
	out := []string{}
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			switch s := e.(type) {
			case string:
				out = append(out, s)
			case map[string]any:
				// Long syntax: devices and other objects count as entries.
				out = append(out, fmt.Sprint(s["source"]))
			}
		}
	case map[string]any:
		for k := range t {
			out = append(out, k)
		}
		sort.Strings(out)
	}
	return out
}

// bindSources lists the host paths a service's volumes mount.
func bindSources(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, e := range list {
		switch t := e.(type) {
		case string:
			src, _, ok := strings.Cut(t, ":")
			if ok && (strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") || strings.HasPrefix(src, "$")) {
				out = append(out, src)
			}
		case map[string]any:
			if typ, _ := t["type"].(string); typ == "bind" {
				src, _ := t["source"].(string)
				out = append(out, src)
			}
		}
	}
	return out
}

func allowedPath(src string, allowed []string) bool {
	if !strings.HasPrefix(src, "/") {
		return false
	}
	clean := path.Clean(src)
	for _, a := range allowed {
		if clean == a || strings.HasPrefix(clean, strings.TrimRight(a, "/")+"/") {
			return true
		}
	}
	return false
}

func hasPath(m map[string]any, keys ...string) bool {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		if cur, ok = mm[k]; !ok || cur == nil {
			return false
		}
	}
	return true
}

func labelSet(v any) map[string]bool {
	out := map[string]bool{}
	switch t := v.(type) {
	case map[string]any:
		for k := range t {
			out[k] = true
		}
	case []any:
		for _, e := range t {
			if s, ok := e.(string); ok {
				k, _, _ := strings.Cut(s, "=")
				out[k] = true
			}
		}
	}
	return out
}

// Manifest is one Kubernetes object.
type Manifest struct {
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	Namespace string         `json:"namespace"`
	Object    map[string]any `json:"-"`
}

// ParseManifests splits multi-document YAML (or a JSON object or List)
// into objects. namespace fills in objects without one, except
// cluster-scoped kinds.
func ParseManifests(text, namespace string) ([]Manifest, error) {
	out := []Manifest{}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	for {
		var obj map[string]any
		err := dec.Decode(&obj)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("The manifest is not valid YAML: %s", err)
		}
		if obj == nil {
			continue
		}
		items := []map[string]any{obj}
		if kind, _ := obj["kind"].(string); strings.HasSuffix(kind, "List") {
			items = nil
			list, _ := obj["items"].([]any)
			for _, i := range list {
				if o, ok := i.(map[string]any); ok {
					items = append(items, o)
				}
			}
		}
		for _, o := range items {
			kind, _ := o["kind"].(string)
			api, _ := o["apiVersion"].(string)
			meta, _ := o["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			if kind == "" || api == "" || name == "" {
				return nil, errors.New("Every manifest object needs apiVersion, kind and metadata.name")
			}
			ns, _ := meta["namespace"].(string)
			if ns == "" && !clusterScoped[kind] {
				ns = namespace
				if ns == "" {
					ns = "default"
				}
				meta["namespace"] = ns
			}
			out = append(out, Manifest{Kind: kind, Name: name, Namespace: ns, Object: o})
		}
		if len(out) > 200 {
			return nil, errors.New("Use at most 200 objects per manifest")
		}
	}
	if len(out) == 0 {
		return nil, errors.New("The manifest declares no objects")
	}
	return out, nil
}

var clusterScoped = map[string]bool{"Namespace": true, "ClusterRole": true, "ClusterRoleBinding": true, "PersistentVolume": true,
	"StorageClass": true, "CustomResourceDefinition": true, "IngressClass": true, "PriorityClass": true}

// podSpec finds the pod template of workload kinds.
func podSpec(o map[string]any) map[string]any {
	kind, _ := o["kind"].(string)
	var keys []string
	switch kind {
	case "Pod":
		keys = []string{"spec"}
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "ReplicationController":
		keys = []string{"spec", "template", "spec"}
	case "CronJob":
		keys = []string{"spec", "jobTemplate", "spec", "template", "spec"}
	default:
		return nil
	}
	var cur any = o
	for _, k := range keys {
		m, _ := cur.(map[string]any)
		if m == nil {
			return nil
		}
		cur = m[k]
	}
	spec, _ := cur.(map[string]any)
	return spec
}

// CheckManifests applies registry and Kubernetes rules to objects.
func (r Rules) CheckManifests(objects []Manifest) []Finding {
	out := []Finding{}
	k := r.Kubernetes
	for _, m := range objects {
		res := strings.ToLower(m.Kind) + " " + m.Name
		if m.Namespace != "" {
			res = m.Namespace + "/" + res
		}
		add := func(rule, msg string) { out = append(out, Finding{rule, res, msg}) }
		if m.Namespace != "" {
			if k.ForbidDefaultNamespace && m.Namespace == "default" {
				add("kubernetes.namespace", "Is in the default namespace")
			}
			if len(k.AllowedNamespaces) > 0 && !contains(k.AllowedNamespaces, m.Namespace) {
				add("kubernetes.namespace", "Namespace "+m.Namespace+" is not allowed")
			}
		}
		meta, _ := m.Object["metadata"].(map[string]any)
		labels := labelSet(meta["labels"])
		for _, l := range k.RequiredLabels {
			if !labels[l] {
				add("kubernetes.labels", "Is missing label "+l)
			}
		}
		if m.Kind == "Service" && len(k.AllowedServiceTypes) > 0 {
			spec, _ := m.Object["spec"].(map[string]any)
			t, _ := spec["type"].(string)
			if t == "" {
				t = "ClusterIP"
			}
			if !contains(k.AllowedServiceTypes, t) {
				add("kubernetes.serviceType", "Service type "+t+" is not allowed")
			}
		}
		spec := podSpec(m.Object)
		if spec == nil {
			continue
		}
		if k.ForbidHostNamespaces {
			for _, key := range []string{"hostNetwork", "hostPID", "hostIPC"} {
				if b, _ := spec[key].(bool); b {
					add("kubernetes.hostNamespaces", "Sets "+key)
				}
			}
		}
		if k.ForbidHostPath {
			vols, _ := spec["volumes"].([]any)
			for _, v := range vols {
				if vm, _ := v.(map[string]any); vm != nil && vm["hostPath"] != nil {
					add("kubernetes.hostPath", fmt.Sprintf("Mounts a hostPath volume (%v)", vm["name"]))
				}
			}
		}
		podSecurity, _ := spec["securityContext"].(map[string]any)
		podNonRoot, _ := podSecurity["runAsNonRoot"].(bool)
		for _, key := range []string{"initContainers", "containers"} {
			list, _ := spec[key].([]any)
			for _, c := range list {
				cm, _ := c.(map[string]any)
				if cm == nil {
					continue
				}
				cname, _ := cm["name"].(string)
				cres := res + " container " + cname
				image, _ := cm["image"].(string)
				out = append(out, r.Registries.CheckImage(cres, image)...)
				sc, _ := cm["securityContext"].(map[string]any)
				if k.ForbidPrivileged {
					if b, _ := sc["privileged"].(bool); b {
						out = append(out, Finding{"kubernetes.privileged", cres, "Runs privileged"})
					}
					if b, ok := sc["allowPrivilegeEscalation"].(bool); ok && b {
						out = append(out, Finding{"kubernetes.privileged", cres, "Allows privilege escalation"})
					}
				}
				if k.RequireNonRoot {
					nonRoot, set := sc["runAsNonRoot"].(bool)
					if !(nonRoot || (!set && podNonRoot)) {
						out = append(out, Finding{"kubernetes.nonRoot", cres, "Does not require a non-root user (runAsNonRoot)"})
					}
				}
				if k.RequireResourceLimits && key == "containers" && !(hasPath(cm, "resources", "limits", "memory") && hasPath(cm, "resources", "limits", "cpu")) {
					out = append(out, Finding{"kubernetes.limits", cres, "Has no CPU and memory limits"})
				}
			}
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, e := range list {
		if e == v {
			return true
		}
	}
	return false
}

// merge combines the rules of several policies: lists of allowed values
// intersect, so the strictest policy wins.
func merge(all []Rules) Rules {
	var out Rules
	for i, r := range all {
		if i == 0 {
			out = r
			continue
		}
		out.Registries.Allowed = intersect(out.Registries.Allowed, r.Registries.Allowed)
		out.Registries.RequireDigest = out.Registries.RequireDigest || r.Registries.RequireDigest
		out.Registries.ForbidLatest = out.Registries.ForbidLatest || r.Registries.ForbidLatest
		d, o := &out.Docker, r.Docker
		d.ForbidPrivileged = d.ForbidPrivileged || o.ForbidPrivileged
		d.ForbidHostNamespaces = d.ForbidHostNamespaces || o.ForbidHostNamespaces
		d.ForbidBindMounts = d.ForbidBindMounts || o.ForbidBindMounts
		d.AllowedBindPaths = intersect(d.AllowedBindPaths, o.AllowedBindPaths)
		d.ForbidDevices = d.ForbidDevices || o.ForbidDevices
		d.ForbidCapabilities = d.ForbidCapabilities || o.ForbidCapabilities
		d.ForbidSysctls = d.ForbidSysctls || o.ForbidSysctls
		d.RequireRestartPolicy = d.RequireRestartPolicy || o.RequireRestartPolicy
		d.RequireMemoryLimit = d.RequireMemoryLimit || o.RequireMemoryLimit
		d.RequiredLabels = unique(append(d.RequiredLabels, o.RequiredLabels...))
		k, ko := &out.Kubernetes, r.Kubernetes
		k.ForbidDefaultNamespace = k.ForbidDefaultNamespace || ko.ForbidDefaultNamespace
		k.AllowedNamespaces = intersect(k.AllowedNamespaces, ko.AllowedNamespaces)
		k.ForbidPrivileged = k.ForbidPrivileged || ko.ForbidPrivileged
		k.ForbidHostNamespaces = k.ForbidHostNamespaces || ko.ForbidHostNamespaces
		k.ForbidHostPath = k.ForbidHostPath || ko.ForbidHostPath
		k.RequireResourceLimits = k.RequireResourceLimits || ko.RequireResourceLimits
		k.RequireNonRoot = k.RequireNonRoot || ko.RequireNonRoot
		k.AllowedServiceTypes = intersect(k.AllowedServiceTypes, ko.AllowedServiceTypes)
		k.RequiredLabels = unique(append(k.RequiredLabels, ko.RequiredLabels...))
		s, so := &out.SelfService, r.SelfService
		s.Disabled = s.Disabled || so.Disabled
		if so.MaxPerUser > 0 && (s.MaxPerUser == 0 || so.MaxPerUser < s.MaxPerUser) {
			s.MaxPerUser = so.MaxPerUser
		}
		s.AllowedCatalogs = intersect(s.AllowedCatalogs, so.AllowedCatalogs)
		s.RequireApproval = s.RequireApproval || so.RequireApproval
		if so.NamePrefix != "" {
			s.NamePrefix = so.NamePrefix
		}
	}
	return out
}

// intersect keeps values allowed by both lists; an empty list allows all.
// Two lists with nothing in common allow nothing, which a placeholder keeps
// from reading as "allow all".
func intersect(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	out := []string{}
	for _, v := range a {
		if contains(b, v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return []string{"(none)"}
	}
	return out
}
