package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Applications: a guided form becomes a workload with its Service,
// Ingress and volume claims. The form is kept on the workload
// (wemanageit.io/application-spec), so the application can be opened in
// the same form again. Every object carries wemanageit.io/application, so
// inspecting and removing find them all; app.kubernetes.io/part-of groups
// applications into a stack.

const (
	appLabel    = "wemanageit.io/application"
	specAnno    = "wemanageit.io/application-spec"
	partOfLabel = "app.kubernetes.io/part-of"
	nameLabel   = "app.kubernetes.io/name"
)

// AppEnv is one environment variable: a value, or a key of a ConfigMap or
// Secret.
type AppEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// From is ConfigMap or Secret, with Source and Key.
	From   string `json:"from"`
	Source string `json:"source"`
	Key    string `json:"key"`
}

// AppEnvFrom reads every key of a ConfigMap or Secret as variables.
type AppEnvFrom struct {
	From   string `json:"from"`
	Source string `json:"source"`
	Prefix string `json:"prefix"`
}

type AppPort struct {
	Name     string `json:"name"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

// AppVolume is a folder kept in a volume. Type is claim (a new claim),
// existing (an existing claim), configmap, secret or scratch (emptyDir).
type AppVolume struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	MountPath    string   `json:"mountPath"`
	ReadOnly     bool     `json:"readOnly"`
	Size         string   `json:"size"`
	StorageClass string   `json:"storageClass"`
	AccessMode   string   `json:"accessMode"`
	Source       string   `json:"source"`
	Keys         []string `json:"keys"`
}

type AppIngress struct {
	Host      string `json:"host"`
	Path      string `json:"path"`
	Class     string `json:"class"`
	TLSSecret string `json:"tlsSecret"`
	// TLS without a Secret uses the controller's certificate.
	TLS bool `json:"tls"`
}

type AppResources struct {
	RequestCPU    string `json:"requestCpu"`
	RequestMemory string `json:"requestMemory"`
	LimitCPU      string `json:"limitCpu"`
	LimitMemory   string `json:"limitMemory"`
}

type AppHealth struct {
	Path string `json:"path"`
	Port int    `json:"port"`
}

// AppSpec is the guided application form.
type AppSpec struct {
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Image      string            `json:"image"`
	Replicas   int               `json:"replicas"`
	Stack      string            `json:"stack"`
	Command    []string          `json:"command"`
	Args       []string          `json:"args"`
	Env        []AppEnv          `json:"env"`
	EnvFrom    []AppEnvFrom      `json:"envFrom"`
	Ports      []AppPort         `json:"ports"`
	Expose     string            `json:"expose"`
	Ingress    *AppIngress       `json:"ingress"`
	Volumes    []AppVolume       `json:"volumes"`
	Resources  AppResources      `json:"resources"`
	Health     *AppHealth        `json:"health"`
	PullSecret string            `json:"pullSecret"`
	Labels     map[string]string `json:"labels"`
}

var imageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._\-/:@]{0,254}$`)

