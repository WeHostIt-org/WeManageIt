package kubernetes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// ConfigMaps and Secrets: forms to create and edit them, where they are
// used, and attaching them to workloads as environment variables or
// files.

var configKey = regexp.MustCompile(`^[-._a-zA-Z0-9]{1,253}$`)
var envName = regexp.MustCompile(`^[-._a-zA-Z][-._a-zA-Z0-9]*$`)

// Use is a workload that reads a ConfigMap or Secret, and how.
type Use struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// How is env (all keys), key (some keys as variables), files or
	// pull (an image pull Secret).
	How string `json:"how"`
}

// ConfigDetail is one ConfigMap or Secret with its values (when the
// person may read them) and the workloads using it.
type ConfigDetail struct {
	Name       string            `json:"name"`
	Namespace  string            `json:"namespace"`
	Type       string            `json:"type,omitempty"`
	Data       map[string]string `json:"data"`
	Binary     []string          `json:"binary"`
	Labels     map[string]string `json:"labels"`
	Immutable  bool              `json:"immutable"`
	Manager    string            `json:"manager,omitempty"`
	Version    string            `json:"resourceVersion"`
	Created    time.Time         `json:"created"`
	Hidden     bool              `json:"hidden"`
	UsedBy     []Use             `json:"usedBy"`
	CanReveal  bool              `json:"canReveal"`
	CanEdit    bool              `json:"canEdit"`
	ObjectYAML string            `json:"yaml"`
}

// templateOf finds a workload's pod spec.
func templateOf(o map[string]any) map[string]any {
	spec, _ := o["spec"].(map[string]any)
	if jt, ok := spec["jobTemplate"].(map[string]any); ok {
		spec, _ = jt["spec"].(map[string]any)
	}
	tpl, _ := spec["template"].(map[string]any)
	ps, _ := tpl["spec"].(map[string]any)
	return ps
}

func list(v any) []any { l, _ := v.([]any); return l }
func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
func str(v any) string { s, _ := v.(string); return s }

// uses lists how a pod spec reads a ConfigMap (secret false) or Secret.
func uses(ps map[string]any, name string, secret bool) []string {
	refKey, keyRef, volKey := "configMapRef", "configMapKeyRef", "configMap"
	volName := "name"
	if secret {
		refKey, keyRef, volKey, volName = "secretRef", "secretKeyRef", "secret", "secretName"
	}
	how := map[string]bool{}
	for _, field := range []string{"containers", "initContainers"} {
		for _, c := range list(ps[field]) {
			for _, ef := range list(obj(c)["envFrom"]) {
				if str(obj(obj(ef)[refKey])["name"]) == name {
					how["env"] = true
				}
			}
			for _, ev := range list(obj(c)["env"]) {
				if str(obj(obj(obj(ev)["valueFrom"])[keyRef])["name"]) == name {
					how["key"] = true
				}
			}
		}
	}
	for _, v := range list(ps["volumes"]) {
		if str(obj(obj(v)[volKey])[volName]) == name {
			how["files"] = true
		}
		for _, src := range list(obj(obj(v)["projected"])["sources"]) {
			if str(obj(obj(src)[volKey])["name"]) == name {
				how["files"] = true
			}
		}
	}
	if secret {
		for _, p := range list(ps["imagePullSecrets"]) {
			if str(obj(p)["name"]) == name {
				how["pull"] = true
			}
		}
	}
	return sortedKeys(how)
}

var podWorkloads = []struct{ kind, path string }{{"Deployment", "/apis/apps/v1"}, {"StatefulSet", "/apis/apps/v1"}, {"DaemonSet", "/apis/apps/v1"}, {"CronJob", "/apis/batch/v1"}, {"Job", "/apis/batch/v1"}}

// usedBy finds the workloads in ns that read a ConfigMap or Secret.
func (m *Module) usedBy(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, name string, secret bool) []Use {
	out := []Use{}
	for _, k := range podWorkloads {
		var l struct {
			Items []map[string]any `json:"items"`
		}
		if _, err := m.get(ctx, e, c, k.path+"/namespaces/"+ns+"/"+strings.ToLower(k.kind)+"s", &l); err != nil {
			continue
		}
		for _, o := range l.Items {
			md := obj(o["metadata"])
			if k.kind == "Job" && len(list(md["ownerReferences"])) > 0 {
				continue
			}
			for _, how := range uses(templateOf(o), name, secret) {
				out = append(out, Use{Kind: k.kind, Name: str(md["name"]), How: how})
			}
		}
	}
	return out
}

