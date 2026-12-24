package deploypolicy

import (
	"sort"
	"strings"
)

// Swarm services and Kubernetes workloads, reduced to the same items as
// Compose services and containers, so one policy judges them all.

// swarmItem corrects a service of a Compose file for docker stack deploy,
// which reads some settings elsewhere than Compose does and ignores others:
// limits and the restart policy count only under deploy.
func swarmItem(it *Item, svc map[string]any) {
	deploy := object(svc["deploy"])
	resources := object(deploy["resources"])
	limits := object(resources["limits"])
	it.Memory, it.CPU = limited(limits["memory"]), limited(limits["cpus"])
	it.Devices = it.Devices || len(list(object(resources["reservations"])["generic_resources"])) > 0
	it.Restart = scalar(object(deploy["restart_policy"])["condition"])
	it.Restart.text = swarmRestart(it.Restart.text)
	labels, _ := pairsOf(deploy["labels"], "labels")
	for k, v := range labels {
		it.Labels[k] = scalar(v)
	}
	networks := it.Networks[:0]
	for _, n := range it.Networks {
		if n.missing == "" && n.text == "host" {
			it.HostNetwork = fact{is: true}
			continue
		}
		networks = append(networks, n)
	}
	it.Networks = networks
}

// swarmRestart is a restart condition as a restart policy. Swarm restarts
// tasks unless it is told otherwise.
func swarmRestart(condition string) string {
	switch c := strings.ToLower(strings.TrimSpace(condition)); c {
	case "", "any":
		return "always"
	case "none":
		return "no"
	default:
		return c
	}
}

// FromService reads a Swarm service's specification (Docker's API form).
// networks are the names of the shared networks it joins, which the
// specification may only give as IDs.
func FromService(name string, spec map[string]any, networks []string) Item {
	task := anyMap(spec["TaskTemplate"])
	c := anyMap(task["ContainerSpec"])
	it := Item{Name: name, Kind: "service", Labels: map[string]value{}, Image: known(c["Image"])}
	resources := anyMap(task["Resources"])
	limits := anyMap(resources["Limits"])
	it.Memory = fact{is: number(limits["MemoryBytes"]) > 0}
	it.CPU = fact{is: number(limits["NanoCPUs"]) > 0}
	it.Devices = len(anyList(anyMap(resources["Reservations"])["GenericResources"])) > 0
	if test := texts(anyMap(c["Healthcheck"])["Test"]); len(test) > 0 && !strings.EqualFold(test[0], "none") {
		it.Health = fact{is: true}
	}
	for _, labels := range []map[string]any{anyMap(c["Labels"]), anyMap(spec["Labels"])} {
		for k, v := range labels {
			it.Labels[k] = known(v)
		}
	}
	for _, raw := range anyList(c["Mounts"]) {
		m := anyMap(raw)
		if text(m["Type"]) == "bind" {
			it.mount(known(m["Source"]), true)
		}
		if dev := text(anyMap(anyMap(anyMap(m["VolumeOptions"])["DriverConfig"])["Options"])["device"]); strings.HasPrefix(dev, "/") {
			it.mount(known(dev), true)
		}
	}
	for _, x := range texts(c["CapabilityAdd"]) {
		it.Caps = append(it.Caps, known(x))
	}
	it.Restart = known(swarmRestart(text(anyMap(task["RestartPolicy"])["Condition"])))
	it.Ports = len(anyList(anyMap(spec["EndpointSpec"])["Ports"]))
	for _, n := range networks {
		if n == "host" {
			it.HostNetwork = fact{is: true}
			continue
		}
		it.Networks = append(it.Networks, known(n))
	}
	sort.Slice(it.Networks, func(i, j int) bool { return it.Networks[i].raw < it.Networks[j].raw })
	return it
}

// PodTemplate finds the pods a Kubernetes object makes: the metadata and
// specification of the object itself (a Pod) or of its template. It goes by
// the object's shape, so other kinds that hold a pod template count too.
// job is set for work that ends by itself.
func PodTemplate(o map[string]any) (meta, spec map[string]any, job bool) {
	s := anyMap(o["spec"])
	if len(anyList(s["containers"])) > 0 {
		return anyMap(o["metadata"]), s, false
	}
	tmpl := anyMap(s["template"])
	if jt := anyMap(s["jobTemplate"]); jt != nil {
		tmpl, job = anyMap(anyMap(jt["spec"])["template"]), true
	}
	if o["template"] != nil && tmpl == nil {
		tmpl = anyMap(o["template"])
	}
	if ps := anyMap(tmpl["spec"]); len(anyList(ps["containers"])) > 0 {
		return anyMap(tmpl["metadata"]), ps, job || text(o["kind"]) == "Job"
	}
	return nil, nil, false
}

// podRules are answered once for a pod, containerRules for each container.
var (
	podRules       = []string{"host-network", "host-namespaces", "mounts", "labels", "restart-policy", "published-ports", "networks"}
	containerRules = []string{"privileged", "image-tag", "image-digest", "registries", "memory-limit", "cpu-limit", "health-check", "devices", "capabilities"}
)

func except(rules ...string) map[string]bool {
	out := map[string]bool{}
	for _, r := range rules {
		out[r] = true
	}
	return out
}

