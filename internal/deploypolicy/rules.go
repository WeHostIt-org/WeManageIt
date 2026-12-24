// Package deploypolicy checks what a deployment would run against rules an
// operator chose: Compose files and container settings go in, violations
// come out. It is one engine for every path. Core's Compliance module runs
// it when a stack or container is deployed, on what already runs, and on a
// tenant's work after the tenant workload policy (internal/tenancy/workload),
// which stays as strict as it is whatever the rules here say. The command
// line runs it on a file without a Core.
//
// The package depends on nothing but YAML, and never does anything but
// read.
package deploypolicy

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Modes of a rule, from nothing to refusing the change.
const (
	Off     = "off"
	Warn    = "warn"
	Approve = "approve"
	Block   = "block"
)

// Modes in order of strictness.
var Modes = []string{Off, Warn, Approve, Block}

// Stricter reports whether mode a holds a change back more than b.
func Stricter(a, b string) bool { return slices.Index(Modes, a) > slices.Index(Modes, b) }

// Rule is one rule of a policy set and what happens when it is broken.
type Rule struct {
	Rule string `json:"rule" yaml:"rule"`
	Mode string `json:"mode" yaml:"mode"`
	// Values are the rule's list: allowed registries, required labels,
	// forbidden mounts and so on (RuleInfo.Values says which).
	Values []string `json:"values,omitempty" yaml:"values,omitempty"`
	// Max is the rule's number (RuleInfo.Max).
	Max int `json:"max,omitempty" yaml:"max,omitempty"`
}

// Set is a named list of rules, as YAML files and packs hold it.
type Set struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Rules       []Rule `json:"rules" yaml:"rules"`
}

// RuleInfo describes a rule for forms and documentation.
type RuleInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Fix         string `json:"fix"`
	Severity    string `json:"severity"`
	// Values names the list the rule takes, or is empty; Defaults fill it.
	Values   string   `json:"values,omitempty"`
	Defaults []string `json:"defaults,omitempty"`
	// Required lists cannot be empty.
	Required bool `json:"required,omitempty"`
	// Max names the number the rule takes, or is empty.
	Max        string `json:"max,omitempty"`
	DefaultMax int    `json:"defaultMax,omitempty"`
	// Running rules can be answered for a container that already runs.
	Running bool `json:"running"`
}

