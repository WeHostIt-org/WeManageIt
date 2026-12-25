package workload

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Limits on a tenant's Compose file.
const (
	MaxComposeBytes    = 256 << 10
	MaxComposeServices = 100
	// MaxComposeContainers is the most containers one file may run, its
	// services' replicas together.
	MaxComposeContainers = 100
)

// PrepareCompose validates a tenant's Compose file and returns it as Core
// sends it: the same settings, with the tenant's label added to every
// service, network and volume. The tenant's own file may not set that
// label (or any reserved one).
func PrepareCompose(tenant int64, definition string) (string, error) {
	doc, err := parseCompose(definition)
	if err != nil {
		return "", err
	}
	v := &validator{tenant: tenant, prepare: true}
	if err := v.document(doc); err != nil {
		return "", err
	}
	v.label(doc)
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	_ = enc.Close()
	return b.String(), nil
}

// CheckCompose validates a prepared Compose file (every service, network
// and volume must carry the tenant's label) and returns the host ports it
// publishes. Core runs it before sending and the agent before running.
func CheckCompose(tenant int64, definition string) ([]HostPort, error) {
	doc, err := parseCompose(definition)
	if err != nil {
		return nil, err
	}
	v := &validator{tenant: tenant}
	if err := v.document(doc); err != nil {
		return nil, err
	}
	return v.ports, nil
}

// MapImages asks replace about the image of every service in a prepared
// Compose file and returns the file with the images it answered. The file is
// returned as it is when nothing changes.
func MapImages(definition string, replace func(image string) string) (string, error) {
	doc, err := parseCompose(definition)
	if err != nil {
		return "", err
	}
	services, err := pairs(get(doc, "services"), "services")
	if err != nil {
		return "", err
	}
	changed := false
	for _, s := range services {
		n := get(s[1], "image")
		image, ok := scalar(n)
		if !ok {
			continue
		}
		if to := replace(image); to != image {
			n.Value, n.Style, changed = to, yaml.DoubleQuotedStyle, true
		}
	}
	if !changed {
		return definition, nil
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	_ = enc.Close()
	return b.String(), nil
}

// parseCompose reads exactly one YAML document with no anchors, aliases,
// merge keys, explicit tags, duplicate keys or variables.
func parseCompose(definition string) (*yaml.Node, error) {
	if len(definition) > MaxComposeBytes {
		return nil, refuse("Compose files larger than 256 KB")
	}
	dec := yaml.NewDecoder(strings.NewReader(definition))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, refuse("a Compose file that cannot be read")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, refuse("more than one YAML document")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, refuse("a Compose file that is not a mapping")
	}
	if err := walk(doc.Content[0], 0); err != nil {
		return nil, err
	}
	return doc.Content[0], nil
}

// walk refuses the YAML features that would let a file say one thing to
// the validator and another to Compose.
func walk(n *yaml.Node, depth int) error {
	if depth > 32 {
		return refuse("Compose files nested this deeply")
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return refuse("YAML anchors and aliases")
	}
	if n.Style&yaml.TaggedStyle != 0 {
		return refuse("YAML tags")
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!merge" || (n.Value == "<<" && n.Style == 0) {
			return refuse("YAML merge keys")
		}
		if strings.Contains(strings.ReplaceAll(n.Value, "$$", ""), "$") {
			return refuse("variables (write values out, or escape a dollar sign as $$)")
		}
		switch n.Tag {
		case "!!str", "!!int", "!!bool", "!!float", "!!null", "!!timestamp":
		default:
			return refuse("YAML tags")
		}
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				return refuse("mapping keys that are not text")
			}
			if seen[k.Value] {
				return refuse("duplicate keys")
			}
			seen[k.Value] = true
		}
		fallthrough
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
	default:
		return refuse("this YAML")
	}
	return nil
}

type validator struct {
	tenant   int64
	prepare  bool
	networks map[string]bool
	volumes  map[string]bool
	ports    []HostPort
	// containers and published count the file's containers (replicas
	// included) and the host ports they publish, Docker's choices too.
	containers, published int
}