// FromWorkload reads a Kubernetes object: one item for the pod and one for
// each container, or one for a Service that opens ports on the nodes.
// Objects that run nothing have none. What a cluster adds by itself, such
// as a namespace's default limits, is not known here and does not count.
func FromWorkload(name string, o map[string]any) []Item {
	labels := map[string]value{}
	meta, spec, job := PodTemplate(o)
	for _, m := range []map[string]any{anyMap(o["metadata"]), meta} {
		for k, v := range anyMap(m["labels"]) {
			labels[k] = known(v)
		}
	}
	if spec == nil {
		s := anyMap(o["spec"])
		if t := text(s["type"]); text(o["kind"]) == "Service" && (t == "NodePort" || t == "LoadBalancer") {
			return []Item{{Name: name, Kind: "workload", Labels: labels, Ports: len(anyList(s["ports"])), Unknown: except(append(containerRules,
				"host-network", "host-namespaces", "mounts", "labels", "restart-policy", "networks")...)}}
		}
		return nil
	}
	pod := Item{Name: name, Kind: "workload", Labels: labels, Unknown: except(append(containerRules, "networks")...)}
	pod.HostNetwork = fact{is: spec["hostNetwork"] == true}
	for _, ns := range [][2]string{{"hostPID", "pid"}, {"hostIPC", "ipc"}} {
		if spec[ns[0]] == true {
			pod.HostNamespaces = append(pod.HostNamespaces, named{ns[1], fact{is: true}})
		}
	}
	devices := false
	for _, raw := range anyList(spec["volumes"]) {
		host := anyMap(anyMap(raw)["hostPath"])
		pod.mount(known(host["path"]), host != nil)
		if t := text(host["type"]); t == "CharDevice" || t == "BlockDevice" {
			devices = true
		}
	}
	switch text(spec["restartPolicy"]) {
	case "", "Always":
		pod.Restart = known("always")
	case "OnFailure":
		pod.Restart = known("on-failure")
	default:
		pod.Restart = known("no")
	}
	if job {
		// A job that starts over for ever is no job.
		pod.Unknown["restart-policy"] = true
	}
	podLimits := anyMap(anyMap(spec["resources"])["limits"])
	podWindows := anyMap(anyMap(spec["securityContext"])["windowsOptions"])
	items := []Item{}
	container := func(c map[string]any, health bool) {
		it := Item{Name: name + " (" + text(c["name"]) + ")", Kind: "workload", Labels: labels, Image: known(c["image"]), Unknown: except(podRules...)}
		security := anyMap(c["securityContext"])
		it.Privileged = fact{is: security["privileged"] == true || podWindows["hostProcess"] == true || anyMap(security["windowsOptions"])["hostProcess"] == true}
		for _, x := range texts(anyMap(security["capabilities"])["add"]) {
			it.Caps = append(it.Caps, known(x))
		}
		resources := anyMap(c["resources"])
		limits := anyMap(resources["limits"])
		it.Memory = fact{is: amount(limits["memory"]) || amount(podLimits["memory"])}
		it.CPU = fact{is: amount(limits["cpu"]) || amount(podLimits["cpu"])}
		it.Devices = devices || len(anyList(resources["claims"])) > 0
		for _, m := range []map[string]any{limits, anyMap(resources["requests"])} {
			for k, v := range m {
				// Extended resources, such as a vendor's GPUs, have a domain.
				it.Devices = it.Devices || strings.Contains(k, "/") && amount(v)
			}
		}
		if health {
			it.Health = fact{is: c["livenessProbe"] != nil || c["readinessProbe"] != nil}
		} else {
			it.Unknown["health-check"] = true
		}
		for _, p := range anyList(c["ports"]) {
			if number(anyMap(p)["hostPort"]) > 0 {
				pod.Ports++
			}
		}
		items = append(items, it)
	}
	for _, c := range anyList(spec["initContainers"]) {
		container(anyMap(c), false)
	}
	for _, c := range anyList(spec["containers"]) {
		container(anyMap(c), !job)
	}
	// Added to a pod that runs, to look into it; they cannot have limits.
	for _, c := range anyList(spec["ephemeralContainers"]) {
		container(anyMap(c), false)
		last := items[len(items)-1].Unknown
		last["memory-limit"], last["cpu-limit"] = true, true
	}
	return append([]Item{pod}, items...)
}

// amount reports a Kubernetes quantity above zero, written as text or as a
// number.
func amount(v any) bool {
	if s := strings.TrimSpace(text(v)); s != "" {
		return !strings.HasPrefix(s, "-") && strings.ContainsAny(s, "123456789")
	}
	return number(v) > 0
}

// workloadFixes say what to change in a manifest, where the words for a
// Compose file would not help.
var workloadFixes = map[string]string{
	"privileged":      "Remove securityContext.privileged, and add only the capabilities the container needs.",
	"host-network":    "Remove hostNetwork, and reach the pods through a Service.",
	"host-namespaces": "Remove hostPID and hostIPC.",
	"memory-limit":    "Set resources.limits.memory on the container.",
	"cpu-limit":       "Set resources.limits.cpu on the container.",
	"health-check":    "Add a readinessProbe or a livenessProbe.",
	"labels":          "Add the missing labels to the workload or its pod template.",
	"mounts":          "Remove the hostPath volume, or mount only the folder the workload needs.",
	"devices":         "Remove the device: a resource with a vendor's name, or a hostPath of a device type.",
	"capabilities":    "Remove the capability from securityContext.capabilities.add.",
	"restart-policy":  "Set the pod's restartPolicy.",
	"published-ports": "Open fewer node ports, and reach the rest inside the cluster.",
}

func (it Item) fix(info RuleInfo) string {
	if f := workloadFixes[info.ID]; it.Kind == "workload" && f != "" {
		return f
	}
	return info.Fix
}
