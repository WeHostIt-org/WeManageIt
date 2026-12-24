package deploypolicy

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// fact is an answer that may depend on a variable nobody here knows.
type fact struct {
	is      bool
	missing string
}

type named struct {
	name string
	fact
}

// Item is one service or container, reduced to what the rules ask about.
type Item struct {
	Name string
	// Kind is service, container or workload, for messages.
	Kind           string
	Image          value
	Built          bool
	Privileged     fact
	HostNetwork    fact
	HostNamespaces []named
	Memory, CPU    fact
	Health         fact
	Labels         map[string]value
	Mounts         []value
	Caps           []value
	Devices        bool
	Restart        value
	Ports          int
	PortsMissing   string
	Networks       []value
	// Unknown are rules this item cannot answer (facts an older agent does
	// not report); they are left out instead of guessed.
	Unknown map[string]bool
}

func (it *Item) mount(v value, ok bool) {
	if ok {
		it.Mounts = append(it.Mounts, v)
	}
}

// ports counts one entry of a ports list.
func (it *Item) ports(v any) {
	target, published := value{}, value{}
	if m := object(v); m != nil {
		target, published = scalar(m["target"]), scalar(m["published"])
	} else {
		s := scalar(v)
		if s.missing != "" {
			it.PortsMissing = s.missing
			it.Ports++
			return
		}
		spec, _, _ := strings.Cut(s.text, "/")
		target.text = spec[strings.LastIndex(spec, ":")+1:]
		if rest := strings.TrimSuffix(spec, target.text); rest != "" {
			rest = strings.TrimSuffix(rest, ":")
			published.text = rest[strings.LastIndex(rest, ":")+1:]
		}
	}
	for _, x := range []value{target, published} {
		if x.missing != "" {
			it.PortsMissing = x.missing
		}
	}
	it.Ports += max(portCount(target.text), portCount(published.text))
}

// portCount is how many ports "80" or "8000-8010" names, at least one.
func portCount(s string) int {
	from, to, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 1
	}
	a, err := strconv.Atoi(from)
	b, err2 := strconv.Atoi(to)
	if err != nil || err2 != nil || b < a {
		return 1
	}
	return b - a + 1
}

// Violation is a rule something breaks.
type Violation struct {
	Rule     string `json:"rule"`
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Severity string `json:"severity"`
	// Item is the service or container; empty when it is about the file.
	Item    string `json:"item,omitempty"`
	Message string `json:"message"`
	Fix     string `json:"fix"`
	// Unknown is set when the rule counts as broken because a variable's
	// value is not known here.
	Unknown bool `json:"unknown,omitempty"`
}

// String is a violation in one line.
func (v Violation) String() string {
	if v.Item == "" {
		return v.Message
	}
	return v.Item + ": " + v.Message
}

// Check returns what items break, in the order of the rules. missing is
// what of the deployment could not be read, for the checkable rule.
func Check(rules []Rule, items []Item, missing []string) []Violation {
	out := []Violation{}
	for _, r := range rules {
		info, ok := Info(r.Rule)
		if !ok || r.Mode == Off || r.Mode == "" {
			continue
		}
		add := func(item, message, fix string, unknown bool) {
			out = append(out, Violation{Rule: r.Rule, Name: info.Name, Mode: r.Mode, Severity: info.Severity, Item: item, Message: message, Fix: fix, Unknown: unknown})
		}
		if r.Rule == "checkable" {
			for _, m := range missing {
				add("", "not everything can be checked: "+m, info.Fix, false)
			}
			continue
		}
		for _, it := range items {
			if it.Unknown[r.Rule] {
				continue
			}
			for _, m := range it.breaks(r) {
				add(it.Name, m.text, it.fix(info), m.unknown)
			}
		}
	}
	return out
}

type broken struct {
	text    string
	unknown bool
}

func unknown(what, name string) broken {
	return broken{what + " depends on the variable " + name + ", whose value is not known here", true}
}

