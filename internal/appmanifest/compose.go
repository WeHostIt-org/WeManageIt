package appmanifest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Risk is a setting that reaches the server beyond the app's own
// containers. A dangerous one is installed only when an administrator
// accepts it by its ID; a notice is only shown.
type Risk struct {
	// ID names the risk for acceptance: its code, service and value, with a
	// fingerprint of Items when it has any. What was accepted under an ID
	// is therefore exactly what the ID was made from.
	ID      string `json:"id"`
	Code    string `json:"code"`
	Service string `json:"service"`
	// Level is danger or notice.
	Level  string `json:"level"`
	Detail string `json:"detail"`
	// Items are the settings behind the risk, in full: every label.
	Items []string `json:"items"`
}

// Image is an image a service runs.
type Image struct {
	Service string `json:"service"`
	Image   string `json:"image"`
	// Pinned images name a digest, so they cannot change behind the tag.
	Pinned bool `json:"pinned"`
}

// Port is a published port.
type Port struct {
	Service   string `json:"service"`
	Host      string `json:"host"`
	Published int    `json:"published"`
	Target    int    `json:"target"`
	Protocol  string `json:"protocol"`
}

// Inspection is what a rendered Compose file does.
type Inspection struct {
	Services []string `json:"services"`
	Images   []Image  `json:"images"`
	Ports    []Port   `json:"ports"`
	Volumes  []string `json:"volumes"`
	// Hosts are the host names proxy labels ask for.
	Hosts []string `json:"hosts"`
	Risks []Risk   `json:"risks"`
}

// Dangers lists the risks that need an administrator's acceptance.
func (i Inspection) Dangers() []Risk {
	out := []Risk{}
	for _, r := range i.Risks {
		if r.Level == "danger" {
			out = append(out, r)
		}
	}
	return out
}

// Unaccepted lists the dangers whose IDs are not in accepted.
func (i Inspection) Unaccepted(accepted []string) []Risk {
	return slices.DeleteFunc(i.Dangers(), func(r Risk) bool { return slices.Contains(accepted, r.ID) })
}

// plainKeys are service settings that stay inside the app's containers.
// The ones with a check of their own are handled in service.
var plainKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true, "ports": true, "expose": true,
	"volumes": true, "tmpfs": true, "depends_on": true, "healthcheck": true, "restart": true, "labels": true,
	"user": true, "working_dir": true, "hostname": true, "init": true, "read_only": true, "stop_signal": true,
	"stop_grace_period": true, "shm_size": true, "mem_limit": true, "mem_reservation": true, "cpus": true,
	"pids_limit": true, "ulimits": true, "networks": true, "deploy": true, "cap_drop": true, "stdin_open": true, "tty": true,
	"extra_hosts": true, "security_opt": true, "privileged": true, "network_mode": true, "pid": true, "ipc": true,
	"userns_mode": true, "cap_add": true, "devices": true, "sysctls": true, "group_add": true,
}

// refused say why a known setting is not part of the format.
var refused = map[string]string{
	"build": "apps run published images and never build them", "extends": "a manifest is one file", "env_file": "it would read files from the server",
	"secrets": "use a secret variable", "configs": "use variables", "container_name": "WeManageIt names containers, so an app can be installed twice",
	"volumes_from": "it mounts other containers' volumes", "cgroup_parent": "it changes the server's control groups",
	"device_cgroup_rules": "use devices", "gpus": "use devices", "runtime": "it changes how the server runs containers",
	"credential_spec": "it reads files from the server", "uts": "it shares the server's name space", "cgroup": "it shares the server's control groups",
	"include": "a manifest is one file", "provider": "it runs a program on the server", "post_start": "use the image's own entry point", "pre_stop": "use stop_signal", "develop": "it is for development",
}