func (m *Module) configDetail(w http.ResponseWriter, r *http.Request, secret bool) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	kind := map[bool]string{false: "ConfigMap", true: "Secret"}[secret]
	o, _, err := m.readObject(r.Context(), e, c, "v1", kind, ns, name)
	if err != nil {
		platform.Error(w, 404, kind+" not found")
		return
	}
	md := metaOf(o)
	d := ConfigDetail{Name: name, Namespace: ns, Type: str(o["type"]), Data: map[string]string{}, Binary: []string{}, Labels: md.Labels, Immutable: o["immutable"] == true,
		Manager: manager(md), Version: str(obj(o["metadata"])["resourceVersion"]), Created: md.CreationTimestamp, CanEdit: a.Can(VerbDeploy, ns),
		CanReveal: !secret || a.Can(VerbSecrets, ns)}
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	for k, v := range obj(o["data"]) {
		s := str(v)
		if secret {
			raw, err := base64.StdEncoding.DecodeString(s)
			if err != nil || !utf8.Valid(raw) {
				d.Binary = append(d.Binary, k)
				continue
			}
			s = string(raw)
		}
		d.Data[k] = s
	}
	for k := range obj(o["binaryData"]) {
		d.Binary = append(d.Binary, k)
	}
	sort.Strings(d.Binary)
	if !d.CanReveal {
		for k := range d.Data {
			d.Data[k] = ""
		}
		d.Hidden = true
	}
	view := clean(o)
	if d.Hidden {
		view = maskSecret(view)
	}
	d.ObjectYAML = toYAML(view)
	d.UsedBy = m.usedBy(r.Context(), e, c, ns, name, secret)
	if secret && !d.Hidden {
		// Reading Secret values is recorded like other sensitive reads.
		m.auditDetails(r, "kubernetes.secret.read", e.ID, map[string]string{"namespace": ns, "name": name})
	}
	platform.JSON(w, 200, d)
}

func (m *Module) configMapDetail(w http.ResponseWriter, r *http.Request) { m.configDetail(w, r, false) }

// ConfigInput creates a ConfigMap, or a Secret with Type and its typed
// fields.
type ConfigInput struct {
	Name      string            `json:"name"`
	Data      map[string]string `json:"data"`
	Labels    map[string]string `json:"labels"`
	Immutable bool              `json:"immutable"`
	// Secrets only.
	Type     string    `json:"type"`
	Registry *Registry `json:"registry"`
	TLS      *TLSPair  `json:"tls"`
}

// Registry builds a kubernetes.io/dockerconfigjson Secret.
type Registry struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
}

// TLSPair builds a kubernetes.io/tls Secret.
type TLSPair struct {
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
}

func validData(data map[string]string, limit int) error {
	if len(data) > 200 {
		return errors.New("At most 200 keys")
	}
	size := 0
	for k, v := range data {
		if !configKey.MatchString(k) {
			return fmt.Errorf("Key %q may only contain letters, digits, '-', '_' and '.'", k)
		}
		size += len(k) + len(v)
	}
	if size > limit {
		return errors.New("The values are larger than Kubernetes allows (about 1 MiB)")
	}
	return nil
}