func (s *AppSpec) validate() error {
	switch {
	case !dnsLabel.MatchString(s.Name) || len(s.Name) > 50:
		return errors.New("An application name is lower-case letters, digits and dashes, up to 50 characters")
	case !imageRef.MatchString(s.Image):
		return errors.New("Give an image such as nginx:1.27 or registry.example.com/team/app:2.1")
	case s.Kind != "Deployment" && s.Kind != "StatefulSet" && s.Kind != "DaemonSet":
		return errors.New("kind is Deployment, StatefulSet or DaemonSet")
	case s.Replicas < 0 || s.Replicas > 1000:
		return errors.New("Replicas are 0 to 1000")
	case s.Stack != "" && !dnsLabel.MatchString(s.Stack):
		return errors.New("A stack name is lower-case letters, digits and dashes")
	case s.PullSecret != "" && !dnsName.MatchString(s.PullSecret):
		return errors.New("Invalid pull Secret")
	case s.Expose != "" && s.Expose != "ClusterIP" && s.Expose != "NodePort" && s.Expose != "LoadBalancer":
		return errors.New("expose is ClusterIP, NodePort or LoadBalancer, or empty")
	case (s.Expose != "" || s.Ingress != nil) && len(s.Ports) == 0:
		return errors.New("Exposing an application needs a port")
	case s.Ingress != nil && s.Expose == "":
		return errors.New("An Ingress needs the application exposed as a Service")
	case len(s.Env) > 200 || len(s.Volumes) > 50 || len(s.Ports) > 50 || len(s.Command) > 50 || len(s.Args) > 100:
		return errors.New("Too many variables, volumes, ports or arguments")
	}
	if err := validLabels(s.Labels); err != nil {
		return err
	}
	if err := validQuantities(map[string]string{"CPU request": s.Resources.RequestCPU, "Memory request": s.Resources.RequestMemory, "CPU limit": s.Resources.LimitCPU, "Memory limit": s.Resources.LimitMemory}); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range s.Env {
		if !envName.MatchString(e.Name) || seen[e.Name] {
			return fmt.Errorf("Variable %q is invalid or repeated", e.Name)
		}
		seen[e.Name] = true
		if e.From != "" && (e.From != "ConfigMap" && e.From != "Secret" || !dnsName.MatchString(e.Source) || !configKey.MatchString(e.Key)) {
			return fmt.Errorf("Variable %s needs a ConfigMap or Secret and a key", e.Name)
		}
	}
	for _, e := range s.EnvFrom {
		if e.From != "ConfigMap" && e.From != "Secret" || !dnsName.MatchString(e.Source) || e.Prefix != "" && !envName.MatchString(e.Prefix) {
			return errors.New("Every variable source names a ConfigMap or Secret")
		}
	}
	ports := map[string]bool{}
	for _, p := range s.Ports {
		if p.Port < 1 || p.Port > 65535 || p.Name != "" && !portName.MatchString(p.Name) || ports[strconv.Itoa(p.Port)] {
			return fmt.Errorf("Port %d is invalid or repeated", p.Port)
		}
		ports[strconv.Itoa(p.Port)] = true
		if p.Protocol != "" && p.Protocol != "TCP" && p.Protocol != "UDP" {
			return errors.New("Ports are TCP or UDP")
		}
	}
	names, paths := map[string]bool{}, map[string]bool{}
	for _, v := range s.Volumes {
		if !dnsLabel.MatchString(v.Name) || names[v.Name] {
			return fmt.Errorf("Volume name %q is invalid or repeated", v.Name)
		}
		names[v.Name] = true
		if !mountPath.MatchString(v.MountPath) || strings.Contains(v.MountPath, "..") || paths[v.MountPath] {
			return fmt.Errorf("Volume %s needs its own absolute folder", v.Name)
		}
		paths[v.MountPath] = true
		switch v.Type {
		case "claim":
			if !quantity.MatchString(v.Size) {
				return fmt.Errorf("Volume %s needs a size such as 10Gi", v.Name)
			}
			if v.AccessMode != "" && !slices.Contains(accessModes, v.AccessMode) {
				return fmt.Errorf("Volume %s: unknown access mode", v.Name)
			}
			if v.StorageClass != "" && !dnsName.MatchString(v.StorageClass) {
				return fmt.Errorf("Volume %s: invalid storage class", v.Name)
			}
			if s.Kind == "DaemonSet" {
				return errors.New("DaemonSets run on every node and cannot share a new claim; use an existing ReadWriteMany claim")
			}
		case "existing", "configmap", "secret":
			if !dnsName.MatchString(v.Source) {
				return fmt.Errorf("Volume %s names its claim, ConfigMap or Secret", v.Name)
			}
		case "scratch":
		default:
			return errors.New("Volume types are claim, existing, configmap, secret and scratch")
		}
	}
	if s.Ingress != nil {
		in := s.Ingress
		if in.Host != "" && !hostname.MatchString(in.Host) {
			return errors.New("The Ingress host is not a host name")
		}
		if in.Path == "" {
			in.Path = "/"
		}
		if !strings.HasPrefix(in.Path, "/") {
			return errors.New("The Ingress path starts with /")
		}
	}
	if s.Health != nil && (s.Health.Port < 1 || s.Health.Port > 65535 || !strings.HasPrefix(s.Health.Path, "/")) {
		return errors.New("The health check needs a path starting with / and a port")
	}
	return nil
}