// replicasOf is how many containers a service runs: scale, or
// deploy.replicas, one when neither is set.
func replicasOf(n *yaml.Node) (int, error) {
	count, set := 0, false
	for _, c := range []*yaml.Node{get(n, "scale"), get(get(n, "deploy"), "replicas")} {
		if c == nil {
			continue
		}
		s, _ := scalar(c)
		i, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || i < 0 || i > MaxComposeContainers {
			return 0, refuse("a number of replicas that is not a whole number up to " + strconv.Itoa(MaxComposeContainers))
		}
		count, set = max(count, i), true
	}
	if !set {
		count = 1
	}
	return count, nil
}

// pairs returns a mapping's keys and values; a null value is an empty
// mapping.
func pairs(n *yaml.Node, what string) ([][2]*yaml.Node, error) {
	if n == nil || n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, refuse(what + " that is not a mapping")
	}
	out := make([][2]*yaml.Node, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
	}
	return out, nil
}

func get(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func scalar(n *yaml.Node) (string, bool) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		return "", false
	}
	return n.Value, true
}

// strings of a sequence (or one scalar).
func texts(n *yaml.Node) ([]string, error) {
	if n == nil {
		return nil, nil
	}
	if s, ok := scalar(n); ok {
		return []string{s}, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, refuse("a list that is not a list")
	}
	out := []string{}
	for _, c := range n.Content {
		s, ok := scalar(c)
		if !ok {
			return nil, refuse("a list of things that are not text")
		}
		out = append(out, s)
	}
	return out, nil
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

func (v *validator) document(root *yaml.Node) error {
	top, _ := pairs(root, "a Compose file")
	var services *yaml.Node
	v.networks, v.volumes = map[string]bool{"default": true}, map[string]bool{}
	for _, p := range top {
		switch k := p[0].Value; k {
		case "services":
			services = p[1]
		case "version":
			if _, ok := scalar(p[1]); !ok {
				return refuse("a version that is not text")
			}
		case "networks":
			ns, err := pairs(p[1], "networks")
			if err != nil {
				return err
			}
			for _, n := range ns {
				if !serviceName.MatchString(n[0].Value) {
					return refuse("this network name")
				}
				if err := v.network(n[1]); err != nil {
					return err
				}
				v.networks[n[0].Value] = true
			}
		case "volumes":
			vs, err := pairs(p[1], "volumes")
			if err != nil {
				return err
			}
			for _, n := range vs {
				if !serviceName.MatchString(n[0].Value) {
					return refuse("this volume name")
				}
				if err := v.volume(n[1]); err != nil {
					return err
				}
				v.volumes[n[0].Value] = true
			}
		case "include":
			return refuse("include (files from the server)")
		case "secrets", "configs":
			return refuse("Compose secrets and configs")
		case "name":
			return refuse("a project name in the file")
		default:
			return refuse("the Compose setting " + strconv.Quote(k))
		}
	}
	svcs, err := pairs(services, "services")
	if err != nil {
		return err
	}
	if len(svcs) == 0 {
		return refuse("a Compose file without services")
	}
	if len(svcs) > MaxComposeServices {
		return refuse("more than 100 services")
	}
	names := map[string]bool{}
	for _, s := range svcs {
		names[s[0].Value] = true
	}
	for _, s := range svcs {
		if !serviceName.MatchString(s[0].Value) {
			return refuse("this service name")
		}
		if err := v.service(s[1], names); err != nil {
			return err
		}
	}
	if v.containers > MaxComposeContainers {
		return refuse("more than " + strconv.Itoa(MaxComposeContainers) + " containers in one Compose file")
	}
	if v.published > MaxHostPorts {
		return refuse("publishing more than " + strconv.Itoa(MaxHostPorts) + " host ports at once")
	}
	return nil
}

// network allows a bridge network of the project's own, with Docker's
// addressing.
func (v *validator) network(n *yaml.Node) error {
	ps, err := pairs(n, "a network")
	if err != nil {
		return err
	}
	for _, p := range ps {
		switch p[0].Value {
		case "driver":
			if d, _ := scalar(p[1]); d != "bridge" {
				return refuse("network drivers other than bridge")
			}
		case "internal", "attachable", "enable_ipv6", "enable_ipv4":
		case "labels":
		case "external", "name":
			return refuse("networks outside the project")
		case "ipam", "driver_opts":
			return refuse("custom network addressing and driver options")
		default:
			return refuse("the network setting " + strconv.Quote(p[0].Value))
		}
	}
	return v.labels(get(n, "labels"))
}

// volume allows a local volume of the project's own with no options.
func (v *validator) volume(n *yaml.Node) error {
	ps, err := pairs(n, "a volume")
	if err != nil {
		return err
	}
	for _, p := range ps {
		switch p[0].Value {
		case "labels":
		case "external", "name":
			return refuse("volumes outside the project")
		case "driver", "driver_opts":
			return refuse("volume drivers and their options")
		default:
			return refuse("the volume setting " + strconv.Quote(p[0].Value))
		}
	}
	return v.labels(get(n, "labels"))
}

// labels checks a labels mapping or list: no reserved label from the
// tenant (prepare), and the tenant's label present (check).
func (v *validator) labels(n *yaml.Node) error {
	values := map[string]string{}
	if n != nil {
		if n.Kind == yaml.SequenceNode {
			list, err := texts(n)
			if err != nil {
				return err
			}
			for _, l := range list {
				k, val, _ := strings.Cut(l, "=")
				values[k] = val
			}
		} else {
			ps, err := pairs(n, "labels")
			if err != nil {
				return err
			}
			for _, p := range ps {
				s, _ := scalar(p[1])
				values[p[0].Value] = s
			}
		}
	}
	for k, val := range values {
		if k == Label && !v.prepare {
			if val != strconv.FormatInt(v.tenant, 10) {
				return refuse("objects labelled for another tenant")
			}
			continue
		}
		if reservedLabel(k) {
			return refuse(reservedWhat)
		}
	}
	if !v.prepare {
		if _, ok := values[Label]; !ok {
			return refuse("objects without the tenant's label")
		}
	}
	return nil
}

// serviceKeys are the service settings a tenant may use. Settings not
// listed are refused, so a setting Compose adds later is refused until it
// is reviewed.
var serviceKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true, "ports": true, "expose": true,
	"networks": true, "network_mode": true, "volumes": true, "restart": true, "healthcheck": true, "labels": true,
	"depends_on": true, "working_dir": true, "user": true, "tty": true, "stdin_open": true, "stop_signal": true,
	"stop_grace_period": true, "read_only": true, "tmpfs": true, "init": true, "hostname": true, "domainname": true,
	"dns": true, "dns_search": true, "dns_opt": true, "extra_hosts": true, "cap_add": true, "cap_drop": true,
	"security_opt": true, "deploy": true, "mem_limit": true, "memswap_limit": true, "mem_reservation": true,
	"mem_swappiness": true, "cpus": true, "cpu_shares": true, "cpu_period": true, "cpu_quota": true,
	"pids_limit": true, "logging": true, "shm_size": true, "platform": true, "pull_policy": true, "scale": true,
	"profiles": true, "group_add": true, "oom_score_adj": true, "privileged": true,
}