var (
	servicePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	volumePattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	imagePattern   = regexp.MustCompile(`^[a-z0-9][a-zA-Z0-9._/:-]{0,255}(@sha256:[0-9a-f]{64})?$`)
	reference      = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$`)
	envName        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
)

// socketPaths are engine sockets: whoever reaches one controls the server.
var socketPaths = []string{"docker.sock", "podman.sock", "containerd.sock", "crio.sock"}

// controlPaths are directories of the server that hold its settings, its
// programs, its engine's data or its kernel's interfaces: a mount of one,
// of anything inside it or of a directory around it can control the server.
var controlPaths = []string{"/etc", "/root", "/boot", "/proc", "/sys", "/dev", "/run", "/var/run", "/var/lib/docker", "/var/lib/containerd", "/var/lib/containers",
	"/var/spool/cron", "/usr", "/bin", "/sbin", "/lib", "/lib64"}

func controls(p string) bool {
	p = path.Clean(p)
	return p == "/" || slices.ContainsFunc(socketPaths, func(s string) bool { return path.Base(p) == s }) ||
		slices.ContainsFunc(controlPaths, func(c string) bool {
			return p == c || strings.HasPrefix(p, c+"/") || strings.HasPrefix(c, p+"/")
		})
}

// Render fills the variables into the Compose file. Values go inside YAML
// scalars after parsing and their dollar signs are doubled, so a value can
// neither add settings nor name another variable.
func (m *Manifest) Render(values map[string]string) (string, error) {
	return render(m.Compose, func(name string) (string, bool) {
		if v, ok := values[name]; ok || m.Database == nil {
			return v, ok
		}
		v, ok := m.Database.own()[name]
		return v, ok
	})
}

func render(definition string, value func(string) (string, bool)) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(definition), &doc); err != nil {
		return "", fmt.Errorf("The Compose file is not valid YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var fail error
	var walk func(n *yaml.Node, key bool)
	walk = func(n *yaml.Node, key bool) {
		if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "$") {
			whole := reference.FindString(n.Value) == n.Value && n.Value != "$$"
			n.Value = reference.ReplaceAllStringFunc(n.Value, func(s string) string {
				if s == "$$" {
					return s
				}
				name := strings.Trim(s, "${}")
				v, ok := value(name)
				if s == "$" || !ok || key {
					if fail == nil {
						fail = fmt.Errorf("%q: write ${NAME} for a variable of this manifest, and $$ for a dollar sign", clip(n.Value))
					}
					return s
				}
				return strings.ReplaceAll(v, "$", "$$")
			})
			// A plain scalar that was one variable keeps the type of its
			// value: a port stays a number, true a boolean.
			if whole && n.Style == 0 {
				n.Tag = "!!str"
				var probe any
				if yaml.Unmarshal([]byte(n.Value), &probe) == nil {
					switch probe.(type) {
					case int, bool, float64:
						n.Tag = ""
					}
				}
			}
		}
		for i, c := range n.Content {
			walk(c, n.Kind == yaml.MappingNode && i%2 == 0)
		}
	}
	walk(&doc, false)
	if fail != nil {
		return "", fail
	}
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", err
	}
	return b.String(), nil
}

func clip(s string) string {
	if len(s) > 60 {
		return s[:60]
	}
	return s
}

// Resolve checks entered values against the variables, fills in defaults
// and generates empty secrets. Names lists the secrets it generated.
func (m *Manifest) Resolve(entered map[string]string) (values map[string]string, generated []string, err error) {
	for k := range entered {
		if m.variable(k) == nil {
			return nil, nil, fmt.Errorf("%s is not a setting of %s", clip(k), m.Name)
		}
	}
	values, generated = map[string]string{}, []string{}
	for _, v := range m.Variables {
		s, ok := entered[v.Name]
		if !ok || (s == "" && (v.Type != "text" || v.Required)) {
			s = v.Default
		}
		if s == "" && v.Generate > 0 {
			b := make([]byte, v.Generate)
			if _, err := rand.Read(b); err != nil {
				return nil, nil, err
			}
			s = hex.EncodeToString(b)
			generated = append(generated, v.Name)
		}
		if s == "" {
			if v.Required {
				return nil, nil, fmt.Errorf("%s: enter a value", v.Label)
			}
			if v.Type == "boolean" {
				s = "false"
			}
		} else if err := v.check(s); err != nil {
			return nil, nil, fmt.Errorf("%s: %s", v.Label, err)
		}
		values[v.Name] = s
	}
	return values, generated, nil
}

// Secrets names the secret variables.
func (m *Manifest) Secrets() []string {
	out := []string{}
	for _, v := range m.Variables {
		if v.Type == "secret" {
			out = append(out, v.Name)
		}
	}
	return out
}

// sample are values that satisfy every variable, for checking a manifest
// before anyone installs it.
func (m *Manifest) sample() map[string]string {
	out := map[string]string{"APP_NAME": "app", "APP_URL": "https://app.example.com", "APP_HOST": "app.example.com"}
	for _, v := range m.Variables {
		s := v.Default
		if s == "" {
			switch v.Type {
			case "number":
				s = "1"
			case "port":
				s = "8080"
			case "boolean":
				s = "false"
			case "select":
				if len(v.Options) > 0 {
					s = v.Options[0].Value
				}
			case "secret":
				s = strings.Repeat("0", 32)
			default:
				s = "value"
			}
		}
		out[v.Name] = s
	}
	return out
}

// Preview inspects the app with its defaults: what the catalog shows
// before anything is entered.
func (m *Manifest) Preview() (Inspection, error) {
	s, err := m.Render(m.sample())
	if err != nil {
		return Inspection{}, err
	}
	return Inspect(s)
}

func (m *Manifest) validateCompose(bad func(string, string, ...any)) {
	if strings.TrimSpace(m.Compose) == "" {
		bad("compose", "add the app's Compose file")
		return
	}
	if err := plainYAML([]byte(m.Compose)); err != nil {
		bad("compose", "%s", err)
		return
	}
	in, err := m.Preview()
	if err != nil {
		bad("compose", "%s", err)
		return
	}
	for _, v := range m.Variables {
		if !strings.Contains(m.Compose, "${"+v.Name+"}") {
			bad("variables."+v.Name, "the Compose file does not use it")
		}
	}
	for _, where := range m.labelledSecrets() {
		bad("compose", "%s holds a secret; labels are shown in reviews and read by other tools, so use an environment setting", where)
	}
	for _, where := range literalSecrets(m.Compose) {
		bad("compose", "%s holds a value; use a secret variable, a manifest is public", where)
	}
	if w := m.Web; w != nil {
		if !slices.Contains(in.Services, w.Service) {
			bad("web.service", "the Compose file has no service %q", w.Service)
		}
		if w.Port < 1 || w.Port > 65535 {
			bad("web.port", "enter the container's port")
		}
		if v := m.variable(w.PortVariable); v == nil || v.Type != "port" {
			bad("web.portVariable", "name the port variable that publishes it")
		} else if !slices.ContainsFunc(in.Ports, func(p Port) bool { return p.Service == w.Service && p.Target == w.Port }) {
			bad("web.port", "service %s does not publish port %d", w.Service, w.Port)
		}
		for field, p := range map[string]string{"web.path": w.Path, "web.healthPath": w.HealthPath} {
			if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || !text(p, 300, false) || strings.ContainsAny(p, " \"'<>\\#") {
				bad(field, "start it with one slash")
			}
		}
	}
	for _, v := range m.Backup.Volumes {
		if !slices.Contains(in.Volumes, v) {
			bad("backup.volumes", "the Compose file has no volume %q", v)
		}
	}
	for _, d := range m.Backup.Dumps {
		if !slices.Contains(in.Services, d.Service) {
			bad("backup.dumps", "the Compose file has no service %q", d.Service)
		}
		if len(d.Command) == 0 || len(d.Command) > 20 || len(d.Cleanup) > 20 {
			bad("backup.dumps", "give each dump a command of 1 to 20 arguments")
		}
		for _, a := range append(slices.Clone(d.Command), d.Cleanup...) {
			if !text(a, 2000, false) {
				bad("backup.dumps", "arguments are one line of up to 2,000 characters")
			}
		}
	}
	m.validateDatabase(in.Services, bad)
	if s := m.SSO; s != nil {
		if s.Protocol != "oidc" && s.Protocol != "saml" {
			bad("sso.protocol", "use oidc or saml")
		}
		if !text(s.Note, 1000, true) || len(s.RedirectURIs) > 10 {
			bad("sso", "keep the note under 1,000 characters and the addresses to ten")
		}
		for _, u := range s.RedirectURIs {
			if !strings.HasPrefix(u, "${APP_URL}") || !text(u, 300, false) {
				bad("sso.redirectUris", "start each with ${APP_URL}")
			}
		}
		for _, v := range s.Variables {
			if m.variable(v) == nil {
				bad("sso.variables", "%q is not a variable", v)
			}
		}
		if f := s.Fills; f != nil {
			if s.Protocol != "oidc" || len(s.RedirectURIs) == 0 {
				bad("sso.fills", "is for oidc with redirect addresses")
			}
			if f.Issuer == "" && f.Discovery == "" {
				bad("sso.fills", "name the variable for the issuer or for discovery")
			}
			for _, x := range []struct{ field, name, kind string }{{"enabled", f.Enabled, "boolean"}, {"issuer", f.Issuer, "text"}, {"discovery", f.Discovery, "text"}, {"clientId", f.ClientID, "text"}, {"clientSecret", f.ClientSecret, "secret"}} {
				optional := x.field != "clientId" && x.field != "clientSecret"
				if v := m.variable(x.name); (x.name != "" || !optional) && (v == nil || v.Type != x.kind) {
					bad("sso.fills."+x.field, "name a variable of type %s", x.kind)
				}
			}
		}
	}
}

// labelledSecrets finds labels that would hold a secret variable.
func (m *Manifest) labelledSecrets() []string {
	var doc yaml.Node
	out := []string{}
	if yaml.Unmarshal([]byte(m.Compose), &doc) != nil || len(doc.Content) != 1 || pairs(doc.Content[0])["services"] == nil {
		return out
	}
	for name, s := range pairs(pairs(doc.Content[0])["services"]) {
		n := pairs(s)["labels"]
		if n == nil {
			continue
		}
		list, _ := entries(n)
		for _, l := range list {
			if slices.ContainsFunc(m.Secrets(), func(v string) bool { return strings.Contains(l, "${"+v+"}") }) {
				k, _, _ := strings.Cut(l, "=")
				out = append(out, name+": "+k)
			}
		}
	}
	slices.Sort(out)
	return out
}

// literalSecrets finds environment settings that look like secrets and
// hold a value instead of a variable.
func literalSecrets(definition string) []string {
	var doc struct {
		Services map[string]struct {
			Environment yaml.Node `yaml:"environment"`
		} `yaml:"services"`
	}
	out := []string{}
	if yaml.Unmarshal([]byte(definition), &doc) != nil {
		return out
	}
	for name, s := range doc.Services {
		env, err := environment(&s.Environment)
		if err != nil {
			continue
		}
		for k, v := range env {
			if v != "" && secretish.MatchString(k) && !strings.Contains(v, "${") {
				out = append(out, name+": "+k)
			}
		}
	}
	slices.Sort(out)
	return out
}

func environment(n *yaml.Node) (map[string]string, error) {
	out := map[string]string{}
	switch n.Kind {
	case 0:
	case yaml.MappingNode:
		for i := 0; i < len(n.Content); i += 2 {
			if n.Content[i+1].Kind != yaml.ScalarNode {
				return nil, errors.New("environment values are plain text")
			}
			v := n.Content[i+1].Value
			if n.Content[i+1].Tag == "!!null" {
				return nil, fmt.Errorf("%s would be read from the server; give it a value", clip(n.Content[i].Value))
			}
			out[n.Content[i].Value] = v
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			k, v, ok := strings.Cut(c.Value, "=")
			if c.Kind != yaml.ScalarNode || !ok {
				return nil, fmt.Errorf("%s would be read from the server; write NAME=value", clip(c.Value))
			}
			out[k] = v
		}
	default:
		return nil, errors.New("write environment as names and values")
	}
	for k := range out {
		if !envName.MatchString(k) {
			return nil, fmt.Errorf("%q is not an environment name", clip(k))
		}
	}
	return out, nil
}

type inspector struct {
	out     Inspection
	volumes map[string]bool
	nets    map[string]bool
}

func (x *inspector) risk(level, code, service, value, detail string, items ...string) {
	id := code + "/" + service
	if len(items) > 0 {
		value += fingerprint(items)
	} else {
		items = []string{}
	}
	if value != "" {
		id += "/" + value
	}
	if !slices.ContainsFunc(x.out.Risks, func(r Risk) bool { return r.ID == id }) {
		x.out.Risks = append(x.out.Risks, Risk{ID: id, Code: code, Service: service, Level: level, Detail: detail, Items: items})
	}
}

func (x *inspector) danger(code, service, value, detail string, items ...string) {
	x.risk("danger", code, service, value, detail, items...)
}

// fingerprint is long enough that nobody can make two sets with the same.
func fingerprint(items []string) string {
	b := sha256.Sum256([]byte(strings.Join(items, "\n")))
	return hex.EncodeToString(b[:16])
}

// Inspect checks a rendered Compose file and lists what it does. Anything
// it does not know is an error.
func Inspect(definition string) (Inspection, error) {
	x := &inspector{out: Inspection{Services: []string{}, Images: []Image{}, Ports: []Port{}, Volumes: []string{}, Hosts: []string{}, Risks: []Risk{}}, volumes: map[string]bool{}, nets: map[string]bool{"default": true}}
	if len(definition) > MaxManifest {
		return x.out, errors.New("The Compose file is too large")
	}
	if err := plainYAML([]byte(definition)); err != nil {
		return x.out, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(definition), &doc); err != nil {
		return x.out, err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return x.out, errors.New("The Compose file has no services")
	}
	var services *yaml.Node
	for k, v := range pairs(doc.Content[0]) {
		switch k {
		case "services":
			services = v
		case "volumes":
			if err := x.topVolumes(v); err != nil {
				return x.out, err
			}
		case "networks":
			if err := x.topNetworks(v); err != nil {
				return x.out, err
			}
		default:
			return x.out, fmt.Errorf("The Compose setting %q is not part of the app format", clip(k))
		}
	}
	if services == nil || services.Kind != yaml.MappingNode || len(services.Content) == 0 {
		return x.out, errors.New("The Compose file has no services")
	}
	if len(services.Content) > 40 {
		return x.out, errors.New("An app has at most 20 services")
	}
	for i := 0; i < len(services.Content); i += 2 {
		x.out.Services = append(x.out.Services, services.Content[i].Value)
	}
	for i := 0; i < len(services.Content); i += 2 {
		name := services.Content[i].Value
		if !servicePattern.MatchString(name) {
			return x.out, fmt.Errorf("%q is not a service name: use lower-case letters, digits, dashes and underscores", clip(name))
		}
		if err := x.service(name, services.Content[i+1]); err != nil {
			return x.out, fmt.Errorf("Service %s: %w", name, err)
		}
	}
	for v := range x.volumes {
		x.out.Volumes = append(x.out.Volumes, v)
	}
	slices.Sort(x.out.Volumes)
	slices.SortFunc(x.out.Risks, func(a, b Risk) int { return strings.Compare(a.Level+a.ID, b.Level+b.ID) })
	return x.out, nil
}

// pairs reads a mapping; plainYAML has refused keys written twice.
func pairs(n *yaml.Node) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			out[n.Content[i].Value] = n.Content[i+1]
		}
	}
	return out
}

func empty(n *yaml.Node) bool {
	return n.Tag == "!!null" || (n.Kind == yaml.MappingNode && len(n.Content) == 0)
}

func (x *inspector) topVolumes(n *yaml.Node) error {
	for name, v := range pairs(n) {
		if !volumePattern.MatchString(name) {
			return fmt.Errorf("%q is not a volume name", clip(name))
		}
		if !empty(v) {
			return fmt.Errorf("Volume %s: apps use plain volumes, without a driver, options or another name", name)
		}
		x.volumes[name] = true
	}
	return nil
}

func (x *inspector) topNetworks(n *yaml.Node) error {
	for name, v := range pairs(n) {
		if !volumePattern.MatchString(name) {
			return fmt.Errorf("%q is not a network name", clip(name))
		}
		for k, o := range pairs(v) {
			if k != "internal" || (o.Value != "true" && o.Value != "false") {
				return fmt.Errorf("Network %s: only internal can be set; an app cannot join networks it did not make", name)
			}
		}
		x.nets[name] = true
	}
	return nil
}

// strs reads a list of scalars, or a mapping's keys.
func strs(n *yaml.Node) ([]string, error) {
	out := []string{}
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag != "!!null" {
			out = append(out, n.Value)
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				return nil, errors.New("expected a list of text")
			}
			out = append(out, c.Value)
		}
	case yaml.MappingNode:
		for i := 0; i < len(n.Content); i += 2 {
			out = append(out, n.Content[i].Value)
		}
	}
	return out, nil
}

func (x *inspector) service(name string, n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return errors.New("has no settings")
	}
	set := pairs(n)
	for k := range set {
		if why, ok := refused[k]; ok {
			return fmt.Errorf("%s is not allowed: %s", k, why)
		}
		if !plainKeys[k] {
			return fmt.Errorf("the setting %q is not part of the app format", clip(k))
		}
	}
	image := set["image"]
	if image == nil || image.Kind != yaml.ScalarNode || !imagePattern.MatchString(image.Value) {
		return errors.New("name its image, such as ghcr.io/example/app:1.2.3@sha256:…")
	}
	x.image(name, image.Value)
	if e := set["environment"]; e != nil {
		if _, err := environment(e); err != nil {
			return err
		}
	}
	if err := x.ports(name, set["ports"]); err != nil {
		return err
	}
	if err := x.mounts(name, set["volumes"]); err != nil {
		return err
	}
	if v := set["networks"]; v != nil {
		list, err := strs(v)
		if err != nil {
			return err
		}
		for _, s := range list {
			if !x.nets[s] {
				return fmt.Errorf("network %q is not declared", clip(s))
			}
		}
		if v.Kind == yaml.MappingNode {
			for net, o := range pairs(v) {
				for k := range pairs(o) {
					if k != "aliases" {
						return fmt.Errorf("network %s: only aliases can be set", net)
					}
				}
			}
		}
	}
	if v := set["depends_on"]; v != nil {
		list, err := strs(v)
		if err != nil {
			return err
		}
		for _, s := range list {
			if !slices.Contains(x.out.Services, s) {
				return fmt.Errorf("depends on %q, which is not a service", clip(s))
			}
		}
	}
	if v := set["labels"]; v != nil {
		if err := x.labels(name, v); err != nil {
			return err
		}
	}
	if v := set["deploy"]; v != nil {
		for k := range pairs(v) {
			if k != "resources" && k != "replicas" {
				return fmt.Errorf("deploy.%s is not part of the app format", clip(k))
			}
		}
		if r := pairs(v)["resources"]; r != nil {
			for _, part := range pairs(r) {
				if d := pairs(part)["devices"]; d != nil {
					raw, err := yaml.Marshal(d)
					if err != nil {
						return err
					}
					x.danger("devices", name, "", "Uses the server's graphics cards or other devices", strings.Split(strings.TrimSpace(string(raw)), "\n")...)
				}
			}
		}
	}
	return x.privileges(name, set)
}

func (x *inspector) image(service, ref string) {
	_, digest, pinned := strings.Cut(ref, "@")
	x.out.Images = append(x.out.Images, Image{Service: service, Image: ref, Pinned: pinned && digest != ""})
	if pinned {
		return
	}
	last := ref[strings.LastIndex(ref, "/")+1:]
	_, tag, tagged := strings.Cut(last, ":")
	if !tagged || tag == "latest" {
		x.risk("notice", "image-floating", service, "", "Runs whatever "+ref+" names when it is pulled; the version can change without an update here")
		return
	}
	x.risk("notice", "image-unpinned", service, "", ref+" has no digest, so its publisher can change what the tag runs")
}

// entries reads a list of NAME=value, or a mapping, as sorted NAME=value.
func entries(n *yaml.Node) ([]string, error) {
	out := []string{}
	if n.Kind != yaml.MappingNode {
		list, err := strs(n)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	for k, v := range pairs(n) {
		if v.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%s: expected text", clip(k))
		}
		if v.Tag == "!!null" {
			out = append(out, k+"=")
		} else {
			out = append(out, k+"="+v.Value)
		}
	}
	for i, s := range out {
		if !text(s, 4000, false) {
			return nil, fmt.Errorf("%q: write it on one line of up to 4,000 characters", clip(s))
		}
		// What Compose passes on, not how it is written.
		out[i] = strings.ReplaceAll(s, "$$", "$")
	}
	slices.Sort(out)
	return out, nil
}

func (x *inspector) labels(service string, n *yaml.Node) error {
	list, err := entries(n)
	if err != nil {
		return fmt.Errorf("labels: %w", err)
	}
	proxy, tools, set := []string{}, []string{}, map[string]string{}
	for _, l := range list {
		name, value, _ := strings.Cut(l, "=")
		k := strings.ToLower(strings.TrimSpace(name))
		switch {
		case strings.HasPrefix(k, "com.docker.") || strings.HasPrefix(k, "wemanageit.") || strings.HasPrefix(k, "io.podman."):
			return fmt.Errorf("the label %s is reserved", clip(k))
		case strings.HasPrefix(k, "traefik.") || strings.HasPrefix(k, "caddy") || strings.HasPrefix(k, "pangolin."):
			proxy, set[k] = append(proxy, l), value
		case strings.HasPrefix(k, "com.centurylinklabs.watchtower") || strings.HasPrefix(k, "ofelia."):
			tools = append(tools, l)
		}
	}
	if len(proxy) > 0 {
		detail := "Sets reverse proxy labels, which can take over host names on a proxy that reads them"
		if hosts := ProxyHosts(set); len(hosts) > 0 {
			detail += ". They ask for " + strings.Join(hosts, ", ")
			x.out.Hosts = append(x.out.Hosts, hosts...)
		}
		x.danger("proxy-labels", service, "", detail, proxy...)
	}
	if len(tools) > 0 {
		x.danger("tool-labels", service, "", "Sets labels other tools on the server act on", tools...)
	}
	return nil
}

var (
	hostMatcher = regexp.MustCompile("(?i)Host[a-z]*\\(([^)]*)\\)")
	quotedName  = regexp.MustCompile("[`\"]([^`\"]{1,253})[`\"]")
	caddySite   = regexp.MustCompile("^caddy(_[0-9]+)?$")
)