// Render turns an application form into its objects.
func (s AppSpec) Render(ns string) ([]map[string]any, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	labels := map[string]any{appLabel: s.Name, nameLabel: s.Name}
	if s.Stack != "" {
		labels[partOfLabel] = s.Stack
	}
	for k, v := range s.Labels {
		labels[k] = v
	}
	meta := func(name string) map[string]any {
		l := map[string]any{}
		for k, v := range labels {
			l[k] = v
		}
		return map[string]any{"name": name, "namespace": ns, "labels": l}
	}
	container := map[string]any{"name": s.Name, "image": s.Image}
	if len(s.Command) > 0 {
		container["command"] = anyList(s.Command)
	}
	if len(s.Args) > 0 {
		container["args"] = anyList(s.Args)
	}
	env := []any{}
	for _, e := range s.Env {
		if e.From == "" {
			env = append(env, map[string]any{"name": e.Name, "value": e.Value})
			continue
		}
		ref := map[bool]string{false: "configMapKeyRef", true: "secretKeyRef"}[e.From == "Secret"]
		env = append(env, map[string]any{"name": e.Name, "valueFrom": map[string]any{ref: map[string]any{"name": e.Source, "key": e.Key}}})
	}
	if len(env) > 0 {
		container["env"] = env
	}
	envFrom := []any{}
	for _, e := range s.EnvFrom {
		ref := map[bool]string{false: "configMapRef", true: "secretRef"}[e.From == "Secret"]
		entry := map[string]any{ref: map[string]any{"name": e.Source}}
		if e.Prefix != "" {
			entry["prefix"] = e.Prefix
		}
		envFrom = append(envFrom, entry)
	}
	if len(envFrom) > 0 {
		container["envFrom"] = envFrom
	}
	if len(s.Ports) > 0 {
		ports := []any{}
		for _, p := range s.Ports {
			port := map[string]any{"containerPort": p.Port, "protocol": firstOf(p.Protocol, "TCP")}
			if p.Name != "" {
				port["name"] = p.Name
			}
			ports = append(ports, port)
		}
		container["ports"] = ports
	}
	res := map[string]any{}
	if r := pairs("cpu", s.Resources.RequestCPU, "memory", s.Resources.RequestMemory); len(r) > 0 {
		res["requests"] = r
	}
	if l := pairs("cpu", s.Resources.LimitCPU, "memory", s.Resources.LimitMemory); len(l) > 0 {
		res["limits"] = l
	}
	if len(res) > 0 {
		container["resources"] = res
	}
	if s.Health != nil {
		container["readinessProbe"] = map[string]any{"httpGet": map[string]any{"path": s.Health.Path, "port": s.Health.Port}, "periodSeconds": 10}
	}
	objects := []map[string]any{}
	mounts, volumes, templates := []any{}, []any{}, []any{}
	for _, v := range s.Volumes {
		mount := map[string]any{"name": v.Name, "mountPath": v.MountPath}
		if v.ReadOnly {
			mount["readOnly"] = true
		}
		mounts = append(mounts, mount)
		switch v.Type {
		case "claim":
			spec := map[string]any{"accessModes": []any{firstOf(v.AccessMode, "ReadWriteOnce")}, "resources": map[string]any{"requests": map[string]any{"storage": v.Size}}}
			if v.StorageClass != "" {
				spec["storageClassName"] = v.StorageClass
			}
			if s.Kind == "StatefulSet" {
				// Each replica gets its own claim, named <volume>-<pod>.
				templates = append(templates, map[string]any{"metadata": map[string]any{"name": v.Name, "labels": labels}, "spec": spec})
				continue
			}
			claim := s.Name + "-" + v.Name
			objects = append(objects, map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": meta(claim), "spec": spec})
			volumes = append(volumes, map[string]any{"name": v.Name, "persistentVolumeClaim": map[string]any{"claimName": claim}})
		case "existing":
			volumes = append(volumes, map[string]any{"name": v.Name, "persistentVolumeClaim": map[string]any{"claimName": v.Source}})
		case "configmap", "secret":
			src := map[string]any{"name": v.Source}
			key := "configMap"
			if v.Type == "secret" {
				src, key = map[string]any{"secretName": v.Source}, "secret"
			}
			if len(v.Keys) > 0 {
				items := []any{}
				for _, k := range v.Keys {
					items = append(items, map[string]any{"key": k, "path": k})
				}
				src["items"] = items
			}
			volumes = append(volumes, map[string]any{"name": v.Name, key: src})
		case "scratch":
			volumes = append(volumes, map[string]any{"name": v.Name, "emptyDir": map[string]any{}})
		}
	}
	if len(mounts) > 0 {
		container["volumeMounts"] = mounts
	}
	pod := map[string]any{"containers": []any{container}}
	if len(volumes) > 0 {
		pod["volumes"] = volumes
	}
	if s.PullSecret != "" {
		pod["imagePullSecrets"] = []any{map[string]any{"name": s.PullSecret}}
	}
	raw, _ := json.Marshal(s)
	wmeta := meta(s.Name)
	wmeta["annotations"] = map[string]any{specAnno: string(raw)}
	spec := map[string]any{
		"selector": map[string]any{"matchLabels": map[string]any{appLabel: s.Name}},
		"template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": pod},
	}
	if s.Kind != "DaemonSet" {
		spec["replicas"] = s.Replicas
	}
	if s.Kind == "StatefulSet" {
		spec["serviceName"] = s.Name
		if len(templates) > 0 {
			spec["volumeClaimTemplates"] = templates
		}
	}
	objects = append(objects, map[string]any{"apiVersion": "apps/v1", "kind": s.Kind, "metadata": wmeta, "spec": spec})
	if s.Expose != "" {
		ports := []any{}
		for _, p := range s.Ports {
			port := map[string]any{"port": p.Port, "targetPort": p.Port, "protocol": firstOf(p.Protocol, "TCP")}
			port["name"] = firstOf(p.Name, "port-"+strconv.Itoa(p.Port))
			ports = append(ports, port)
		}
		objects = append(objects, map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": meta(s.Name),
			"spec": map[string]any{"type": s.Expose, "selector": map[string]any{appLabel: s.Name}, "ports": ports}})
	}
	if s.Ingress != nil {
		in := s.Ingress
		rule := map[string]any{"http": map[string]any{"paths": []any{map[string]any{"path": firstOf(in.Path, "/"), "pathType": "Prefix",
			"backend": map[string]any{"service": map[string]any{"name": s.Name, "port": map[string]any{"number": s.Ports[0].Port}}}}}}}
		if in.Host != "" {
			rule["host"] = in.Host
		}
		ispec := map[string]any{"rules": []any{rule}}
		if in.Class != "" {
			ispec["ingressClassName"] = in.Class
		}
		if in.TLS || in.TLSSecret != "" {
			tls := map[string]any{}
			if in.Host != "" {
				tls["hosts"] = []any{in.Host}
			}
			if in.TLSSecret != "" {
				tls["secretName"] = in.TLSSecret
			}
			ispec["tls"] = []any{tls}
		}
		objects = append(objects, map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": meta(s.Name), "spec": ispec})
	}
	return objects, nil
}

