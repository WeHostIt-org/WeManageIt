package compliance

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Inputs: each subject has one shape, the same at admission and in
// continuous evaluation, so a policy behaves the same in both.

// ImageRef is a parsed image reference.
type ImageRef struct {
	Service    string `json:"service,omitempty"`
	Reference  string `json:"reference"`
	Registry   string `json:"registry"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Digest     string `json:"digest"`
}

// ParseImage splits a reference into registry, repository, tag and digest
// (images without a registry are Docker Hub's, docker.io).
func ParseImage(ref string) ImageRef {
	out := ImageRef{Reference: ref}
	rest := ref
	if before, digest, ok := strings.Cut(rest, "@"); ok {
		rest, out.Digest = before, digest
	}
	slash := strings.Index(rest, "/")
	if slash > 0 {
		first := rest[:slash]
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			out.Registry, rest = first, rest[slash+1:]
		}
	}
	if out.Registry == "" {
		out.Registry = "docker.io"
		if !strings.Contains(rest, "/") {
			rest = "library/" + rest
		}
	}
	if i := strings.LastIndex(rest, ":"); i > strings.LastIndex(rest, "/") {
		rest, out.Tag = rest[:i], rest[i+1:]
	}
	out.Repository = rest
	return out
}

func imageList(refs []ImageRef) []any {
	out := []any{}
	for _, r := range refs {
		out = append(out, plain(r))
	}
	return out
}

// ComposeInput builds the compose subject from a deployment's files: the
// merged services, their images, bind mounts and label keys.
func ComposeInput(project string, files ...string) (map[string]any, error) {
	services := map[string]map[string]any{}
	for _, f := range files {
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(f), &doc); err != nil {
			return nil, fmt.Errorf("The Compose file is not valid YAML: %w", err)
		}
		list, _ := doc["services"].(map[string]any)
		for name, raw := range list {
			svc, _ := raw.(map[string]any)
			if svc == nil {
				svc = map[string]any{}
			}
			if services[name] == nil {
				services[name] = map[string]any{}
			}
			for k, v := range svc {
				services[name][k] = v
			}
		}
	}
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	sort.Strings(names)
	images, binds := []ImageRef{}, []any{}
	labels := map[string]any{}
	svcs := map[string]any{}
	for _, name := range names {
		svc := services[name]
		svcs[name] = yamlPlain(svc)
		if img, ok := svc["image"].(string); ok && img != "" {
			r := ParseImage(img)
			r.Service = name
			images = append(images, r)
		}
		keys := []any{}
		switch l := svc["labels"].(type) {
		case map[string]any:
			for k := range l {
				keys = append(keys, k)
			}
		case []any:
			for _, item := range l {
				s := fmt.Sprint(item)
				k, _, _ := strings.Cut(s, "=")
				keys = append(keys, k)
			}
		}
		labels[name] = keys
		vols, _ := svc["volumes"].([]any)
		for _, v := range vols {
			switch t := v.(type) {
			case string:
				src, rest, ok := strings.Cut(t, ":")
				if ok && (strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~")) {
					dst, _, _ := strings.Cut(rest, ":")
					binds = append(binds, map[string]any{"service": name, "source": src, "target": dst})
				}
			case map[string]any:
				if fmt.Sprint(t["type"]) == "bind" {
					binds = append(binds, map[string]any{"service": name, "source": fmt.Sprint(t["source"]), "target": fmt.Sprint(t["target"])})
				}
			}
		}
	}
	return map[string]any{"subject": "compose", "project": project, "services": svcs, "images": imageList(images), "binds": binds, "labels": labels}, nil
}

// yamlPlain converts YAML values (map[string]any, []any, ints) for CEL.
func yamlPlain(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = yamlPlain(x)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[fmt.Sprint(k)] = yamlPlain(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = yamlPlain(x)
		}
		return out
	case int:
		return int64(t)
	case float64:
		return integers(t)
	case nil:
		return ""
	}
	return v
}

// ManifestInput builds the manifest subject from one Kubernetes object.
func ManifestInput(obj map[string]any) map[string]any {
	kind, _ := obj["kind"].(string)
	meta, _ := obj["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	ns, _ := meta["namespace"].(string)
	labels := map[string]any{}
	if l, ok := meta["labels"].(map[string]any); ok {
		for k, v := range l {
			labels[k] = fmt.Sprint(v)
		}
	}
	in := map[string]any{"subject": "manifest", "kind": kind, "name": name, "namespace": ns, "labels": labels, "containers": []any{}, "images": []any{},
		"hostNetwork": false, "hostPID": false, "hostIPC": false, "hostPaths": []any{}, "serviceType": ""}
	if kind == "Service" {
		spec, _ := obj["spec"].(map[string]any)
		t, _ := spec["type"].(string)
		if t == "" {
			t = "ClusterIP"
		}
		in["serviceType"] = t
	}
	pod := podSpecOf(obj)
	if pod == nil {
		return in
	}
	for _, k := range []string{"hostNetwork", "hostPID", "hostIPC"} {
		if b, ok := pod[k].(bool); ok {
			in[k] = b
		}
	}
	podNonRoot := false
	if sc, ok := pod["securityContext"].(map[string]any); ok {
		podNonRoot, _ = sc["runAsNonRoot"].(bool)
		if uid, ok := sc["runAsUser"]; ok && fmt.Sprint(uid) != "0" {
			podNonRoot = true
		}
	}
	hostPaths := []any{}
	if vols, ok := pod["volumes"].([]any); ok {
		for _, v := range vols {
			if vm, ok := v.(map[string]any); ok {
				if hp, ok := vm["hostPath"].(map[string]any); ok {
					hostPaths = append(hostPaths, fmt.Sprint(hp["path"]))
				}
			}
		}
	}
	in["hostPaths"] = hostPaths
	containers, images := []any{}, []ImageRef{}
	for _, key := range []string{"initContainers", "containers"} {
		list, _ := pod[key].([]any)
		for _, raw := range list {
			c, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			cname, _ := c["name"].(string)
			image, _ := c["image"].(string)
			sc, _ := c["securityContext"].(map[string]any)
			privileged, _ := sc["privileged"].(bool)
			escalation, set := sc["allowPrivilegeEscalation"].(bool)
			if !set {
				escalation = false
			}
			nonRoot := podNonRoot
			if v, ok := sc["runAsNonRoot"].(bool); ok {
				nonRoot = v
			}
			if uid, ok := sc["runAsUser"]; ok {
				nonRoot = fmt.Sprint(uid) != "0"
			}
			res, _ := c["resources"].(map[string]any)
			limits, _ := res["limits"].(map[string]any)
			_, cpu := limits["cpu"]
			_, mem := limits["memory"]
			containers = append(containers, map[string]any{"name": cname, "image": image, "privileged": privileged, "allowPrivilegeEscalation": escalation,
				"runAsNonRoot": nonRoot, "cpuLimit": cpu, "memoryLimit": mem})
			if image != "" {
				images = append(images, ParseImage(image))
			}
		}
	}
	in["containers"] = containers
	in["images"] = imageList(images)
	return in
}

func podSpecOf(o map[string]any) map[string]any {
	kind, _ := o["kind"].(string)
	spec, _ := o["spec"].(map[string]any)
	switch kind {
	case "Pod":
		return spec
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job":
		t, _ := spec["template"].(map[string]any)
		s, _ := t["spec"].(map[string]any)
		return s
	case "CronJob":
		jt, _ := spec["jobTemplate"].(map[string]any)
		js, _ := jt["spec"].(map[string]any)
		t, _ := js["template"].(map[string]any)
		s, _ := t["spec"].(map[string]any)
		return s
	}
	return nil
}

// ImageInput builds the image subject.
func ImageInput(reference string, vulns map[string]any) map[string]any {
	r := ParseImage(reference)
	in := plain(r).(map[string]any)
	in["subject"] = "image"
	in["images"] = []any{plain(r)}
	if vulns != nil {
		in["vulnerabilities"] = vulns
	}
	return in
}

// ContainerInput builds the container subject from an agent's container
// facts (internal/agent/facts.go dockerContainer).
func ContainerInput(c map[string]any) map[string]any {
	in := map[string]any{}
	for k, v := range c {
		in[k] = v
	}
	in["subject"] = "container"
	if img, ok := c["image"].(string); ok {
		in["images"] = []any{plain(ParseImage(img))}
	}
	return in
}

// samples are representative inputs per subject: a policy is evaluated
// against them when it is saved, so misspelt fields are caught then rather
// than at a deploy.
var samples = map[string]map[string]any{
	"compose": func() map[string]any {
		in, _ := ComposeInput("shop", "services:\n  web:\n    image: ghcr.io/team/web:1.2@sha256:abc\n    privileged: false\n    restart: unless-stopped\n    mem_limit: 256m\n    labels: [team=web]\n    volumes: [/srv/web:/data]\n")
		return in
	}(),
	"container": ContainerInput(map[string]any{"name": "web", "image": "nginx:1.27", "user": "101", "privileged": false, "capAdd": []any{}, "readOnly": false, "memory": int64(268435456),
		"pidsLimit": int64(100), "networkMode": "bridge", "pidMode": "", "ipcMode": "private", "utsMode": "", "mounts": []any{}, "ports": []any{}, "securityOpt": []any{}, "restart": "unless-stopped",
		"healthcheck": true, "labels": map[string]any{}}),
	"manifest": ManifestInput(map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": "shop", "labels": map[string]any{"app": "web"}},
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "web", "image": "nginx:1.27"}}}}}}),
	"image":     ImageInput("ghcr.io/team/web:1.2", map[string]any{"critical": int64(0), "high": int64(1), "kev": int64(0)}),
	"server":    {"subject": "server", "os": map[string]any{"id": "debian", "version": "12"}, "sysctl": map[string]any{}, "packages": map[string]any{}, "users": []any{}, "ports": []any{}, "units": map[string]any{"enabled": []any{}, "active": []any{}}},
	"endpoint":  {"subject": "endpoint", "host": "shop.example.com", "port": int64(443), "certificate": map[string]any{"daysLeft": int64(40), "notAfter": "2026-12-01T00:00:00Z", "subject": "CN=shop.example.com", "issuer": "CN=R11", "names": []any{"shop.example.com"}, "hostnameMatch": true, "trusted": true, "keyType": "ECDSA", "keyBits": int64(256), "signatureAlgorithm": "ECDSA-SHA256", "ocspServer": true}, "protocols": map[string]any{"tls10": false, "tls11": false, "tls12": true, "tls13": true}, "weakCiphers": []any{}, "ocspStapled": false, "http": map[string]any{"checked": true, "hsts": true, "hstsMaxAge": int64(31536000)}},
	"asset":     {"subject": "asset", "key": "stack:1", "kind": "stack", "name": "shop", "tags": []any{"prod"}, "project": "", "stage": "production", "criticality": int64(2), "owner": "", "stateless": false, "backup": "protected", "relations": []any{}, "vulnerabilities": map[string]any{"overdue": int64(0), "critical": int64(0)}},
	"promotion": {"subject": "promotion", "source": "dev", "target": "prod", "items": []any{map[string]any{"kind": "flow", "name": "orders"}}, "approvals": int64(1), "tests": true},
	"flow":      {"subject": "flow", "kind": "flow", "name": "orders", "workspace": "default", "steps": []any{}, "schedules": int64(0), "mocked": false},
	"action":    {"subject": "action", "kind": "action", "name": "notify", "workspace": "default", "runtime": "deno", "secrets": []any{}},
}

// Subjects are what policies apply to.
var Subjects = []string{"compose", "container", "manifest", "image", "server", "endpoint", "asset", "promotion", "flow", "action"}
