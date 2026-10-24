package compliance

import (
	"fmt"
	"sort"
)

// Template is a ready policy with parameters. Expressions branch on
// input.subject, so one policy covers Compose, manifests and images.
type Template struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Subjects    []string          `json:"subjects"`
	Expr        string            `json:"expr"`
	Message     string            `json:"message"`
	Params      map[string]any    `json:"params"`
	Severity    string            `json:"severity"`
	Admission   string            `json:"admission"`
	Continuous  bool              `json:"continuous"`
	Controls    []ControlRef      `json:"controls"`
	Approval    *PolicyApproval   `json:"approval,omitempty"`
	Fleets      string            `json:"fleetsRule,omitempty"`
	parts       map[string]string // subject → expression
	messages    map[string]string
}

// branch joins per-subject expressions on input.subject.
func branch(parts map[string]string, fallback string) string {
	keys := make([]string, 0, len(parts))
	for k := range parts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 1 {
		return parts[keys[0]]
	}
	expr := fallback
	for i := len(keys) - 1; i >= 0; i-- {
		expr = fmt.Sprintf("input.subject == %q ? (%s) : (%s)", keys[i], parts[keys[i]], expr)
	}
	return expr
}

func refs(list ...string) []ControlRef {
	out := []ControlRef{}
	for _, s := range list {
		if r, err := parseMapping(s); err == nil {
			out = append(out, r)
		}
	}
	return out
}

func template(id, name, description, severity, admission string, parts, messages map[string]string, params map[string]any, controls []ControlRef) Template {
	t := Template{ID: id, Name: name, Description: description, Severity: severity, Admission: admission, Continuous: true, Params: params, Controls: controls, parts: parts, messages: messages}
	if t.Params == nil {
		t.Params = map[string]any{}
	}
	for k := range parts {
		t.Subjects = append(t.Subjects, k)
	}
	sort.Strings(t.Subjects)
	t.Expr = branch(parts, "true")
	t.Message = branch(messages, `"breaks the policy"`)
	return t
}