// ProxyHosts lists the host names a container's labels ask a proxy for, as
// the proxies that read labels understand them. A pattern is listed as it
// is written.
func ProxyHosts(labels map[string]string) []string {
	out := []string{}
	add := func(s string) {
		if s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".")); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for k, v := range labels {
		k = strings.ToLower(k)
		switch {
		case strings.HasPrefix(k, "traefik.") && strings.HasSuffix(k, ".rule"):
			for _, call := range hostMatcher.FindAllStringSubmatch(v, -1) {
				for _, q := range quotedName.FindAllStringSubmatch(call[1], -1) {
					add(q[1])
				}
			}
		case caddySite.MatchString(k):
			for _, site := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' }) {
				if _, rest, ok := strings.Cut(site, "://"); ok {
					site = rest
				}
				site, _, _ = strings.Cut(site, "/")
				site, _, _ = strings.Cut(site, ":")
				add(site)
			}
		case strings.HasPrefix(k, "pangolin.") && strings.HasSuffix(k, ".full-domain"):
			add(v)
		}
	}
	slices.Sort(out)
	return out
}
func (x *inspector) ports(service string, n *yaml.Node) error {
	if n == nil || empty(n) {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return errors.New("write ports as a list")
	}
	for _, c := range n.Content {
		p := Port{Service: service, Protocol: "tcp"}
		published, target := "", ""
		if c.Kind == yaml.MappingNode {
			for k, v := range pairs(c) {
				switch k {
				case "target":
					target = v.Value
				case "published":
					published = v.Value
				case "protocol":
					p.Protocol = v.Value
				case "host_ip":
					p.Host = v.Value
				case "mode", "name", "app_protocol":
				default:
					return fmt.Errorf("the port setting %q is not part of the app format", clip(k))
				}
			}
		} else {
			s, proto, ok := strings.Cut(c.Value, "/")
			if ok {
				p.Protocol = proto
			}
			i := strings.LastIndex(s, ":")
			if i < 0 {
				return fmt.Errorf("port %s: write the server's port and the container's, such as ${HTTP_PORT}:80", clip(c.Value))
			}
			target, s = s[i+1:], s[:i]
			if i = strings.LastIndex(s, ":"); i >= 0 {
				p.Host, s = strings.Trim(s[:i], "[]"), s[i+1:]
			}
			published = s
		}
		var err1, err2 error
		p.Target, err1 = strconv.Atoi(target)
		p.Published, err2 = strconv.Atoi(published)
		if err1 != nil || err2 != nil || p.Target < 1 || p.Target > 65535 || p.Published < 1 || p.Published > 65535 || (p.Protocol != "tcp" && p.Protocol != "udp") {
			return fmt.Errorf("port %s: publish single ports from 1 to 65535", clip(c.Value))
		}
		x.out.Ports = append(x.out.Ports, p)
	}
	return nil
}