func pairs(kv ...string) map[string]any {
	out := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] != "" {
			out[kv[i]] = kv[i+1]
		}
	}
	return out
}

// Application is one application in a list.
type Application struct {
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Stack     string    `json:"stack,omitempty"`
	Kind      string    `json:"kind"`
	Images    []string  `json:"images"`
	State     string    `json:"state"`
	Status    string    `json:"status"`
	Ready     int       `json:"ready"`
	Desired   int       `json:"desired"`
	Services  []string  `json:"services"`
	URLs      []string  `json:"urls"`
	Manager   string    `json:"manager,omitempty"`
	Editable  bool      `json:"editable"`
	Created   time.Time `json:"created"`
}

// ReadApplications lists applications: workloads made from the form, and
// other workloads with app.kubernetes.io labels.
func (m *Module) ReadApplications(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string, a Access) ([]Application, error) {
	wl, err := m.ReadWorkloads(ctx, e, c, ns)
	if err != nil {
		return nil, err
	}
	if !a.Wide() {
		wl = filterWorkloads(a, wl)
	}
	services, _ := m.ReadServices(ctx, e, c, ns)
	ingresses, _ := m.ReadIngresses(ctx, e, c, ns)
	specs := m.specs(ctx, e, c, ns)
	out := []Application{}
	for _, w := range wl.Workloads {
		if w.Kind == "Job" || w.Kind == "CronJob" {
			continue
		}
		key := w.Namespace + "/" + w.Kind + "/" + w.Name
		_, editable := specs[key]
		app := Application{Name: w.Name, Namespace: w.Namespace, Stack: w.Stack, Kind: w.Kind, Images: w.Images, State: w.State, Ready: w.Ready, Desired: w.Desired,
			Services: []string{}, URLs: []string{}, Manager: w.Manager, Editable: editable, Created: w.Created}
		if editable {
			app.Stack = specs[key].Stack
		}
		app.Status = workloadWords(w)
		for _, s := range services {
			if s.Namespace == w.Namespace && len(s.Selector) > 0 && subset(s.Selector, w.Selector) {
				app.Services = append(app.Services, s.Name)
			}
		}
		for _, in := range ingresses {
			if in.Namespace != w.Namespace {
				continue
			}
			for _, p := range in.Paths {
				if slices.Contains(app.Services, p.Service) {
					scheme := "http://"
					if slices.Contains(in.TLS, p.Host) {
						scheme = "https://"
					}
					app.URLs = append(app.URLs, scheme+firstOf(p.Host, firstOf(append(in.Addresses, "")...))+p.Path)
				}
			}
		}
		out = append(out, app)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Namespace+"/"+out[i].Stack+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Stack+"/"+out[j].Name
	})
	return out, nil
}

