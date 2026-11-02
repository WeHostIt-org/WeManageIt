package environments

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
)

// Security restricts what may run on a Docker environment. Restrictions
// apply to everyone, administrators included, and to every path that creates
// containers: the container editor, Compose stacks, Git deployments,
// Resource Syncs, Procedures, moves and webhooks. Changing them is an
// audited administrator action.
type Security struct {
	// DenyBindMounts refuses host paths mounted into containers; named
	// volumes are still allowed.
	DenyBindMounts bool `json:"denyBindMounts"`
	// DenyPrivileged refuses privileged containers.
	DenyPrivileged bool `json:"denyPrivileged"`
	// DenyHostNamespaces refuses the host's network, PID, IPC, UTS and user
	// namespaces.
	DenyHostNamespaces bool `json:"denyHostNamespaces"`
	// DenyDevices refuses host devices, device cgroup rules and GPUs.
	DenyDevices bool `json:"denyDevices"`
	// DenyCapabilities refuses added kernel capabilities, security options
	// (such as an unconfined seccomp or AppArmor profile) and sysctls.
	DenyCapabilities bool `json:"denyCapabilities"`
	// DenyTerminals refuses container and server terminals and commands.
	DenyTerminals bool `json:"denyTerminals"`
	// DenyHostShells refuses Server terminals the agent opens itself (an
	// anonymous shell as the agent's user); terminals through Teleport stay
	// allowed, so a Server can be "Teleport only".
	DenyHostShells bool `json:"denyHostShells"`
	// DenyTeleport refuses Server terminals through Teleport.
	DenyTeleport bool `json:"denyTeleport"`
}

// Restricted is returned when a restriction refuses an operation.
type Restricted struct{ Environment, What string }

func (e *Restricted) Error() string {
	return e.Environment + " does not allow " + e.What + " (Environments → Security restrictions)"
}

// Any reports whether any restriction is on.
func (s Security) Any() bool { return s != Security{} }

func (s Security) refuse(env string, found map[string]bool) error {
	if len(found) == 0 {
		return nil
	}
	names := []string{}
	for k := range found {
		names = append(names, k)
	}
	sort.Strings(names)
	if env == "" {
		env = "This environment"
	}
	return &Restricted{Environment: env, What: strings.Join(names, ", ")}
}

const (
	whatBind       = "bind mounts"
	whatPrivileged = "privileged containers"
	whatNamespaces = "host namespaces"
	whatDevices    = "host devices"
	whatCaps       = "added capabilities, security options or sysctls"
	// With bind mounts denied, Compose may not read host files by other
	// means either.
	whatHostFiles = "host files (env_file, file secrets and configs, include, extends)"
	whatBuild     = "local build contexts"
)

