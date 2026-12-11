package workload

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Footprint is what a tenant's containers reserve on a server: how many
// there are, and the sum of their memory and CPU limits. Every tenant
// container must set both (the policy refuses one that does not), so the
// limits are what the caps of a tenant's plan count (docs/TENANCY.md,
// "Caps on a tenant's containers").
type Footprint struct {
	Containers int64 `json:"containers"`
	// Memory is in bytes.
	Memory int64 `json:"memory"`
	// MilliCPUs is in thousandths of a CPU.
	MilliCPUs int64 `json:"milliCpus"`
}

// Add is f and g together.
func (f Footprint) Add(g Footprint) Footprint {
	return Footprint{Containers: f.Containers + g.Containers, Memory: f.Memory + g.Memory, MilliCPUs: f.MilliCPUs + g.MilliCPUs}
}

// hostLimits reads a container's memory and CPU limits from its
// HostConfig, as a create body or an inspection carries it.
func hostLimits(h map[string]any) Footprint {
	f := Footprint{Containers: 1, Memory: int64(num(h["Memory"]))}
	if n := num(h["NanoCpus"]); n > 0 {
		f.MilliCPUs = int64(math.Ceil(n / 1e6))
	} else if q, p := num(h["CpuQuota"]), num(h["CpuPeriod"]); q > 0 && p > 0 {
		f.MilliCPUs = int64(math.Ceil(q * 1000 / p))
	}
	return f
}

// ContainerFootprint is what a container create body reserves.
func ContainerFootprint(body []byte) (Footprint, error) {
	var c struct {
		HostConfig map[string]any
	}
	if json.Unmarshal(body, &c) != nil || c.HostConfig == nil {
		return Footprint{}, refuse("an unreadable container configuration")
	}
	return hostLimits(c.HostConfig), nil
}

// InspectFootprint is what an existing container reserves, from Docker's
// inspection of it (GET /containers/{id}/json). A container that sets no
// limit (one the platform made) counts as one container with nothing
// reserved.
func InspectFootprint(body []byte) Footprint {
	var c struct {
		HostConfig map[string]any
	}
	if json.Unmarshal(body, &c) != nil || c.HostConfig == nil {
		return Footprint{Containers: 1}
	}
	return hostLimits(c.HostConfig)
}

// ComposeFootprint is what a tenant's Compose file reserves once deployed:
// for every service, its replicas (scale, or deploy.replicas; one when
// neither is set) times its memory and CPU limits. The file must pass the
// policy first; a limit written in a form this cannot read is refused.
func ComposeFootprint(definition string) (Footprint, error) {
	doc, err := parseCompose(definition)
	if err != nil {
		return Footprint{}, err
	}
	svcs, err := pairs(get(doc, "services"), "services")
	if err != nil {
		return Footprint{}, err
	}
	var out Footprint
	for _, s := range svcs {
		n := s[1]
		deploy := get(n, "deploy")
		limits := get(get(deploy, "resources"), "limits")
		count := int64(1)
		for _, c := range []*yaml.Node{get(n, "scale"), get(deploy, "replicas")} {
			if v, ok := scalar(c); ok {
				i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				if err != nil || i < 0 || i > 1000 {
					return Footprint{}, refuse("a number of replicas that is not a whole number up to 1000")
				}
				count = i
			}
		}
		memory := get(n, "mem_limit")
		if memory == nil {
			memory = get(limits, "memory")
		}
		cpus := get(n, "cpus")
		if cpus == nil {
			cpus = get(limits, "cpus")
		}
		ms, _ := scalar(memory)
		cs, _ := scalar(cpus)
		mem, err := ParseMemory(ms)
		if err != nil {
			return Footprint{}, err
		}
		cpu, err := ParseCPUs(cs)
		if err != nil {
			return Footprint{}, err
		}
		out = out.Add(Footprint{Containers: count, Memory: mem * count, MilliCPUs: cpu * count})
	}
	return out, nil
}

// ComposeNetworks lists the networks a Compose file's services use, which
// are the ones Compose creates for it: those a service names, and
// "default" for each service that names none (unless its network mode is
// none). nil when it cannot be read.
func ComposeNetworks(definition string) []string {
	doc, err := parseCompose(definition)
	if err != nil {
		return nil
	}
	svcs, _ := pairs(get(doc, "services"), "services")
	seen := map[string]bool{}
	out := []string{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, s := range svcs {
		n := s[1]
		if mode, _ := scalar(get(n, "network_mode")); mode == "none" {
			continue
		}
		var names []string
		if nets := get(n, "networks"); nets != nil && nets.Kind == yaml.SequenceNode {
			names, _ = texts(nets)
		} else if nets != nil {
			ps, _ := pairs(nets, "networks")
			for _, p := range ps {
				names = append(names, p[0].Value)
			}
		}
		if len(names) == 0 {
			names = []string{"default"}
		}
		for _, name := range names {
			add(name)
		}
	}
	return out
}

// ComposeServices lists the services a Compose file declares, in its
// order; nil when it cannot be read.
func ComposeServices(definition string) []string {
	doc, err := parseCompose(definition)
	if err != nil {
		return nil
	}
	svcs, err := pairs(get(doc, "services"), "services")
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(svcs))
	for _, s := range svcs {
		out = append(out, s[0].Value)
	}
	return out
}

// memoryUnits are the suffixes Compose reads in a memory limit (binary
// multiples, case ignored, with or without "b").
var memoryUnits = map[string]float64{
	"": 1, "b": 1, "k": 1 << 10, "kb": 1 << 10, "ki": 1 << 10, "kib": 1 << 10, "m": 1 << 20, "mb": 1 << 20, "mi": 1 << 20, "mib": 1 << 20,
	"g": 1 << 30, "gb": 1 << 30, "gi": 1 << 30, "gib": 1 << 30, "t": 1 << 40, "tb": 1 << 40, "ti": 1 << 40, "tib": 1 << 40,
}

// ParseMemory reads a Compose memory limit ("512m", "1g", "1073741824")
// into bytes.
func ParseMemory(s string) (int64, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	number, unit := s, ""
	if i >= 0 {
		number, unit = s[:i], strings.TrimSpace(s[i:])
	}
	f, err := strconv.ParseFloat(number, 64)
	m, ok := memoryUnits[unit]
	if err != nil || !ok || f <= 0 || f*m > 1<<50 {
		return 0, refuse("a memory limit WeManageIt cannot read (write it as 512m or 1g)")
	}
	return int64(math.Ceil(f * m)), nil
}

// ParseCPUs reads a Compose CPU limit ("0.5", "2") into thousandths.
func ParseCPUs(s string) (int64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || f <= 0 || f > 4096 {
		return 0, refuse("a CPU limit WeManageIt cannot read (write it as 0.5 or 2)")
	}
	return int64(math.Ceil(f * 1000)), nil
}