// configObject builds the object a form describes.
func configObject(ns string, in ConfigInput, secret bool) (map[string]any, error) {
	if !dnsName.MatchString(in.Name) {
		return nil, errors.New("A name is lower-case letters, digits, dashes and dots")
	}
	if err := validLabels(in.Labels); err != nil {
		return nil, err
	}
	data := map[string]string{}
	for k, v := range in.Data {
		data[k] = v
	}
	o := map[string]any{"apiVersion": "v1", "metadata": map[string]any{"name": in.Name, "namespace": ns}}
	if len(in.Labels) > 0 {
		labels := map[string]any{}
		for k, v := range in.Labels {
			labels[k] = v
		}
		obj(o["metadata"])["labels"] = labels
	}
	if in.Immutable {
		o["immutable"] = true
	}
	if !secret {
		if err := validData(data, 1000000); err != nil {
			return nil, err
		}
		o["kind"] = "ConfigMap"
		o["data"] = anyMap(data)
		return o, nil
	}
	o["kind"] = "Secret"
	switch firstOf(in.Type, "Opaque") {
	case "kubernetes.io/dockerconfigjson":
		if in.Registry == nil || in.Registry.Server == "" || in.Registry.Username == "" || in.Registry.Password == "" {
			return nil, errors.New("A registry Secret needs the server, username and password")
		}
		auth := base64.StdEncoding.EncodeToString([]byte(in.Registry.Username + ":" + in.Registry.Password))
		entry := map[string]string{"username": in.Registry.Username, "password": in.Registry.Password, "auth": auth}
		if in.Registry.Email != "" {
			entry["email"] = in.Registry.Email
		}
		cfg, _ := jsonString(map[string]any{"auths": map[string]any{in.Registry.Server: entry}})
		data = map[string]string{".dockerconfigjson": cfg}
	case "kubernetes.io/tls":
		if in.TLS == nil || !strings.Contains(in.TLS.Certificate, "BEGIN CERTIFICATE") || !strings.Contains(in.TLS.Key, "PRIVATE KEY") {
			return nil, errors.New("A TLS Secret needs a PEM certificate and private key")
		}
		data = map[string]string{"tls.crt": in.TLS.Certificate, "tls.key": in.TLS.Key}
	case "kubernetes.io/basic-auth":
		if data["username"] == "" && data["password"] == "" {
			return nil, errors.New("A basic-auth Secret needs a username or password")
		}
	case "kubernetes.io/ssh-auth":
		if !strings.Contains(data["ssh-privatekey"], "PRIVATE KEY") {
			return nil, errors.New("An SSH Secret needs ssh-privatekey")
		}
	case "Opaque":
	default:
		return nil, errors.New("type is Opaque, kubernetes.io/dockerconfigjson, kubernetes.io/tls, kubernetes.io/basic-auth or kubernetes.io/ssh-auth")
	}
	if err := validData(data, 1000000); err != nil {
		return nil, err
	}
	o["type"] = firstOf(in.Type, "Opaque")
	encoded := map[string]any{}
	for k, v := range data {
		encoded[k] = base64.StdEncoding.EncodeToString([]byte(v))
	}
	o["data"] = encoded
	return o, nil
}