func (x *inspector) mounts(service string, n *yaml.Node) error {
	if n == nil || empty(n) {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return errors.New("write volumes as a list")
	}
	for _, c := range n.Content {
		kind, source, target, readonly := "", "", "", false
		if c.Kind == yaml.MappingNode {
			for k, v := range pairs(c) {
				switch k {
				case "type":
					kind = v.Value
				case "source":
					source = v.Value
				case "target":
					target = v.Value
				case "read_only":
					readonly = v.Value == "true"
				case "tmpfs", "volume":
					for o := range pairs(v) {
						if o != "size" && o != "nocopy" && o != "mode" {
							return fmt.Errorf("the mount setting %s.%s is not part of the app format", k, clip(o))
						}
					}
				default:
					return fmt.Errorf("the mount setting %q is not part of the app format", clip(k))
				}
			}
			if kind != "volume" && kind != "bind" && kind != "tmpfs" {
				return fmt.Errorf("mounts are volume, bind or tmpfs, not %q", clip(kind))
			}
			// A path written as a volume would still mount the path.
			if kind == "volume" && !volumePattern.MatchString(source) {
				kind = "bind"
			}
		} else {
			parts := strings.Split(c.Value, ":")
			if len(parts) < 2 || len(parts) > 3 {
				return fmt.Errorf("volume %s: write a named volume and its path, such as data:/data", clip(c.Value))
			}
			source, target = parts[0], parts[1]
			if len(parts) == 3 {
				for _, o := range strings.Split(parts[2], ",") {
					switch o {
					case "ro":
						readonly = true
					case "rw", "z", "Z", "nocopy":
					default:
						return fmt.Errorf("volume %s: the option %q is not part of the app format", clip(c.Value), clip(o))
					}
				}
			}
			kind = "volume"
			if !volumePattern.MatchString(source) {
				kind = "bind"
			}
		}
		if !strings.HasPrefix(target, "/") || path.Clean(target) == "/" {
			return fmt.Errorf("volume %s: mount it at a path inside the container", clip(source))
		}
		switch kind {
		case "volume":
			if !x.volumes[source] {
				return fmt.Errorf("volume %q is not declared under volumes", clip(source))
			}
		case "bind":
			if !strings.HasPrefix(source, "/") || path.Clean(source) != strings.TrimSuffix(source, "/") && source != "/" {
				return fmt.Errorf("%s: name a directory on the server by its full path, or use a named volume", clip(source))
			}
			how, mode := "Reads and changes", ":rw"
			if readonly {
				how, mode = "Reads", ":ro"
			}
			at := path.Clean(source) + mode
			if controls(source) {
				x.danger("host-control", service, at, how+" "+source+" on the server: this gives the app control of the whole server")
				continue
			}
			x.danger("host-path", service, at, how+" "+source+" on the server")
		}
	}
	return nil
}