// breaks says how an item breaks a rule. Messages show what the file says,
// never what a variable was filled in with: that may be a secret.
func (it Item) breaks(r Rule) []broken {
	one := func(f fact, what, message string) []broken {
		switch {
		case f.is:
			return []broken{{message, false}}
		case f.missing != "":
			return []broken{unknown(what, f.missing)}
		}
		return nil
	}
	need := func(f fact, what, message string) []broken {
		switch {
		case f.is:
			return nil
		case f.missing != "":
			return []broken{unknown(what, f.missing)}
		}
		return []broken{{message, false}}
	}
	switch r.Rule {
	case "privileged":
		return one(it.Privileged, "privileged", "runs privileged")
	case "host-network":
		return one(it.HostNetwork, "the network mode", "uses the host's network")
	case "host-namespaces":
		out := []broken{}
		for _, n := range it.HostNamespaces {
			out = append(out, one(n.fact, "the "+n.name+" namespace", "shares the host's "+n.name+" namespace")...)
		}
		return out
	case "image-tag", "image-digest", "registries":
		return it.image(r)
	case "memory-limit":
		return need(it.Memory, "the memory limit", "has no memory limit")
	case "cpu-limit":
		return need(it.CPU, "the CPU limit", "has no CPU limit")
	case "health-check":
		return need(it.Health, "the health check", "has no health check")
	case "labels":
		missing := []string{}
		for _, k := range r.Values {
			if v, ok := it.Labels[k]; !ok || strings.TrimSpace(v.text) == "" && v.missing == "" {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			return []broken{{"lacks the label " + strings.Join(missing, ", "), false}}
		}
	case "mounts":
		return it.mounts(r.Values)
	case "devices":
		if it.Devices {
			return []broken{{"uses devices of the server", false}}
		}
	case "capabilities":
		out := []broken{}
		for _, c := range it.Caps {
			name := capability(c.text)
			switch {
			case c.missing != "":
				out = append(out, unknown("an added capability", c.missing))
			case name == "ALL" || slices.Contains(r.Values, name):
				out = append(out, broken{"adds the capability " + clip(name), false})
			}
		}
		return out
	case "restart-policy":
		policy, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(it.Restart.text)), ":")
		if policy == "" {
			policy = "no"
		}
		if it.Restart.missing != "" {
			return []broken{unknown("the restart policy", it.Restart.missing)}
		}
		if !slices.Contains(r.Values, policy) {
			return []broken{{"has the restart policy " + clip(policy), false}}
		}
	case "published-ports":
		if it.PortsMissing != "" {
			return []broken{unknown("a published port", it.PortsMissing)}
		}
		if it.Ports > r.Max {
			return []broken{{fmt.Sprintf("publishes %d ports, more than %d", it.Ports, r.Max), false}}
		}
	case "networks":
		out := []broken{}
		for _, n := range it.Networks {
			switch {
			case n.missing != "":
				out = append(out, unknown("a network", n.missing))
			case !slices.Contains(r.Values, n.text):
				out = append(out, broken{"joins the network " + clip(n.raw), false})
			}
		}
		return out
	}
	return nil
}

func capability(s string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(s)), "CAP_")
}

func (it Item) image(r Rule) []broken {
	if strings.TrimSpace(it.Image.raw) == "" {
		// What is built from source has no image to judge yet.
		return nil
	}
	if it.Image.missing != "" {
		return []broken{unknown("the image", it.Image.missing)}
	}
	shown := clip(it.Image.raw)
	registry, repository, tag, digest := splitImage(it.Image.text)
	switch r.Rule {
	case "image-digest":
		if digest == "" && !it.Built {
			return []broken{{"runs " + shown + ", which names no digest", false}}
		}
	case "image-tag":
		if digest != "" || it.Built {
			return nil
		}
		if tag == "" {
			return []broken{{"runs " + shown + ", which names no version", false}}
		}
		if slices.Contains(r.Values, tag) {
			return []broken{{"runs " + shown + ", a tag that moves", false}}
		}
	case "registries":
		full := registry + "/" + repository
		for _, v := range r.Values {
			if v == registry || full == v || strings.HasPrefix(full, v+"/") {
				return nil
			}
		}
		return []broken{{"runs " + shown + ", which is not from an allowed registry", false}}
	}
	return nil
}