// refusedServiceKeys say why a known setting is refused.
var refusedServiceKeys = map[string]string{
	"build":               "image builds",
	"extends":             "extends",
	"env_file":            "env files (files from the server)",
	"container_name":      "container names (Core names containers)",
	"volumes_from":        "volumes from other containers",
	"devices":             "host devices",
	"device_cgroup_rules": "host devices",
	"gpus":                "host devices",
	"pid":                 "host and shared namespaces",
	"ipc":                 "host and shared namespaces",
	"uts":                 "host and shared namespaces",
	"userns_mode":         "host and shared namespaces",
	"cgroup":              "host and shared namespaces",
	"cgroup_parent":       "a cgroup parent",
	"sysctls":             "sysctls",
	"ulimits":             "ulimits",
	"secrets":             "Compose secrets and configs",
	"configs":             "Compose secrets and configs",
	"links":               "links",
	"external_links":      "links",
	"runtime":             "other container runtimes",
	"isolation":           "this isolation",
	"oom_kill_disable":    "turning off the OOM killer",
	"storage_opt":         "storage options",
	"blkio_config":        "block device settings",
	"mac_address":         "MAC addresses",
	"credential_spec":     "credential specs",
}

func (v *validator) service(n *yaml.Node, services map[string]bool) error {
	ps, err := pairs(n, "a service")
	if err != nil {
		return err
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return refuse("a service without settings")
	}
	for _, p := range ps {
		k := p[0].Value
		if why, ok := refusedServiceKeys[k]; ok {
			return refuse(why)
		}
		if !serviceKeys[k] {
			return refuse("the service setting " + strconv.Quote(k))
		}
	}
	if img, _ := scalar(get(n, "image")); strings.TrimSpace(img) == "" {
		return refuse("services without an image")
	}
	if p := get(n, "privileged"); p != nil {
		if s, _ := scalar(p); s != "false" {
			return refuse("privileged containers")
		}
	}
	// No pulls for tenants (TN5 part three): a pull may name any registry
	// the node reaches, internal addresses included. Every service runs an
	// image already on the server: Core sets pull_policy: never where the
	// file sets none, and the agent requires it.
	if p := get(n, "pull_policy"); p != nil {
		if s, _ := scalar(p); s != "never" {
			return refuse(noPulls)
		}
	} else if !v.prepare {
		return refuse(noPulls)
	}
	if m := get(n, "network_mode"); m != nil {
		if s, _ := scalar(m); s != "none" {
			return refuse("network modes other than none (the host's or another container's)")
		}
	}
	caps, err := texts(get(n, "cap_add"))
	if err != nil {
		return err
	}
	for _, c := range caps {
		if !defaultCap(c) {
			return refuse("added capabilities")
		}
	}
	drops, err := texts(get(n, "cap_drop"))
	if err != nil {
		return err
	}
	if !v.prepare && !dropsRaw(drops) {
		return refuse("services that keep NET_RAW (leave cap_drop out or add NET_RAW to it, and WeManageIt sets it)")
	}
	opts, err := texts(get(n, "security_opt"))
	if err != nil {
		return err
	}
	for _, o := range opts {
		if !safeSecurityOpt(o) {
			return refuse("security options other than no-new-privileges")
		}
	}
	if s, ok := scalar(get(n, "oom_score_adj")); ok {
		if i, err := strconv.Atoi(s); err != nil || i < 0 {
			return refuse("a negative OOM score")
		}
	}
	if s, ok := scalar(get(n, "memswap_limit")); ok && strings.HasPrefix(strings.TrimSpace(s), "-") {
		return refuse("unlimited swap")
	}
	if err := v.serviceNetworks(get(n, "networks")); err != nil {
		return err
	}
	if err := v.serviceVolumes(get(n, "volumes")); err != nil {
		return err
	}
	published, err := v.servicePorts(get(n, "ports"))
	if err != nil {
		return err
	}
	replicas, err := replicasOf(n)
	if err != nil {
		return err
	}
	v.containers += replicas
	v.published += published * max(replicas, 1)
	if err := dependsOn(get(n, "depends_on"), services); err != nil {
		return err
	}
	if err := v.labels(get(n, "labels")); err != nil {
		return err
	}
	if l := get(n, "logging"); l == nil {
		if !v.prepare {
			return refuse("services without a log size limit (leave logging out and WeManageIt sets it)")
		}
	} else {
		lp, err := pairs(l, "logging")
		if err != nil {
			return err
		}
		for _, p := range lp {
			if p[0].Value != "driver" && p[0].Value != "options" {
				return refuse("the logging setting " + strconv.Quote(p[0].Value))
			}
		}
		d, _ := scalar(get(l, "driver"))
		opts := map[string]any{}
		op, err := pairs(get(l, "options"), "log options")
		if err != nil {
			return err
		}
		for _, p := range op {
			val, _ := scalar(p[1])
			opts[p[0].Value] = val
		}
		if err := checkLogging(d, opts, !v.prepare); err != nil {
			return err
		}
	}
	if err := healthcheck(get(n, "healthcheck")); err != nil {
		return err
	}
	if err := environment(get(n, "environment")); err != nil {
		return err
	}
	return v.limits(n)
}