// Templates are the built-in policy templates: the design's examples and
// one for every Fleets governance rule and Kubernetes admission rule, so
// conversion produces equivalent policies.
var Templates = func() []Template {
	mgmt := refs("cis-controls-v8 4.1 partial", "iso27001-2022 A.8.9 partial", "soc2-2017 CC8.1 partial")
	list := []Template{
		template("no-privileged-without-approval", "No privileged containers without an approval",
			"Privileged containers can take over their host. A deploy that adds one waits for an administrator's approval of that exact definition.",
			"critical", "approve",
			map[string]string{
				"compose":   `!input.services.exists(s, has(input.services[s].privileged) && input.services[s].privileged == true)`,
				"container": `!input.privileged`,
				"manifest":  `!input.containers.exists(c, c.privileged)`,
			},
			map[string]string{
				"compose":   `"privileged service(s): " + input.services.filter(s, has(input.services[s].privileged) && input.services[s].privileged == true).join(", ")`,
				"container": `"the container " + input.name + " runs privileged"`,
				"manifest":  `input.kind + " " + input.name + " runs a privileged container"`,
			}, nil, append(refs("cis-docker 5", "soc2-2017 CC6.8 partial"), mgmt...)),
		template("approved-registries", "Images come from approved registries",
			"Every image comes from a registry on the list (a host, or a host and path prefix such as ghcr.io/team).",
			"high", "enforce",
			map[string]string{
				"compose":  `input.images.all(i, params.registries.exists(r, i.registry == r || i.reference.startsWith(r + "/")))`,
				"manifest": `input.images.all(i, params.registries.exists(r, i.registry == r || i.reference.startsWith(r + "/")))`,
				"image":    `params.registries.exists(r, input.registry == r || input.reference.startsWith(r + "/"))`,
			},
			map[string]string{
				"compose":  `"images from other registries: " + input.images.filter(i, !params.registries.exists(r, i.registry == r || i.reference.startsWith(r + "/"))).map(i, i.reference).join(", ")`,
				"manifest": `"images from other registries: " + input.images.filter(i, !params.registries.exists(r, i.registry == r || i.reference.startsWith(r + "/"))).map(i, i.reference).join(", ")`,
				"image":    `input.reference + " is not from an approved registry"`,
			}, map[string]any{"registries": []any{"docker.io", "ghcr.io"}}, refs("cis-controls-v8 2.1 partial", "iso27001-2022 A.8.19 partial", "soc2-2017 CC6.8 partial")),
		template("backups-for-prod", "Backups for anything tagged prod",
			"Stateful assets tagged prod have a verified backup.", "high", "off",
			map[string]string{"asset": `!(input.kind in ["server", "stack", "container", "k8s-cluster"]) || !("prod" in input.tags) || input.stateless || input.backup == "protected"`},
			map[string]string{"asset": `input.name + " has no verified backup (" + input.backup + ")"`}, nil,
			refs("soc2-2017 A1.2", "iso27001-2022 A.8.13", "cis-controls-v8 11.2")),
		template("certificates-14-days", "Certificates have more than 14 days left",
			"TLS certificates are renewed well before they expire.", "high", "off",
			map[string]string{"endpoint": `!has(input.certificate) || input.certificate.daysLeft > params.days`},
			map[string]string{"endpoint": `"the certificate of " + input.host + " expires in " + string(input.certificate.daysLeft) + " days"`},
			map[string]any{"days": 14}, refs("soc2-2017 CC6.7 partial", "iso27001-2022 A.8.24 partial")),
		template("no-kev-images-in-prod", "No images with known exploited vulnerabilities in production",
			"Images used in production have no vulnerability on CISA's known exploited list.", "critical", "warn",
			map[string]string{"image": `!(has(input.vulnerabilities) && input.vulnerabilities.kev > 0) || !("prod" in env.tags)`},
			map[string]string{"image": `input.reference + " has " + string(input.vulnerabilities.kev) + " known exploited vulnerabilities"`}, nil,
			refs("soc2-2017 CC7.1", "iso27001-2022 A.8.8")),
	}
	// Fleets Docker rules.
	docker := []struct{ id, name, field, expr, msg string }{
		{"no-host-namespaces", "No host namespaces", "forbidHostNamespaces", `!input.services.exists(s, ["network_mode", "pid", "ipc", "uts", "userns_mode"].exists(k, k in input.services[s] && string(input.services[s][k]) == "host"))`, `"services sharing host namespaces: " + input.services.filter(s, ["network_mode", "pid", "ipc", "uts", "userns_mode"].exists(k, k in input.services[s] && string(input.services[s][k]) == "host")).join(", ")`},
		{"no-bind-mounts", "No bind mounts outside allowed paths", "forbidBindMounts", `input.binds.all(b, params.allowedPaths.exists(p, b.source == p || b.source.startsWith(p + "/")))`, `"bind mounts outside the allowed paths: " + input.binds.filter(b, !params.allowedPaths.exists(p, b.source == p || b.source.startsWith(p + "/"))).map(b, b.service + " " + b.source).join(", ")`},
		{"no-devices", "No devices", "forbidDevices", `!input.services.exists(s, "devices" in input.services[s])`, `"services with devices: " + input.services.filter(s, "devices" in input.services[s]).join(", ")`},
		{"no-added-capabilities", "No added capabilities", "forbidCapabilities", `!input.services.exists(s, "cap_add" in input.services[s])`, `"services adding capabilities: " + input.services.filter(s, "cap_add" in input.services[s]).join(", ")`},
		{"no-sysctls", "No sysctls", "forbidSysctls", `!input.services.exists(s, "sysctls" in input.services[s])`, `"services setting sysctls: " + input.services.filter(s, "sysctls" in input.services[s]).join(", ")`},
		{"restart-policy", "Services have a restart policy", "requireRestartPolicy", `input.services.all(s, "restart" in input.services[s] || ("deploy" in input.services[s] && "restart_policy" in input.services[s].deploy))`, `"services without a restart policy: " + input.services.filter(s, !("restart" in input.services[s])).join(", ")`},
		{"memory-limit", "Services have a memory limit", "requireMemoryLimit", `input.services.all(s, "mem_limit" in input.services[s] || ("deploy" in input.services[s] && "resources" in input.services[s].deploy && "limits" in input.services[s].deploy.resources && "memory" in input.services[s].deploy.resources.limits))`, `"services without a memory limit: " + input.services.filter(s, !("mem_limit" in input.services[s])).join(", ")`},
		{"required-labels", "Services carry the required labels", "requiredLabels", `input.services.all(s, params.labels.all(l, l in input.labels[s]))`, `"services missing labels " + params.labels.join(", ")`},
	}
	for _, d := range docker {
		params := map[string]any{}
		switch d.field {
		case "forbidBindMounts":
			params["allowedPaths"] = []any{}
		case "requiredLabels":
			params["labels"] = []any{}
		}
		t := template(d.id, d.name, "Fleets governance rule "+d.field+" as a policy.", "medium", "audit", map[string]string{"compose": d.expr}, map[string]string{"compose": d.msg}, params, append(refs("cis-docker 5"), mgmt...))
		t.Fleets = "docker." + d.field
		list = append(list, t)
	}
	// Fleets registry rules.
	for _, d := range []struct{ id, name, field, expr, image, msg string }{
		{"images-by-digest", "Images are pinned by digest", "requireDigest", `input.images.all(i, i.digest != "")`, `input.digest != ""`,
			`"images without a digest: " + input.images.filter(i, i.digest == "").map(i, i.reference).join(", ")`},
		{"no-latest", "No latest tags", "forbidLatest", `input.images.all(i, i.tag != "latest" && !(i.tag == "" && i.digest == ""))`, `input.tag != "latest" && !(input.tag == "" && input.digest == "")`,
			`"images on latest: " + input.images.filter(i, i.tag == "latest" || (i.tag == "" && i.digest == "")).map(i, i.reference).join(", ")`},
	} {
		t := template(d.id, d.name, "Fleets registry rule "+d.field+" as a policy.", "medium", "audit",
			map[string]string{"compose": d.expr, "manifest": d.expr, "image": d.image},
			map[string]string{"compose": d.msg, "manifest": d.msg, "image": `input.reference + " breaks the rule"`}, nil, refs("cis-controls-v8 2.1 partial", "iso27001-2022 A.8.19 partial"))
		t.Fleets = "registries." + d.field
		list = append(list, t)
	}
	// Fleets and cluster Kubernetes rules.
	for _, d := range []struct{ id, name, field, expr, msg string }{
		{"k8s-no-default-namespace", "Workloads do not use the default namespace", "forbidDefaultNamespace", `input.namespace != "default"`, `input.kind + " " + input.name + " is in the default namespace"`},
		{"k8s-allowed-namespaces", "Workloads use allowed namespaces", "allowedNamespaces", `params.namespaces.size() == 0 || input.namespace in params.namespaces`, `input.kind + " " + input.name + " is in namespace " + input.namespace`},
		{"k8s-no-privilege-escalation", "No privileged containers or privilege escalation", "forbidPrivileged", `!input.containers.exists(c, c.privileged || c.allowPrivilegeEscalation)`, `input.kind + " " + input.name + " allows privilege escalation"`},
		{"k8s-no-host-namespaces", "No host namespaces", "forbidHostNamespaces", `!input.hostNetwork && !input.hostPID && !input.hostIPC`, `input.kind + " " + input.name + " shares host namespaces"`},
		{"k8s-no-host-path", "No hostPath volumes", "forbidHostPath", `input.hostPaths.size() == 0`, `input.kind + " " + input.name + " mounts " + input.hostPaths.join(", ")`},
		{"k8s-resource-limits", "Containers set CPU and memory limits", "requireResourceLimits", `input.containers.all(c, c.cpuLimit && c.memoryLimit)`, `input.kind + " " + input.name + " has containers without limits"`},
		{"k8s-non-root", "Containers run as non-root", "requireNonRoot", `input.containers.all(c, c.runAsNonRoot)`, `input.kind + " " + input.name + " may run as root"`},
		{"k8s-service-types", "Services use allowed types", "allowedServiceTypes", `input.kind != "Service" || params.types.size() == 0 || input.serviceType in params.types`, `"Service " + input.name + " is of type " + input.serviceType`},
		{"k8s-required-labels", "Workloads carry the required labels", "requiredLabels", `params.labels.all(l, l in input.labels)`, `input.kind + " " + input.name + " misses labels " + params.labels.filter(l, !(l in input.labels)).join(", ")`},
	} {
		params := map[string]any{}
		switch d.field {
		case "allowedNamespaces":
			params["namespaces"] = []any{}
		case "allowedServiceTypes":
			params["types"] = []any{}
		case "requiredLabels":
			params["labels"] = []any{}
		}
		t := template(d.id, d.name, "Kubernetes rule "+d.field+" as a policy.", "medium", "audit", map[string]string{"manifest": d.expr}, map[string]string{"manifest": d.msg}, params, append(refs("cis-kubernetes 5"), mgmt...))
		t.Fleets = "kubernetes." + d.field
		list = append(list, t)
	}
	return list
}()

func templateByID(id string) (Template, bool) {
	for _, t := range Templates {
		if t.ID == id {
			return t, true
		}
	}
	return Template{}, false
}