// Rules is every rule there is, in the order forms show them.
var Rules = []RuleInfo{
	{ID: "privileged", Name: "No Privileged Containers", Severity: "critical", Running: true,
		Description: "A privileged container can do anything the server can.",
		Fix:         "Remove privileged: true, and add only the capabilities the service needs with cap_add."},
	{ID: "host-network", Name: "No Host Network", Severity: "high", Running: true,
		Description: "On the host's network a container reaches everything the server does, and listens on its addresses.",
		Fix:         "Remove network_mode: host and publish the ports the service needs."},
	{ID: "host-namespaces", Name: "No Host Namespaces", Severity: "high", Running: true,
		Description: "Sharing the host's process, IPC, UTS or user namespace lets a container see or act on what runs beside it.",
		Fix:         "Remove pid, ipc, uts and userns_mode settings of host."},
	{ID: "image-tag", Name: "Pinned Image Tags", Severity: "medium", Running: true,
		Description: "An image without a tag, or with one that moves, can change between two deployments.",
		Values:      "Tags that count as moving", Defaults: []string{"latest"}, Required: true,
		Fix: "Name a version (image: example/app:1.4.2) or a digest."},
	{ID: "image-digest", Name: "Images by Digest", Severity: "low", Running: true,
		Description: "Only a digest names exactly one image.",
		Fix:         "Add the digest: image: example/app:1.4.2@sha256:…"},
	{ID: "registries", Name: "Allowed Registries", Severity: "high", Running: true,
		Description: "Images come only from these registries, or from a path in one (registry.example.com/team).",
		Values:      "Allowed registries", Required: true,
		Fix: "Use an image from an allowed registry, or copy it into one."},
	{ID: "memory-limit", Name: "Memory Limit", Severity: "medium", Running: true,
		Description: "Without a memory limit one container can take the whole server's memory.",
		Fix:         "Set mem_limit, or deploy.resources.limits.memory."},
	{ID: "cpu-limit", Name: "CPU Limit", Severity: "low", Running: true,
		Description: "Without a CPU limit one container can take every core.",
		Fix:         "Set cpus, or deploy.resources.limits.cpus."},
	{ID: "health-check", Name: "Health Check", Severity: "low", Running: true,
		Description: "A health check tells a service that runs from one that works. For a deployment it must be in the file: what an image brings is not known yet.",
		Fix:         "Add a healthcheck with a test."},
	{ID: "labels", Name: "Required Labels", Severity: "low", Running: true,
		Description: "Labels say whose a service is and how much it matters.",
		Values:      "Labels every service needs", Defaults: []string{"owner", "tier"}, Required: true,
		Fix: "Add the missing labels to the service."},
	{ID: "mounts", Name: "Forbidden Mounts", Severity: "critical", Running: true,
		Description: "A container with the Docker socket controls the server. A folder that holds a forbidden path, or one inside it, counts too.",
		Values:      "Forbidden host paths", Defaults: []string{"/var/run/docker.sock", "/run/containerd/containerd.sock", "/", "/etc", "/proc", "/sys", "/boot"}, Required: true,
		Fix: "Remove the mount, or mount only the folder the service needs."},
	{ID: "devices", Name: "No Host Devices", Severity: "high", Running: true,
		Description: "A host device, such as a disk, bypasses the container's file system.",
		Fix:         "Remove devices, device_cgroup_rules and gpus."},
	{ID: "capabilities", Name: "Forbidden Capabilities", Severity: "high", Running: true,
		Description: "Some capabilities are close to being root on the server. Adding ALL always counts.",
		Values:      "Forbidden capabilities", Defaults: []string{"SYS_ADMIN", "SYS_MODULE", "SYS_PTRACE", "SYS_RAWIO", "NET_ADMIN", "DAC_READ_SEARCH", "BPF"}, Required: true,
		Fix: "Remove the capability from cap_add."},
	{ID: "restart-policy", Name: "Restart Policy", Severity: "low", Running: true,
		Description: "Which restart policies a service may have. Without one a service stays down after the server restarts.",
		Values:      "Allowed restart policies", Defaults: []string{"always", "unless-stopped", "on-failure"}, Required: true,
		Fix: "Set restart: unless-stopped."},
	{ID: "published-ports", Name: "Published Ports", Severity: "medium", Running: true,
		Description: "The most ports one service may publish on the server.",
		Max:         "Most ports per service", DefaultMax: 5,
		Fix: "Publish fewer ports, and reach the rest over a network."},
	{ID: "networks", Name: "Allowed Networks", Severity: "medium", Running: true,
		Description: "Which networks outside its own project a service may join. A project's own networks are always allowed.",
		Values:      "Allowed shared networks",
		Fix:         "Use a network of the project's own, or one on the list."},
	{ID: "checkable", Name: "Files That Can Be Checked", Severity: "medium",
		Description: "Compose files that take part of their settings from elsewhere (include, extends from another file, files kept on the server, a deploy command of the stack's own) cannot be checked in full.",
		Fix:         "Put the settings in the stack's own files."},
}

// Info finds a rule.
func Info(id string) (RuleInfo, bool) {
	for _, r := range Rules {
		if r.ID == id {
			return r, true
		}
	}
	return RuleInfo{}, false
}