func jsonString(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func anyMap(m map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// createConfig creates a ConfigMap or Secret from a form.
func (m *Module) createConfig(w http.ResponseWriter, r *http.Request, secret bool) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, ns)
	if !ok {
		return
	}
	var in ConfigInput
	if !platform.Decode(w, r, &in) {
		return
	}
	o, err := configObject(ns, in, secret)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err = m.checkObjects(r.Context(), e.ID, a, []map[string]any{o}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	k := &kube{m: m, e: e, c: c}
	resource := map[bool]string{false: "configmaps", true: "secrets"}[secret]
	if err := k.do(r.Context(), "POST", "/api/v1/namespaces/"+ns+"/"+resource, o, nil); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.code == 409 {
			platform.Error(w, 409, o["kind"].(string)+" "+in.Name+" already exists")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes."+strings.ToLower(o["kind"].(string))+".create", e.ID, map[string]any{"namespace": ns, "name": in.Name, "keys": sortedKeys(in.Data), "type": in.Type})
	platform.JSON(w, 200, map[string]string{"name": in.Name})
}

// ConfigUpdate changes keys of a ConfigMap or Secret: Set adds or replaces
// keys, Remove deletes them, and others stay as they are, so a Secret can
// be changed without reading it. Version is the resourceVersion read.
type ConfigUpdate struct {
	Set     map[string]string `json:"set"`
	Remove  []string          `json:"remove"`
	Labels  map[string]string `json:"labels"`
	Version string            `json:"resourceVersion"`
}

func (m *Module) updateConfig(w http.ResponseWriter, r *http.Request, secret bool) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	var in ConfigUpdate
	if !platform.Decode(w, r, &in) {
		return
	}
	kind := map[bool]string{false: "ConfigMap", true: "Secret"}[secret]
	o, path, err := m.readObject(r.Context(), e, c, "v1", kind, ns, name)
	if err != nil {
		platform.Error(w, 404, kind+" not found")
		return
	}
	if o["immutable"] == true {
		platform.Error(w, 409, kind+" "+name+" is immutable; create a new one instead")
		return
	}
	if mgr := manager(metaOf(o)); mgr != "" && r.URL.Query().Get("override") != "true" {
		platform.Error(w, 409, kind+" "+name+" is managed by "+mgr+"; change it there, or confirm the override")
		return
	}
	if err := validData(in.Set, 1000000); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Labels != nil {
		if err := validLabels(in.Labels); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		obj(o["metadata"])["labels"] = anyMap(in.Labels)
	}
	data := obj(o["data"])
	if data == nil {
		data = map[string]any{}
	}
	for k, v := range in.Set {
		if secret {
			data[k] = base64.StdEncoding.EncodeToString([]byte(v))
		} else {
			data[k] = v
		}
	}
	for _, k := range in.Remove {
		delete(data, k)
		delete(obj(o["binaryData"]), k)
	}
	o["data"] = data
	if in.Version != "" {
		obj(o["metadata"])["resourceVersion"] = in.Version
	}
	if err = m.checkObjects(r.Context(), e.ID, a, []map[string]any{clean(o)}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if err := m.request(r.Context(), e, c, "PUT", path, "", o, nil); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.code == 409 {
			platform.Error(w, 409, kind+" "+name+" changed since you opened it; reload and try again")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	keys := sortedKeys(in.Set)
	m.auditDetails(r, "kubernetes."+strings.ToLower(kind)+".update", e.ID, map[string]any{"namespace": ns, "name": name, "set": keys, "remove": in.Remove})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// AttachInput adds a ConfigMap or Secret to a workload's pod template.
type AttachInput struct {
	// Source is ConfigMap or Secret.
	Source string `json:"source"`
	Name   string `json:"name"`
	// As is env (every key as a variable), keys (chosen keys) or files.
	As string `json:"as"`
	// Prefix is put before variable names from env.
	Prefix string `json:"prefix"`
	// Keys map a key to a variable name (keys) or limit the files.
	Keys      map[string]string `json:"keys"`
	MountPath string            `json:"mountPath"`
	// Container is the container to change; empty is all of them.
	Container string `json:"container"`
	// Override changes a workload a controller manages.
	Override bool `json:"override"`
}

var mountPath = regexp.MustCompile(`^/[-._a-zA-Z0-9/]*$`)

// attachTo adds the source to a pod spec.
func attachTo(ps map[string]any, in AttachInput) error {
	secret := in.Source == "Secret"
	containers := list(ps["containers"])
	if len(containers) == 0 {
		return errors.New("The workload has no containers")
	}
	matched := false
	volume := strings.ToLower(in.Source[:1]) + "-" + in.Name
	if len(volume) > 63 {
		volume = volume[:63]
	}
	for _, ci := range containers {
		ct := obj(ci)
		if in.Container != "" && str(ct["name"]) != in.Container {
			continue
		}
		matched = true
		switch in.As {
		case "env":
			ref := map[string]any{"name": in.Name}
			entry := map[string]any{map[bool]string{false: "configMapRef", true: "secretRef"}[secret]: ref}
			if in.Prefix != "" {
				entry["prefix"] = in.Prefix
			}
			for _, ef := range list(ct["envFrom"]) {
				if str(obj(obj(ef)[map[bool]string{false: "configMapRef", true: "secretRef"}[secret]])["name"]) == in.Name {
					return fmt.Errorf("%s already reads %s %s as variables", str(ct["name"]), in.Source, in.Name)
				}
			}
			ct["envFrom"] = append(list(ct["envFrom"]), entry)
		case "keys":
			for _, key := range sortedKeys(in.Keys) {
				env := list(ct["env"])
				for _, ev := range env {
					if str(obj(ev)["name"]) == in.Keys[key] {
						return fmt.Errorf("%s already sets %s", str(ct["name"]), in.Keys[key])
					}
				}
				refKey := map[bool]string{false: "configMapKeyRef", true: "secretKeyRef"}[secret]
				ct["env"] = append(env, map[string]any{"name": in.Keys[key], "valueFrom": map[string]any{refKey: map[string]any{"name": in.Name, "key": key}}})
			}
		case "files":
			for _, vm := range list(ct["volumeMounts"]) {
				if str(obj(vm)["mountPath"]) == in.MountPath {
					return fmt.Errorf("%s already mounts something at %s", str(ct["name"]), in.MountPath)
				}
			}
			ct["volumeMounts"] = append(list(ct["volumeMounts"]), map[string]any{"name": volume, "mountPath": in.MountPath, "readOnly": true})
		}
	}
	if !matched {
		return fmt.Errorf("The workload has no container %s", in.Container)
	}
	if in.As == "files" {
		for _, v := range list(ps["volumes"]) {
			if str(obj(v)["name"]) == volume {
				return nil
			}
		}
		src := map[string]any{"name": in.Name}
		key := "configMap"
		if secret {
			src, key = map[string]any{"secretName": in.Name}, "secret"
		}
		if len(in.Keys) > 0 {
			items := []any{}
			for _, k := range sortedKeys(in.Keys) {
				items = append(items, map[string]any{"key": k, "path": firstOf(in.Keys[k], k)})
			}
			src["items"] = items
		}
		ps["volumes"] = append(list(ps["volumes"]), map[string]any{"name": volume, key: src})
	}
	return nil
}

func (in AttachInput) validate() error {
	switch {
	case in.Source != "ConfigMap" && in.Source != "Secret":
		return errors.New("source is ConfigMap or Secret")
	case !dnsName.MatchString(in.Name):
		return errors.New("Name the ConfigMap or Secret")
	case in.As != "env" && in.As != "keys" && in.As != "files":
		return errors.New("as is env, keys or files")
	case in.Prefix != "" && !envName.MatchString(in.Prefix):
		return errors.New("The prefix must be a valid variable name start")
	case in.As == "keys" && len(in.Keys) == 0:
		return errors.New("Choose keys and the variables they become")
	case in.As == "files" && (!mountPath.MatchString(in.MountPath) || strings.Contains(in.MountPath, "..")):
		return errors.New("Files need an absolute mount path")
	case in.Container != "" && !dnsLabel.MatchString(in.Container):
		return errors.New("Invalid container name")
	}
	for k, v := range in.Keys {
		if !configKey.MatchString(k) || (in.As == "keys" && !envName.MatchString(v)) || (in.As == "files" && v != "" && (strings.HasPrefix(v, "/") || strings.Contains(v, ".."))) {
			return fmt.Errorf("Invalid key or target for %s", k)
		}
	}
	return nil
}

// attach adds a ConfigMap or Secret to a workload, which rolls it out.
func (m *Module) attach(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns, kind, name := r.PathValue("ns"), r.PathValue("kind"), r.PathValue("name")
	if !dnsLabel.MatchString(ns) || !dnsName.MatchString(name) || !slices.ContainsFunc(podWorkloads, func(p struct{ kind, path string }) bool { return p.kind == kind }) {
		platform.Error(w, 400, "Unknown workload")
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, ns)
	if !ok {
		return
	}
	var in AttachInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	o, path, err := m.readObject(r.Context(), e, c, kindVersions[kind], kind, ns, name)
	if err != nil {
		platform.Error(w, 404, kind+" not found")
		return
	}
	if mgr := manager(metaOf(o)); mgr != "" && !in.Override {
		platform.Error(w, 409, kind+" "+name+" is managed by "+mgr+"; change its manifest there, or confirm the override")
		return
	}
	if _, _, err := m.readObject(r.Context(), e, c, "v1", in.Source, ns, in.Name); err != nil {
		platform.Error(w, 400, in.Source+" "+in.Name+" does not exist in "+ns)
		return
	}
	ps := templateOf(o)
	if ps == nil {
		platform.Error(w, 400, "The workload has no pod template")
		return
	}
	if err := attachTo(ps, in); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if err = m.checkObjects(r.Context(), e.ID, a, []map[string]any{clean(o)}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if err := m.request(r.Context(), e, c, "PUT", path, "", o, nil); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.code == 409 {
			platform.Error(w, 409, kind+" "+name+" changed meanwhile; try again")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.attach", e.ID, map[string]any{"namespace": ns, "workload": kind + "/" + name, "source": in.Source + "/" + in.Name, "as": in.As})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) createConfigMap(w http.ResponseWriter, r *http.Request) { m.createConfig(w, r, false) }
func (m *Module) createSecret(w http.ResponseWriter, r *http.Request)    { m.createConfig(w, r, true) }
func (m *Module) secretDetail(w http.ResponseWriter, r *http.Request)    { m.configDetail(w, r, true) }
func (m *Module) updateSecret(w http.ResponseWriter, r *http.Request)    { m.updateConfig(w, r, true) }
func (m *Module) updateConfigMap(w http.ResponseWriter, r *http.Request) { m.updateConfig(w, r, false) }