// limits requires a memory, CPU and process limit, from the service's own
// settings or deploy.resources.limits, and allows nothing else in deploy.
func (v *validator) limits(n *yaml.Node) error {
	var limits *yaml.Node
	if d := get(n, "deploy"); d != nil {
		dp, err := pairs(d, "deploy")
		if err != nil {
			return err
		}
		for _, p := range dp {
			switch p[0].Value {
			case "replicas":
			case "restart_policy":
				rp, err := pairs(p[1], "a restart policy")
				if err != nil {
					return err
				}
				for _, r := range rp {
					switch r[0].Value {
					case "condition", "delay", "max_attempts", "window":
					default:
						return refuse("the restart policy setting " + strconv.Quote(r[0].Value))
					}
				}
			case "resources":
				rp, err := pairs(p[1], "resources")
				if err != nil {
					return err
				}
				for _, r := range rp {
					switch r[0].Value {
					case "limits":
						limits = r[1]
						lp, err := pairs(r[1], "limits")
						if err != nil {
							return err
						}
						for _, l := range lp {
							switch l[0].Value {
							case "cpus", "memory", "pids":
							default:
								return refuse("the limit " + strconv.Quote(l[0].Value))
							}
						}
					case "reservations":
						lp, err := pairs(r[1], "reservations")
						if err != nil {
							return err
						}
						for _, l := range lp {
							switch l[0].Value {
							case "cpus", "memory":
							case "devices", "generic_resources":
								return refuse("host devices")
							default:
								return refuse("the reservation " + strconv.Quote(l[0].Value))
							}
						}
					default:
						return refuse("the resource setting " + strconv.Quote(r[0].Value))
					}
				}
			default:
				return refuse("the deploy setting " + strconv.Quote(p[0].Value))
			}
		}
	}
	// Each limit is set once, in the service or in deploy.resources.limits,
	// and is a positive number: with both, a "-1" (no limit) in one place
	// could win over the other, depending on how Compose merges them.
	set := func(own string, deploy string) (bool, error) {
		a, b := get(n, own), get(limits, deploy)
		if a != nil && b != nil {
			return false, refuse("a limit set both in the service and in deploy (" + own + ")")
		}
		x := a
		if x == nil {
			x = b
		}
		if x == nil {
			return false, nil
		}
		s, ok := scalar(x)
		if !ok {
			return false, nil
		}
		f, err := strconv.ParseFloat(strings.TrimRight(strings.TrimSpace(s), "bkmgtBKMGTiI"), 64)
		return err == nil && f > 0, nil
	}
	for _, l := range []struct{ own, deploy, what string }{
		{"mem_limit", "memory", "a memory limit"}, {"cpus", "cpus", "a CPU limit"}, {"pids_limit", "pids", "a process limit"},
	} {
		ok, err := set(l.own, l.deploy)
		if err != nil {
			return err
		}
		if !ok {
			return refuse("services without " + l.what)
		}
	}
	for _, x := range []*yaml.Node{get(n, "pids_limit"), get(limits, "pids")} {
		if s, ok := scalar(x); ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil || f > MaxPids {
				return refuse("a process limit above " + strconv.Itoa(MaxPids))
			}
		}
	}
	for _, k := range []string{"cpu_quota", "cpu_period", "mem_reservation", "cpu_shares"} {
		if s, ok := scalar(get(n, k)); ok && strings.HasPrefix(strings.TrimSpace(s), "-") {
			return refuse("negative resource settings")
		}
	}
	return nil
}