// splitImage reads an image reference; images without a registry are
// Docker Hub's (docker.io).
func splitImage(ref string) (registry, repository, tag, digest string) {
	rest, digest, _ := strings.Cut(strings.TrimSpace(ref), "@")
	registry = "docker.io"
	if first, after, ok := strings.Cut(rest, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		registry, rest = strings.ToLower(first), after
		if registry == "index.docker.io" || registry == "registry-1.docker.io" {
			registry = "docker.io"
		}
	}
	if i := strings.LastIndex(rest, ":"); i > strings.LastIndex(rest, "/") {
		rest, tag = rest[:i], rest[i+1:]
	}
	if registry == "docker.io" && !strings.Contains(rest, "/") {
		rest = "library/" + rest
	}
	return registry, rest, tag, digest
}

func (it Item) mounts(forbidden []string) []broken {
	out := []broken{}
	for _, m := range it.Mounts {
		if m.missing != "" {
			out = append(out, unknown("a mounted path", m.missing))
			continue
		}
		p := m.text
		if !strings.HasPrefix(p, "/") {
			// A path in the project's folder. One that climbs out of it may
			// reach anything: judge what it names after climbing.
			p = path.Clean(strings.TrimPrefix(p, "~/"))
			climbed := false
			for strings.HasPrefix(p, "../") {
				p, climbed = strings.TrimPrefix(p, "../"), true
			}
			if !climbed || p == ".." {
				continue
			}
			p = "/" + p
		}
		p = hostPath(p)
		for _, f := range forbidden {
			if p == f || f != "/" && (strings.HasPrefix(p, f+"/") || p == "/" || strings.HasPrefix(f, p+"/")) {
				out = append(out, broken{"mounts " + clip(m.raw) + " from the server", false})
				break
			}
		}
	}
	return out
}

// HasLabel reports whether an item carries one of the labels, given as
// name or name=value. A label whose value is not known here counts, so a
// rule is not skipped for want of a variable.
func (it Item) HasLabel(labels []string) bool {
	for _, l := range labels {
		k, want, exact := strings.Cut(l, "=")
		v, ok := it.Labels[k]
		if ok && (!exact || v.missing != "" || v.text == want) {
			return true
		}
	}
	return false
}

// Worst is the strictest mode among violations.
func Worst(list []Violation) string {
	worst := Off
	for _, v := range list {
		if Stricter(v.Mode, worst) {
			worst = v.Mode
		}
	}
	return worst
}

// FromCreate reads a container's create request (Docker's API form: the
// container's configuration with a HostConfig). Core uses it for containers
// it creates and for a tenant's.
func FromCreate(name string, config map[string]any) Item {
	host := anyMap(config["HostConfig"])
	it := Item{Name: name, Kind: "container", Labels: map[string]value{}, Image: known(config["Image"])}
	it.Privileged = fact{is: host["Privileged"] == true}
	mode := text(host["NetworkMode"])
	it.HostNetwork = fact{is: mode == "host"}
	for _, ns := range [][2]string{{"PidMode", "pid"}, {"IpcMode", "ipc"}, {"UTSMode", "uts"}, {"UsernsMode", "userns"}, {"CgroupnsMode", "cgroup"}} {
		if text(host[ns[0]]) == "host" {
			it.HostNamespaces = append(it.HostNamespaces, named{ns[1], fact{is: true}})
		}
	}
	it.Memory = fact{is: number(host["Memory"]) > 0}
	it.CPU = fact{is: number(host["NanoCpus"]) > 0 || number(host["CpuQuota"]) > 0}
	if test := texts(anyMap(config["Healthcheck"])["Test"]); len(test) > 0 && !strings.EqualFold(test[0], "none") {
		it.Health = fact{is: true}
	}
	for k, v := range anyMap(config["Labels"]) {
		it.Labels[k] = known(v)
	}
	for _, b := range texts(host["Binds"]) {
		if src, _, ok := strings.Cut(b, ":"); ok && strings.HasPrefix(src, "/") {
			it.mount(known(src), true)
		}
	}
	for _, raw := range anyList(host["Mounts"]) {
		m := anyMap(raw)
		if text(m["Type"]) == "bind" {
			it.mount(known(m["Source"]), true)
		}
		if dev := text(anyMap(anyMap(anyMap(m["VolumeOptions"])["DriverConfig"])["Options"])["device"]); strings.HasPrefix(dev, "/") {
			it.mount(known(dev), true)
		}
	}
	for _, c := range texts(host["CapAdd"]) {
		it.Caps = append(it.Caps, known(c))
	}
	it.Devices = len(anyList(host["Devices"]))+len(anyList(host["DeviceRequests"]))+len(texts(host["DeviceCgroupRules"])) > 0
	it.Restart = known(anyMap(host["RestartPolicy"])["Name"])
	for _, bindings := range anyMap(host["PortBindings"]) {
		it.Ports += max(1, len(anyList(bindings)))
	}
	if host["PublishAllPorts"] == true {
		it.Ports += max(1, len(anyMap(config["ExposedPorts"])))
	}
	joined := map[string]bool{}
	add := func(n string) {
		switch n {
		case "", "default", "bridge", "none", "host":
			return
		}
		if !joined[n] {
			joined[n] = true
			it.Networks = append(it.Networks, known(n))
		}
	}
	add(mode)
	for n := range anyMap(anyMap(config["NetworkingConfig"])["EndpointsConfig"]) {
		add(n)
	}
	sort.Slice(it.Networks, func(i, j int) bool { return it.Networks[i].raw < it.Networks[j].raw })
	return it
}