var (
	labelKey    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
	registryRef = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9._-]+)*$`)
	capName     = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	plainName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// MaxRules and MaxValues bound a set.
const (
	MaxRules  = 32
	MaxValues = 100
)

// Normalize checks a set and puts its values in their usual form. A rule is
// named once.
func (s *Set) Normalize() error {
	s.Name, s.Description = strings.TrimSpace(s.Name), strings.TrimSpace(s.Description)
	if len(s.Name) > 100 || len(s.Description) > 2000 {
		return errors.New("Use a name of up to 100 characters and a description of up to 2000")
	}
	if len(s.Rules) == 0 || len(s.Rules) > MaxRules {
		return errors.New("Choose at least one rule")
	}
	seen := map[string]bool{}
	for i := range s.Rules {
		r := &s.Rules[i]
		info, ok := Info(r.Rule)
		if !ok {
			return fmt.Errorf("Unknown rule %q", clip(r.Rule))
		}
		if seen[r.Rule] {
			return fmt.Errorf("%s is there twice", info.Name)
		}
		seen[r.Rule] = true
		if !slices.Contains(Modes, r.Mode) {
			return fmt.Errorf("%s: the mode is off, warn, approve or block", info.Name)
		}
		if err := r.normalize(info); err != nil {
			return fmt.Errorf("%s: %w", info.Name, err)
		}
	}
	return nil
}

func (r *Rule) normalize(info RuleInfo) error {
	if info.Max == "" && r.Max != 0 {
		return errors.New("this rule takes no number")
	}
	if info.Max != "" && (r.Max < 0 || r.Max > 65535) {
		return errors.New("use a number from 0 to 65535")
	}
	if info.Values == "" {
		if len(r.Values) > 0 {
			return errors.New("this rule takes no list")
		}
		r.Values = nil
		return nil
	}
	if len(r.Values) > MaxValues {
		return fmt.Errorf("use at most %d entries", MaxValues)
	}
	out := []string{}
	for _, v := range r.Values {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		var ok bool
		switch r.Rule {
		case "registries":
			v = strings.TrimSuffix(strings.ToLower(v), "/")
			ok = registryRef.MatchString(v)
		case "labels":
			ok = labelKey.MatchString(v)
		case "capabilities":
			v = capability(v)
			ok = capName.MatchString(v)
		case "mounts":
			ok = strings.HasPrefix(v, "/") && len(v) <= 1024 && !strings.ContainsAny(v, "\x00\r\n")
			v = hostPath(v)
		case "restart-policy":
			v = strings.ToLower(v)
			ok = slices.Contains([]string{"no", "always", "unless-stopped", "on-failure"}, v)
		default:
			ok = plainName.MatchString(v)
		}
		if !ok {
			return fmt.Errorf("%q cannot be used here", clip(v))
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 && info.Required {
		return errors.New("add at least one entry")
	}
	r.Values = out
	return nil
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// ParseSet reads a policy file. Keys it does not know are refused, so that
// a misspelt rule is not silently left out.
func ParseSet(b []byte) (Set, error) {
	var s Set
	if len(b) > 256<<10 {
		return s, errors.New("A policy file is at most 256 KiB")
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("The policy file cannot be read: %w", err)
	}
	return s, s.Normalize()
}

// YAML is a set as a policy file.
func (s Set) YAML() ([]byte, error) { return yaml.Marshal(s) }

func withDefaults(id, mode string) Rule {
	info, _ := Info(id)
	return Rule{Rule: id, Mode: mode, Values: slices.Clone(info.Defaults), Max: info.DefaultMax}
}

// Pack is a ready-made set to start from.
type Pack struct {
	ID string `json:"id"`
	Set
}

// Packs are the ready-made sets. Every rule starts as a warning, so using
// one never stops a deployment until its operator says so.
func Packs() []Pack {
	pack := func(id, name, description string, rules ...string) Pack {
		p := Pack{ID: id, Set: Set{Name: name, Description: description, Rules: []Rule{}}}
		for _, r := range rules {
			p.Rules = append(p.Rules, withDefaults(r, Warn))
		}
		return p
	}
	games := pack("game-servers", "Game Servers", "For servers that run games for others: strict on what reaches the host, relaxed about ports, with limits so one game cannot starve the rest.",
		"privileged", "host-namespaces", "mounts", "devices", "capabilities", "memory-limit", "cpu-limit", "restart-policy", "published-ports")
	for i := range games.Rules {
		if games.Rules[i].Rule == "published-ports" {
			games.Rules[i].Max = 20
		}
	}
	return []Pack{
		pack("baseline", "Baseline Hardening", "What almost no service needs: full control of the server, its namespaces, its sockets and its devices.",
			"privileged", "host-network", "host-namespaces", "mounts", "devices", "capabilities"),
		pack("production", "Production", "The baseline, plus what keeps a service predictable: pinned images, limits, a health check, a restart policy and an owner.",
			"privileged", "host-network", "host-namespaces", "mounts", "devices", "capabilities", "image-tag", "memory-limit", "cpu-limit", "health-check", "restart-policy", "labels", "checkable"),
		games,
	}
}