// CheckContainer checks a Docker container create body.
func (s Security) CheckContainer(env string, config any) error {
	if !s.Any() {
		return nil
	}
	var c struct {
		HostConfig struct {
			Binds                                              []string
			Mounts                                             []struct{ Type string }
			Privileged                                         bool
			NetworkMode, PidMode, IpcMode, UTSMode, UsernsMode string
			Devices                                            []any
			DeviceCgroupRules                                  []string
			DeviceRequests                                     []any
			CapAdd                                             []string
			SecurityOpt                                        []string
			Sysctls                                            map[string]string
		}
	}
	b, err := json.Marshal(config)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return errors.New("Unreadable container configuration")
	}
	h, found := c.HostConfig, map[string]bool{}
	if s.DenyBindMounts {
		for _, b := range h.Binds {
			if src, _, _ := strings.Cut(b, ":"); strings.HasPrefix(src, "/") || strings.HasPrefix(src, `\`) || (len(src) > 1 && src[1] == ':') {
				found[whatBind] = true
			}
		}
		for _, m := range h.Mounts {
			if m.Type == "bind" {
				found[whatBind] = true
			}
		}
	}
	if s.DenyPrivileged && h.Privileged {
		found[whatPrivileged] = true
	}
	if s.DenyHostNamespaces {
		for _, mode := range []string{h.NetworkMode, h.PidMode, h.IpcMode, h.UTSMode, h.UsernsMode} {
			if mode == "host" {
				found[whatNamespaces] = true
			}
		}
	}
	if s.DenyDevices && len(h.Devices)+len(h.DeviceCgroupRules)+len(h.DeviceRequests) > 0 {
		found[whatDevices] = true
	}
	if s.DenyCapabilities && len(h.CapAdd)+len(h.SecurityOpt)+len(h.Sysctls) > 0 {
		found[whatCaps] = true
	}
	return s.refuse(env, found)
}

var variable = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?+])((?:[^{}]|\{[^{}]*\})*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// interpolate expands Compose variables from values the way Compose does
// for the forms that matter here; unknown variables are empty.
func interpolate(s string, values map[string]string) string {
	return variable.ReplaceAllStringFunc(s, func(m string) string {
		if m == "$$" {
			return "$"
		}
		g := variable.FindStringSubmatch(m)
		name, op, arg := g[1], g[2], g[3]
		if name == "" {
			return values[g[4]]
		}
		v, set := values[name]
		switch op {
		case ":-":
			if v == "" {
				return interpolate(arg, values)
			}
		case "-":
			if !set {
				return interpolate(arg, values)
			}
		case ":+":
			if v != "" {
				return interpolate(arg, values)
			}
			return ""
		case "+":
			if set {
				return interpolate(arg, values)
			}
			return ""
		}
		return v
	})
}

func expand(v any, values map[string]string) any {
	switch t := v.(type) {
	case string:
		return interpolate(t, values)
	case map[string]any:
		for k, x := range t {
			t[k] = expand(x, values)
		}
	case []any:
		for i, x := range t {
			t[i] = expand(x, values)
		}
	}
	return v
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true")
	}
	return false
}

func nonEmpty(v any) bool {
	switch t := v.(type) {
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	case string:
		return t != ""
	}
	return v != nil
}

// CheckCompose checks Compose files (the definition and any overrides) with
// their variables. Every file is checked on its own, so an override cannot
// hide a restricted setting in another file.
func (s Security) CheckCompose(env string, files []string, values map[string]string) error {
	if !s.Any() {
		return nil
	}
	found := map[string]bool{}
	for _, file := range files {
		var doc struct {
			Services map[string]map[string]any `yaml:"services"`
			Secrets  map[string]any            `yaml:"secrets"`
			Configs  map[string]any            `yaml:"configs"`
			Volumes  map[string]any            `yaml:"volumes"`
			Include  any                       `yaml:"include"`
		}
		if err := yaml.Unmarshal([]byte(file), &doc); err != nil {
			return fmt.Errorf("Compose file could not be read to check restrictions: %w", err)
		}
		if s.DenyBindMounts {
			composeHostFiles(doc.Secrets, doc.Configs, doc.Volumes, doc.Include, values, found)
		}
		for _, svc := range doc.Services {
			svc = expand(svc, values).(map[string]any)
			if s.DenyPrivileged && truthy(svc["privileged"]) {
				found[whatPrivileged] = true
			}
			if s.DenyHostNamespaces {
				for _, key := range []string{"network_mode", "pid", "ipc", "uts", "userns_mode"} {
					if v, _ := svc[key].(string); v == "host" {
						found[whatNamespaces] = true
					}
				}
			}
			if s.DenyDevices {
				if nonEmpty(svc["devices"]) || nonEmpty(svc["device_cgroup_rules"]) || nonEmpty(svc["gpus"]) {
					found[whatDevices] = true
				}
				if d, _ := svc["deploy"].(map[string]any); d != nil {
					if r, _ := d["resources"].(map[string]any); r != nil {
						if res, _ := r["reservations"].(map[string]any); res != nil && nonEmpty(res["devices"]) {
							found[whatDevices] = true
						}
					}
				}
			}
			if s.DenyCapabilities && (nonEmpty(svc["cap_add"]) || nonEmpty(svc["security_opt"]) || nonEmpty(svc["sysctls"])) {
				found[whatCaps] = true
			}
			if s.DenyBindMounts {
				volumes, _ := svc["volumes"].([]any)
				for _, v := range volumes {
					switch t := v.(type) {
					case string:
						if src, _, ok := strings.Cut(t, ":"); ok && hostPath(src) {
							found[whatBind] = true
						}
					case map[string]any:
						if kind, _ := t["type"].(string); kind == "bind" {
							found[whatBind] = true
						}
					}
				}
				serviceHostFiles(svc, found)
			}
		}
	}
	return s.refuse(env, found)
}

// serviceHostFiles finds a service reading files from the file system
// Compose runs on other than through volumes: env_file, extends from another
// file, or a local build context. Remote build contexts (Git and HTTP URLs)
// are allowed.
func serviceHostFiles(svc map[string]any, found map[string]bool) {
	if paths(svc["env_file"], "path") != nil {
		found[whatHostFiles] = true
	}
	if e, _ := svc["extends"].(map[string]any); e != nil && nonEmpty(e["file"]) {
		found[whatHostFiles] = true
	}
	switch b := svc["build"].(type) {
	case string:
		if localContext(b) {
			found[whatBuild] = true
		}
	case map[string]any:
		// A build without a context builds the Compose file's directory.
		c, _ := b["context"].(string)
		if c == "" || localContext(c) {
			found[whatBuild] = true
		}
	}
}

// composeHostFiles finds a Compose file's top level reading host files:
// secrets or configs from a file, included files, or named volumes whose
// driver options bind a host path.
func composeHostFiles(secrets, configs, volumes map[string]any, include any, values map[string]string, found map[string]bool) {
	for _, group := range []map[string]any{secrets, configs} {
		for _, v := range group {
			if m, _ := expand(v, values).(map[string]any); m != nil && m["file"] != nil {
				found[whatHostFiles] = true
			}
		}
	}
	if include != nil && paths(expand(include, values), "path") != nil {
		found[whatHostFiles] = true
	}
	for _, v := range volumes {
		m, _ := expand(v, values).(map[string]any)
		opts, _ := m["driver_opts"].(map[string]any)
		if opts == nil {
			continue
		}
		o, _ := opts["o"].(string)
		for _, part := range strings.Split(o, ",") {
			if p := strings.TrimSpace(part); p == "bind" || p == "rbind" {
				found[whatBind] = true
			}
		}
		if t, _ := opts["type"].(string); strings.TrimSpace(t) == "none" && nonEmpty(opts["device"]) {
			found[whatBind] = true
		}
	}
}

// paths returns the paths of a string, a list of strings or a list of
// {key: path} entries; nil when there are none.
func paths(v any, key string) []string {
	var out []string
	switch t := v.(type) {
	case string:
		if t != "" {
			out = append(out, t)
		}
	case []any:
		for _, x := range t {
			out = append(out, paths(x, key)...)
		}
	case map[string]any:
		switch p := t[key].(type) {
		case string:
			if p != "" {
				out = append(out, p)
			}
		case []any:
			out = append(out, paths(p, key)...)
		}
	}
	return out
}

// localContext reports whether a build context is on the local file
// system rather than a Git repository or a URL.
func localContext(c string) bool {
	c = strings.TrimSpace(c)
	lower := strings.ToLower(c)
	for _, remote := range []string{"http://", "https://", "git://", "ssh://", "git@", "github.com/"} {
		if strings.HasPrefix(lower, remote) {
			return false
		}
	}
	return true
}

// CheckService checks a Docker Swarm service spec, as sent to create or
// update a service through a manager. Swarm has no privileged mode or
// devices; the host network and unconfined profiles count as host
// namespaces and security options.
func (s Security) CheckService(env string, spec any) error {
	if !s.Any() {
		return nil
	}
	var c struct {
		TaskTemplate struct {
			ContainerSpec struct {
				Mounts        []struct{ Type string }
				CapabilityAdd []string
				Sysctls       map[string]string
				Privileges    *struct {
					Seccomp  *struct{ Mode string }
					AppArmor *struct{ Mode string }
				}
			}
			Networks []struct{ Target string }
		}
		Networks []struct{ Target string }
	}
	b, err := json.Marshal(spec)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return errors.New("Unreadable service configuration")
	}
	cs, found := c.TaskTemplate.ContainerSpec, map[string]bool{}
	if s.DenyBindMounts {
		for _, m := range cs.Mounts {
			if m.Type == "bind" {
				found[whatBind] = true
			}
		}
	}
	if s.DenyHostNamespaces {
		for _, n := range append(c.TaskTemplate.Networks, c.Networks...) {
			if n.Target == "host" {
				found[whatNamespaces] = true
			}
		}
	}
	if s.DenyCapabilities {
		if len(cs.CapabilityAdd)+len(cs.Sysctls) > 0 {
			found[whatCaps] = true
		}
		if p := cs.Privileges; p != nil && ((p.Seccomp != nil && p.Seccomp.Mode == "unconfined") || (p.AppArmor != nil && p.AppArmor.Mode == "disabled")) {
			found[whatCaps] = true
		}
	}
	return s.refuse(env, found)
}

// hostPath reports whether a short-syntax volume source is a host path
// rather than a named volume.
func hostPath(src string) bool {
	return strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") || strings.HasPrefix(src, `\`) || (len(src) > 1 && src[1] == ':')
}

// CheckTerminal refuses terminals and commands when they are restricted.
func (s Security) CheckTerminal(env string) error {
	if s.DenyTerminals {
		return s.refuse(env, map[string]bool{"terminals and commands": true})
	}
	return nil
}

// CheckServerTerminal checks a Server terminal opened via "host" (the
// agent's own shell, also ""), "ssh" (an SSH Login, step-ca add-on) or
// "teleport".
func (s Security) CheckServerTerminal(env, via string) error {
	if err := s.CheckTerminal(env); err != nil {
		return err
	}
	switch {
	case via == "teleport" && s.DenyTeleport:
		return s.refuse(env, map[string]bool{"Teleport terminals": true})
	case via != "teleport" && via != "ssh" && s.DenyHostShells:
		return s.refuse(env, map[string]bool{"host shells": true})
	}
	return nil
}

func (m *Module) security(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !undelegated(w, r) {
		return
	}
	var in Security
	if !platform.Decode(w, r, &in) {
		return
	}
	b, _ := json.Marshal(in)
	tag, err := m.DB.Exec(r.Context(), "UPDATE environments SET security=$2 WHERE id=$1 AND kind='docker'", r.PathValue("id"), b)
	if err != nil {
		platform.Error(w, 500, "Could not save restrictions")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Docker environment not found")
		return
	}
	platform.Audit(m.DB, r, "environment.security", r.PathValue("id"), "success")
	platform.JSON(w, 200, in)
}