// FromFacts reads what an agent reports about a container that runs. Facts
// an older agent does not send leave their rule out.
func FromFacts(c map[string]any) Item {
	labels := anyMap(c["labels"])
	it := Item{Name: text(c["name"]), Kind: "container", Labels: map[string]value{}, Image: known(c["image"]), Unknown: map[string]bool{}}
	for k, v := range labels {
		it.Labels[k] = known(v)
	}
	need := func(key, rule string) bool {
		if _, ok := c[key]; !ok {
			it.Unknown[rule] = true
			return false
		}
		return true
	}
	it.Privileged = fact{is: c["privileged"] == true}
	it.HostNetwork = fact{is: text(c["networkMode"]) == "host"}
	for _, ns := range [][2]string{{"pidMode", "pid"}, {"ipcMode", "ipc"}, {"utsMode", "uts"}, {"usernsMode", "userns"}, {"cgroupnsMode", "cgroup"}} {
		if text(c[ns[0]]) == "host" {
			it.HostNamespaces = append(it.HostNamespaces, named{ns[1], fact{is: true}})
		}
	}
	it.Memory = fact{is: number(c["memory"]) > 0}
	if need("cpuLimited", "cpu-limit") {
		it.CPU = fact{is: c["cpuLimited"] == true}
	}
	it.Health = fact{is: c["healthcheck"] == true}
	for _, raw := range anyList(c["mounts"]) {
		if m := anyMap(raw); text(m["type"]) == "bind" {
			it.mount(known(m["source"]), true)
		}
	}
	for _, x := range texts(c["capAdd"]) {
		it.Caps = append(it.Caps, known(x))
	}
	if need("devices", "devices") {
		it.Devices = c["devices"] == true
	}
	it.Restart = known(c["restart"])
	if text(labels["com.docker.swarm.service.name"]) != "" {
		// Swarm starts a new task instead of restarting a container.
		it.Unknown["restart-policy"] = true
	}
	it.Ports = len(anyList(c["publishedPorts"]))
	if need("networks", "networks") {
		project, stack := text(labels["com.docker.compose.project"]), text(labels["com.docker.stack.namespace"])
		for _, n := range texts(c["networks"]) {
			switch {
			case n == "bridge" || n == "none" || n == "host":
			case project != "" && strings.HasPrefix(n, project+"_"):
			case n == "ingress" || stack != "" && strings.HasPrefix(n, stack+"_"):
			default:
				it.Networks = append(it.Networks, known(n))
			}
		}
	}
	return it
}

// Plain turns any JSON-like value into the maps and lists FromCreate reads.
func Plain(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func known(v any) value { s := text(v); return value{raw: s, text: s} }
func text(v any) string { s, _ := v.(string); return s }
func anyMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
func anyList(v any) []any { l, _ := v.([]any); return l }
func texts(v any) []string {
	out := []string{}
	if s, ok := v.(string); ok {
		return append(out, s)
	}
	for _, x := range anyList(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	}
	return 0
}