// subset reports whether every selector pair is among labels.
func subset(selector, labels map[string]string) bool {
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func workloadWords(w Workload) string {
	switch w.State {
	case "failing":
		return "Failing"
	case "idle":
		return "Stopped"
	case "progressing":
		if w.Updated < w.Desired {
			return fmt.Sprintf("Updating · %d/%d", w.Updated, w.Desired)
		}
		return fmt.Sprintf("Starting · %d/%d ready", w.Ready, w.Desired)
	}
	return fmt.Sprintf("Running · %d/%d", w.Ready, w.Desired)
}

// specs reads the application forms stored on workloads.
func (m *Module) specs(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) map[string]AppSpec {
	out := map[string]AppSpec{}
	for _, k := range workloadKinds {
		var l struct {
			Items []struct {
				Metadata meta `json:"metadata"`
			} `json:"items"`
		}
		if _, err := m.get(ctx, e, c, "/apis/apps/v1"+scope(ns)+"/"+k.path+"?labelSelector="+url.QueryEscape(appLabel), &l); err != nil {
			continue
		}
		for _, i := range l.Items {
			var s AppSpec
			if raw := i.Metadata.Annotations[specAnno]; raw != "" && json.Unmarshal([]byte(raw), &s) == nil {
				out[i.Metadata.Namespace+"/"+k.kind+"/"+i.Metadata.Name] = s
			}
		}
	}
	return out
}

func (m *Module) listApplications(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadApplications(r.Context(), e, c, ns, a)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// AppObject is one object belonging to an application.
type AppObject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// AppDetail is one application with its form, objects and state.
type AppDetail struct {
	Application
	Spec    *AppSpec       `json:"spec"`
	Objects []AppObject    `json:"objects"`
	Detail  WorkloadDetail `json:"detail"`
	Hooks   []Webhook      `json:"hooks"`
}

var appKinds = []struct{ kind, path, resource string }{
	{"Deployment", "/apis/apps/v1", "deployments"}, {"StatefulSet", "/apis/apps/v1", "statefulsets"}, {"DaemonSet", "/apis/apps/v1", "daemonsets"},
	{"Service", "/api/v1", "services"}, {"Ingress", "/apis/networking.k8s.io/v1", "ingresses"}, {"PersistentVolumeClaim", "/api/v1", "persistentvolumeclaims"},
}

// appObjects lists the objects labelled as one application's.
func (m *Module) appObjects(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, name string) ([]AppObject, error) {
	out := []AppObject{}
	sel := url.QueryEscape(appLabel + "=" + name)
	for _, k := range appKinds {
		var l struct {
			Items []struct {
				Metadata meta `json:"metadata"`
			} `json:"items"`
		}
		if _, err := m.get(ctx, e, c, k.path+"/namespaces/"+ns+"/"+k.resource+"?labelSelector="+sel, &l); err != nil {
			if k.kind == "Ingress" || k.kind == "PersistentVolumeClaim" {
				continue
			}
			return nil, err
		}
		for _, i := range l.Items {
			out = append(out, AppObject{Kind: k.kind, Name: i.Metadata.Name})
		}
	}
	return out, nil
}

// findApp locates an application's workload: one made from the form
// (by label), or a workload of that name.
func (m *Module) findApp(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, name string) (map[string]any, string, error) {
	for _, k := range workloadKinds {
		o, _, err := m.readObject(ctx, e, c, "apps/v1", k.kind, ns, name)
		if err == nil {
			return o, k.kind, nil
		}
	}
	return nil, "", errors.New("Application not found")
}

func (m *Module) application(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	o, kind, err := m.findApp(r.Context(), e, c, ns, name)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	apps, err := m.ReadApplications(r.Context(), e, c, ns, a)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := AppDetail{Objects: []AppObject{}, Hooks: []Webhook{}}
	for _, app := range apps {
		if app.Name == name && app.Kind == kind {
			out.Application = app
		}
	}
	md := metaOf(o)
	if raw := md.Annotations[specAnno]; raw != "" {
		var s AppSpec
		if json.Unmarshal([]byte(raw), &s) == nil {
			out.Spec = &s
		}
	}
	if md.Labels[appLabel] == name {
		out.Objects, _ = m.appObjects(r.Context(), e, c, ns, name)
	} else {
		out.Objects = []AppObject{{Kind: kind, Name: name}}
	}
	var aw apiWorkload
	b, _ := json.Marshal(o)
	_ = json.Unmarshal(b, &aw)
	out.Detail = WorkloadDetail{Workload: toWorkload(kind, aw), Pods: []PodRow{}, Jobs: []Workload{}}
	if sel := out.Detail.Workload.Selector; len(sel) > 0 {
		var pods struct {
			Items []apiPod `json:"items"`
		}
		if _, err := m.get(r.Context(), e, c, "/api/v1/namespaces/"+ns+"/pods?labelSelector="+labelSelector(sel), &pods); err == nil {
			for _, p := range pods.Items {
				out.Detail.Pods = append(out.Detail.Pods, toRow(p))
			}
		}
	}
	out.Detail.Events = m.events(r.Context(), e, c, ns, kind, name)
	out.Hooks = m.webhooks(r.Context(), e.ID, ns, name)
	platform.JSON(w, 200, out)
}

// AppInput creates or changes an application; with DryRun nothing is
// stored and the changes are returned.
type AppInput struct {
	Spec   AppSpec `json:"spec"`
	DryRun bool    `json:"dryRun"`
}

type AppResult struct {
	Changes []Change `json:"changes"`
	// Removed lists objects the new form no longer has; Kept lists claims
	// kept because they hold data.
	Removed []AppObject `json:"removed"`
	Kept    []AppObject `json:"kept"`
	DryRun  bool        `json:"dryRun"`
}

func (m *Module) saveApplication(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.formScope(w, r)
	if !ok {
		return
	}
	var in AppInput
	if !platform.Decode(w, r, &in) {
		return
	}
	create := r.Method == "POST"
	if !create {
		in.Spec.Name = r.PathValue("name")
	}
	objects, err := in.Spec.Render(ns)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	existing, _, findErr := m.findApp(ctx, e, c, ns, in.Spec.Name)
	switch {
	case create && findErr == nil:
		platform.Error(w, 409, "A workload named "+in.Spec.Name+" already exists in "+ns)
		return
	case !create && findErr != nil:
		platform.Error(w, 404, "Application not found")
		return
	case !create && metaOf(existing).Annotations[specAnno] == "":
		platform.Error(w, 409, in.Spec.Name+" was not made with the application form; edit its YAML instead")
		return
	case !create && str(existing["kind"]) != "" && str(existing["kind"]) != in.Spec.Kind:
		platform.Error(w, 409, "An application cannot change from "+str(existing["kind"])+" to "+in.Spec.Kind+"; remove it and create it again")
		return
	}
	if err := m.checkObjects(ctx, e.ID, a, objects); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	res := AppResult{Removed: []AppObject{}, Kept: []AppObject{}, DryRun: in.DryRun}
	reveal := a.Can(VerbSecrets, ns)
	if res.Changes, err = m.ApplyObjects(ctx, e.ID, objects, ApplyOptions{DryRun: in.DryRun, Show: true, Reveal: reveal}, nil); err != nil {
		platform.Error(w, writeStatus(err), err.Error())
		return
	}
	if !create {
		// Objects the new form no longer produces are removed, except claims.
		have, _ := m.appObjects(ctx, e, c, ns, in.Spec.Name)
		for _, o := range have {
			if slices.ContainsFunc(objects, func(n map[string]any) bool {
				_, kind, _, name := identity(n)
				return kind == o.Kind && name == o.Name
			}) {
				continue
			}
			if o.Kind == "PersistentVolumeClaim" {
				res.Kept = append(res.Kept, o)
				continue
			}
			res.Removed = append(res.Removed, o)
			if !in.DryRun {
				_ = m.deleteKind(ctx, e, c, ns, o)
			}
		}
	}
	if !in.DryRun {
		action := map[bool]string{true: "create", false: "update"}[create]
		m.auditDetails(r, "kubernetes.application."+action, e.ID, map[string]any{"namespace": ns, "name": in.Spec.Name, "image": in.Spec.Image, "kind": in.Spec.Kind})
	}
	platform.JSON(w, 200, res)
}

// deleteKind deletes one application object.
func (m *Module) deleteKind(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string, o AppObject) error {
	for _, k := range appKinds {
		if k.kind == o.Kind {
			err := m.request(ctx, e, c, "DELETE", k.path+"/namespaces/"+ns+"/"+k.resource+"/"+url.PathEscape(o.Name)+"?propagationPolicy=Background", "", nil, nil)
			if err != nil && !notFound(err) {
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("unknown kind %s", o.Kind)
}

// removeApplication deletes an application's objects; claims only with
// claims=true, since they hold its data.
func (m *Module) removeApplication(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, _, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	o, kind, err := m.findApp(r.Context(), e, c, ns, name)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if mgr := manager(metaOf(o)); mgr != "" && r.URL.Query().Get("override") != "true" {
		platform.Error(w, 409, name+" is managed by "+mgr+"; remove it there, or confirm the override")
		return
	}
	objects := []AppObject{{Kind: kind, Name: name}}
	if metaOf(o).Labels[appLabel] == name {
		objects, _ = m.appObjects(r.Context(), e, c, ns, name)
	}
	claims := r.URL.Query().Get("claims") == "true"
	removed, kept := []AppObject{}, []AppObject{}
	for _, obj := range objects {
		if obj.Kind == "PersistentVolumeClaim" && !claims {
			kept = append(kept, obj)
			continue
		}
		if err := m.deleteKind(r.Context(), e, c, ns, obj); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		removed = append(removed, obj)
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_webhooks WHERE environment_id=$1 AND namespace=$2 AND application=$3`, e.ID, ns, name)
	m.auditDetails(r, "kubernetes.application.remove", e.ID, map[string]any{"namespace": ns, "name": name, "removed": removed, "kept": kept})
	platform.JSON(w, 200, map[string]any{"removed": removed, "kept": kept})
}

// removeStack removes every application of a stack in a namespace.
func (m *Module) removeStack(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns, stack := r.PathValue("ns"), r.PathValue("stack")
	if !dnsLabel.MatchString(ns) || !dnsLabel.MatchString(stack) {
		platform.Error(w, 400, "Invalid namespace or stack")
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, ns)
	if !ok {
		return
	}
	apps, err := m.ReadApplications(r.Context(), e, c, ns, a)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	claims := r.URL.Query().Get("claims") == "true"
	removed, kept := []AppObject{}, []AppObject{}
	for _, app := range apps {
		if app.Stack != stack || !app.Editable {
			continue
		}
		objects, err := m.appObjects(r.Context(), e, c, ns, app.Name)
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		for _, o := range objects {
			if o.Kind == "PersistentVolumeClaim" && !claims {
				kept = append(kept, o)
				continue
			}
			if err := m.deleteKind(r.Context(), e, c, ns, o); err != nil {
				platform.Error(w, 502, err.Error())
				return
			}
			removed = append(removed, o)
		}
		_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_webhooks WHERE environment_id=$1 AND namespace=$2 AND application=$3`, e.ID, ns, app.Name)
	}
	if len(removed) == 0 && len(kept) == 0 {
		platform.Error(w, 404, "No applications made with the form belong to stack "+stack)
		return
	}
	m.auditDetails(r, "kubernetes.stack.remove", e.ID, map[string]any{"namespace": ns, "stack": stack, "removed": removed, "kept": kept})
	platform.JSON(w, 200, map[string]any{"removed": removed, "kept": kept})
}

// Restart rolls a workload's pods out again; Scale sets its replicas.
func (m *Module) operate(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, kind, name, action string, replicas int, image string) error {
	path := ""
	for _, k := range workloadKinds {
		if k.kind == kind {
			path = "/apis/apps/v1/namespaces/" + ns + "/" + k.path + "/" + url.PathEscape(name)
		}
	}
	if path == "" {
		return errors.New("Only Deployments, StatefulSets and DaemonSets can be operated on")
	}
	var patch map[string]any
	switch action {
	case "restart":
		patch = map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": map[string]any{"kubectl.kubernetes.io/restartedAt": m.now().UTC().Format(time.RFC3339)}}}}}
	case "scale":
		if kind == "DaemonSet" {
			return errors.New("DaemonSets run one pod per node and cannot be scaled")
		}
		patch = map[string]any{"spec": map[string]any{"replicas": replicas}}
	case "image":
		var o map[string]any
		if err := m.request(ctx, e, c, "GET", path, "", nil, &o); err != nil {
			return err
		}
		containers := list(obj(templateOf(o))["containers"])
		if len(containers) == 0 {
			return errors.New("The workload has no containers")
		}
		updated := []any{}
		for _, ci := range containers {
			updated = append(updated, map[string]any{"name": str(obj(ci)["name"]), "image": str(obj(ci)["image"])})
		}
		updated[0].(map[string]any)["image"] = image
		if m.AdmitImages != nil {
			if err := m.AdmitImages(ctx, e.ID, ns+"/"+strings.ToLower(kind)+"/"+name, []string{image}); err != nil {
				return err
			}
		}
		// A strategic merge keyed by container name changes only the image.
		patch = map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": updated}}}}
		return m.request(ctx, e, c, "PATCH", path, "application/strategic-merge-patch+json", patch, nil)
	default:
		return errors.New("Unknown operation")
	}
	return m.request(ctx, e, c, "PATCH", path, "application/merge-patch+json", patch, nil)
}

// workloadAction restarts or scales a workload (the operator role).
func (m *Module) workloadAction(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns, kind, name, action := r.PathValue("ns"), r.PathValue("kind"), r.PathValue("name"), r.PathValue("action")
	if !dnsLabel.MatchString(ns) || !dnsName.MatchString(name) {
		platform.Error(w, 400, "Unknown workload")
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbOperate, ns); !ok {
		return
	}
	var in struct {
		Replicas *int `json:"replicas"`
	}
	if r.ContentLength > 0 && !platform.Decode(w, r, &in) {
		return
	}
	replicas := 0
	if action == "scale" {
		if in.Replicas == nil || *in.Replicas < 0 || *in.Replicas > 1000 {
			platform.Error(w, 400, "replicas is 0 to 1000")
			return
		}
		replicas = *in.Replicas
	} else if action != "restart" {
		platform.Error(w, 404, "Unknown operation")
		return
	}
	if err := m.operate(r.Context(), e, c, ns, kind, name, action, replicas, ""); err != nil {
		if notFound(err) {
			platform.Error(w, 404, kind+" not found")
			return
		}
		platform.Error(w, 400, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.workload."+action, e.ID, map[string]any{"namespace": ns, "workload": kind + "/" + name, "replicas": in.Replicas})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