func (x *inspector) privileges(name string, set map[string]*yaml.Node) error {
	if v := set["privileged"]; v != nil && v.Value != "false" {
		x.danger("privileged", name, "", "Runs privileged: the container can control the whole server")
	}
	if v := set["network_mode"]; v != nil {
		switch v.Value {
		case "bridge", "none":
		case "host":
			x.danger("host-network", name, "", "Uses the server's own network: every port it opens is open on the server, and it reaches services that listen only there")
		default:
			return fmt.Errorf("network_mode %q is not part of the app format", clip(v.Value))
		}
	}
	for _, k := range []string{"pid", "ipc", "userns_mode"} {
		if v := set[k]; v != nil {
			switch {
			case k == "ipc" && (v.Value == "private" || v.Value == "shareable"):
			case v.Value == "host":
				x.danger("host-namespace", name, k, "Shares the server's "+map[string]string{"pid": "processes", "ipc": "shared memory", "userns_mode": "users"}[k])
			default:
				return fmt.Errorf("%s %q is not part of the app format", k, clip(v.Value))
			}
		}
	}
	for k, say := range map[string]string{"cap_add": "Gets the extra privilege ", "devices": "Uses the server's device ", "sysctls": "Changes the kernel setting ", "group_add": "Joins the server's group "} {
		v := set[k]
		if v == nil {
			continue
		}
		read := strs
		if k == "sysctls" {
			read = entries
		}
		list, err := read(v)
		if err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		for _, s := range list {
			if !text(s, 200, false) || s == "" {
				return fmt.Errorf("%s holds a value that is not text", k)
			}
			x.danger(map[string]string{"cap_add": "capability", "devices": "device", "sysctls": "sysctl", "group_add": "group"}[k], name, s, say+s)
		}
	}
	if v := set["security_opt"]; v != nil {
		list, err := strs(v)
		if err != nil {
			return err
		}
		for _, s := range list {
			if !text(s, 200, false) {
				return errors.New("security_opt holds a value that is not text")
			}
			if s = strings.ReplaceAll(s, "=", ":"); s != "no-new-privileges" && s != "no-new-privileges:true" {
				x.danger("security-option", name, s, "Changes the container's protection: "+s)
			}
		}
	}
	return nil
}