func healthcheck(n *yaml.Node) error {
	ps, err := pairs(n, "a health check")
	if err != nil {
		return err
	}
	for _, p := range ps {
		switch p[0].Value {
		case "interval", "start_interval":
			// Each check runs through the node's shared Docker daemon.
			s, _ := scalar(p[1])
			d, err := time.ParseDuration(strings.TrimSpace(s))
			if err != nil || d < time.Duration(MinHealthInterval) {
				return refuse("health checks more often than once a second (write the interval as 30s or 1m)")
			}
		case "test", "timeout", "retries", "start_period", "disable":
		default:
			return refuse("the health check setting " + strconv.Quote(p[0].Value))
		}
	}
	return nil
}

// environment refuses a variable without a value: Compose fills it from
// the environment it runs in, which is the agent's, not the tenant's.
func environment(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		list, err := texts(n)
		if err != nil {
			return err
		}
		for _, e := range list {
			if !strings.Contains(e, "=") {
				return refuse("environment variables without a value (write NAME=value)")
			}
		}
		return nil
	}
	ps, err := pairs(n, "environment")
	if err != nil {
		return err
	}
	for _, p := range ps {
		if _, ok := scalar(p[1]); !ok {
			return refuse("environment variables without a value (write NAME: value)")
		}
	}
	return nil
}

func dependsOn(n *yaml.Node, services map[string]bool) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		names, err := texts(n)
		if err != nil {
			return err
		}
		for _, s := range names {
			if !services[s] {
				return refuse("depending on services outside the file")
			}
		}
		return nil
	}
	ps, err := pairs(n, "depends_on")
	if err != nil {
		return err
	}
	for _, p := range ps {
		if !services[p[0].Value] {
			return refuse("depending on services outside the file")
		}
		cp, err := pairs(p[1], "a dependency")
		if err != nil {
			return err
		}
		for _, c := range cp {
			switch c[0].Value {
			case "condition", "restart", "required":
			default:
				return refuse("the dependency setting " + strconv.Quote(c[0].Value))
			}
		}
	}
	return nil
}

func (v *validator) serviceNetworks(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		names, err := texts(n)
		if err != nil {
			return err
		}
		for _, s := range names {
			if !v.networks[s] {
				return refuse("networks outside the project")
			}
		}
		return nil
	}
	ps, err := pairs(n, "networks")
	if err != nil {
		return err
	}
	for _, p := range ps {
		if !v.networks[p[0].Value] {
			return refuse("networks outside the project")
		}
		cp, err := pairs(p[1], "a network")
		if err != nil {
			return err
		}
		for _, c := range cp {
			switch c[0].Value {
			case "aliases", "ipv4_address", "ipv6_address", "priority":
			default:
				return refuse("the network setting " + strconv.Quote(c[0].Value))
			}
		}
	}
	return nil
}

// serviceVolumes allows the project's named volumes, anonymous volumes and
// tmpfs; never a host path.
func (v *validator) serviceVolumes(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return refuse("volumes that are not a list")
	}
	for _, e := range n.Content {
		if s, ok := scalar(e); ok {
			parts := strings.Split(s, ":")
			switch {
			case len(parts) == 1:
				// An anonymous volume at a path in the container.
				if !strings.HasPrefix(s, "/") {
					return refuse("host paths")
				}
			case len(parts) <= 3:
				if !v.volumes[parts[0]] {
					return refuse("host paths and volumes outside the project")
				}
				if len(parts) == 3 {
					for _, o := range strings.Split(parts[2], ",") {
						if o != "ro" && o != "rw" && o != "nocopy" {
							return refuse("this mount option")
						}
					}
				}
			default:
				return refuse("host paths")
			}
			continue
		}
		ps, err := pairs(e, "a volume")
		if err != nil {
			return err
		}
		for _, p := range ps {
			switch p[0].Value {
			case "type", "source", "target", "read_only", "consistency":
			case "volume":
				vp, err := pairs(p[1], "volume options")
				if err != nil {
					return err
				}
				// Not subpath, which the Engine form refuses too
				// (VolumeOptions.Subpath): one policy for both.
				for _, o := range vp {
					if o[0].Value != "nocopy" {
						return refuse("the volume option " + strconv.Quote(o[0].Value))
					}
				}
			case "tmpfs":
				tp, err := pairs(p[1], "tmpfs options")
				if err != nil {
					return err
				}
				for _, o := range tp {
					if o[0].Value != "size" && o[0].Value != "mode" {
						return refuse("the tmpfs option " + strconv.Quote(o[0].Value))
					}
				}
			default:
				return refuse("the mount setting " + strconv.Quote(p[0].Value))
			}
		}
		t, _ := scalar(get(e, "type"))
		src, hasSrc := scalar(get(e, "source"))
		switch t {
		case "volume":
			if hasSrc && !v.volumes[src] {
				return refuse("host paths and volumes outside the project")
			}
		case "tmpfs":
			if hasSrc {
				return refuse("tmpfs mounts with a source")
			}
		default:
			return refuse("host paths")
		}
	}
	return nil
}

// servicePorts reads published ports: short or long syntax, on every
// address, at 1024 or above. It returns how many ports it publishes.
func (v *validator) servicePorts(n *yaml.Node) (int, error) {
	if n == nil {
		return 0, nil
	}
	if n.Kind != yaml.SequenceNode {
		return 0, refuse("ports that are not a list")
	}
	count := 0
	for _, e := range n.Content {
		if s, ok := scalar(e); ok {
			spec, proto, _ := strings.Cut(s, "/")
			ip := ""
			if strings.HasPrefix(spec, "[") {
				end := strings.Index(spec, "]:")
				if end < 0 {
					return 0, refuse("this port")
				}
				ip, spec = spec[1:end], spec[end+2:]
				if strings.Count(spec, ":") != 1 {
					return 0, refuse("this port")
				}
			}
			parts := strings.Split(spec, ":")
			host := ""
			switch len(parts) {
			case 1:
			case 2:
				host = parts[0]
			case 3:
				if ip != "" {
					return 0, refuse("this port")
				}
				ip, host = parts[0], parts[1]
			default:
				return 0, refuse("this port")
			}
			if !anyHost(ip) {
				return 0, refuse("publishing on one of the server's addresses")
			}
			ports, err := parsePorts(host, proto)
			if err != nil {
				return 0, err
			}
			v.ports = append(v.ports, ports...)
			count += len(ports)
			if host == "" {
				// A port Docker chooses, one for each container port.
				count += rangeSize(parts[len(parts)-1])
			}
			continue
		}
		ps, err := pairs(e, "a port")
		if err != nil {
			return 0, err
		}
		for _, p := range ps {
			switch p[0].Value {
			case "target", "published", "host_ip", "protocol", "mode", "name", "app_protocol":
			default:
				return 0, refuse("the port setting " + strconv.Quote(p[0].Value))
			}
		}
		ip, _ := scalar(get(e, "host_ip"))
		if !anyHost(ip) {
			return 0, refuse("publishing on one of the server's addresses")
		}
		published, _ := scalar(get(e, "published"))
		proto, _ := scalar(get(e, "protocol"))
		ports, err := parsePorts(published, proto)
		if err != nil {
			return 0, err
		}
		v.ports = append(v.ports, ports...)
		count += len(ports)
		if strings.TrimSpace(published) == "" {
			target, _ := scalar(get(e, "target"))
			count += rangeSize(target)
		}
	}
	return count, nil
}

// label adds the tenant's label to every service, network and volume of
// a validated file.
func (v *validator) label(root *yaml.Node) {
	value := strconv.FormatInt(v.tenant, 10)
	add := func(owner *yaml.Node) {
		labels := get(owner, "labels")
		if labels == nil {
			labels = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			owner.Content = append(owner.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "labels"}, labels)
		}
		if labels.Kind == yaml.SequenceNode {
			m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for _, c := range labels.Content {
				k, val, _ := strings.Cut(c.Value, "=")
				m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: val})
			}
			*labels = *m
		}
		labels.Kind, labels.Tag = yaml.MappingNode, "!!map"
		labels.Content = append(labels.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: Label}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Style: yaml.DoubleQuotedStyle})
	}
	for _, group := range []string{"services", "networks", "volumes"} {
		g := get(root, group)
		if g == nil || g.Kind != yaml.MappingNode {
			continue
		}
		for i := 1; i < len(g.Content); i += 2 {
			item := g.Content[i]
			if item.Kind != yaml.MappingNode {
				*item = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			}
			add(item)
			if group == "services" && get(item, "logging") == nil {
				str := func(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
				opts := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str("max-size"), str(DefaultLogSize), str("max-file"), str(DefaultLogFiles)}}
				logging := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str("driver"), str("json-file"), str("options"), opts}}
				item.Content = append(item.Content, str("logging"), logging)
			}
			if group == "services" {
				// NET_RAW is dropped from every tenant service (defaultCaps).
				drops, _ := texts(get(item, "cap_drop"))
				if !dropsRaw(drops) {
					seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
					for _, d := range append(drops, "NET_RAW") {
						seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: d})
					}
					if n := get(item, "cap_drop"); n != nil {
						*n = *seq
					} else {
						item.Content = append(item.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "cap_drop"}, seq)
					}
				}
			}
			if group == "services" && get(item, "pull_policy") == nil {
				item.Content = append(item.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "pull_policy"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "never"})
			}
		}
	}
}
