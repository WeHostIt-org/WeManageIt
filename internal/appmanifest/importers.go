package appmanifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Importers read an app definition someone supplies in another format and
// write a manifest of this one, with a report of what carried over. They
// ship no definitions of their own: docs/APP-CATALOG.md says what each
// source's licence allows.

// Formats are the definitions Import reads. Files names what each needs:
// the main file, and for most the Compose file beside it.
var Formats = []Format{
	{ID: "portainer", Name: "Portainer Templates", Main: "templates.json", Compose: ""},
	{ID: "casaos", Name: "CasaOS App", Main: "docker-compose.yml", Compose: ""},
	{ID: "runtipi", Name: "Runtipi App", Main: "config.json", Compose: "docker-compose.json"},
	{ID: "umbrel", Name: "Umbrel App", Main: "umbrel-app.yml", Compose: "docker-compose.yml"},
}

// Format is a definition format Import reads.
type Format struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Main and Compose are the usual file names; Compose is empty when one
	// file holds everything.
	Main    string `json:"main"`
	Compose string `json:"compose"`
}

// ReportItem says what became of one part of an imported definition.
type ReportItem struct {
	// State is kept, changed or lost.
	State  string `json:"state"`
	What   string `json:"what"`
	Detail string `json:"detail"`
}

// Imported is a converted app. Manifest is its YAML text; Problems is
// empty when it can be used as it is.
type Imported struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Manifest string       `json:"manifest"`
	Report   []ReportItem `json:"report"`
	Problems []Problem    `json:"problems"`
}

// MaxImport is the largest definition file read, in bytes.
const MaxImport = 4 << 20

// Import converts a definition. main and compose are the texts of the
// format's files. A list of templates converts to several apps.
func Import(format, main, compose string) ([]Imported, []Skipped, error) {
	if len(main) > MaxImport || len(compose) > MaxImport {
		return nil, nil, errors.New("The definition is larger than 4 MiB")
	}
	one := func(i Imported, err error) ([]Imported, []Skipped, error) {
		if err != nil {
			return nil, nil, err
		}
		return []Imported{i}, []Skipped{}, nil
	}
	switch format {
	case "portainer":
		return fromPortainer(main)
	case "casaos":
		return one(fromCasaOS(main))
	case "runtipi":
		return one(fromRuntipi(main, compose))
	case "umbrel":
		return one(fromUmbrel(main, compose))
	}
	return nil, nil, errors.New("Choose a format to import")
}

type converter struct {
	m      Manifest
	report []ReportItem
	// data are the directories the other platform gives each app; a mount
	// below one becomes a named volume.
	data []string
	// names maps the other platform's own variables to ours.
	names    map[string]string
	volumes  map[string]any
	services map[string]any
	// literals are secret values written into the definition, by value.
	literals map[string]string
	rename   map[string]string
}

func newConverter() *converter {
	return &converter{names: map[string]string{}, volumes: map[string]any{}, services: map[string]any{}, literals: map[string]string{}, rename: map[string]string{}}
}

func (c *converter) note(state, what, format string, args ...any) {
	i := ReportItem{state, what, fmt.Sprintf(format, args...)}
	if len(c.report) < 200 && !slices.Contains(c.report, i) {
		c.report = append(c.report, i)
	}
}

var (
	notSlug  = regexp.MustCompile(`[^a-z0-9]+`)
	notVar   = regexp.MustCompile(`[^A-Z0-9_]+`)
	shellRef = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)(?::?[-?][^}]*)?\}|\$([A-Za-z_][A-Za-z0-9_]*)|\$`)
	fallback = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*:?-([^}]*)\}$`)
)

func slug(s string, limit int) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > limit {
		s = strings.Trim(s[:limit], "-")
	}
	if s == "" {
		s = "app"
	}
	return s
}

func line(s string, limit int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))), " ")
	if r := []rune(s); len(r) > limit {
		s = strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}

func paragraph(s string, limit int) string {
	out := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		out = append(out, line(l, limit))
	}
	s = strings.TrimSpace(strings.Join(out, "\n"))
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

func link(s string) string {
	if _, err := WebLink(s); err != nil {
		return ""
	}
	return s
}

// varName makes a variable name of this format.
func varName(s string) string {
	s = strings.Trim(notVar.ReplaceAllString(strings.ToUpper(s), "_"), "_")
	if len(s) > 60 {
		s = s[:60]
	}
	if s == "" || s[0] < 'A' || s[0] > 'Z' || slices.Contains(Derived, s) || badVarNames.MatchString(s) {
		s = "APP_VALUE_" + s
	}
	return strings.TrimRight(s, "_")
}

func (c *converter) add(v Variable) string {
	if c.m.variable(v.Name) == nil {
		c.m.Variables = append(c.m.Variables, v)
	}
	return "${" + v.Name + "}"
}

// text converts a value's references to the other platform's variables.
func (c *converter) text(where, s string) string {
	return shellRef.ReplaceAllStringFunc(s, func(ref string) string {
		if ref == "$$" || ref == "$" {
			return "$$"
		}
		g := shellRef.FindStringSubmatch(ref)
		name := g[1] + g[2]
		if to, ok := c.names[name]; ok {
			return to
		}
		n := varName(name)
		if c.m.variable(n) != nil {
			return "${" + n + "}"
		}
		v := Variable{Name: n, Label: name, Type: "text"}
		if f := fallback.FindStringSubmatch(ref); f != nil && !strings.Contains(f[1], "$") {
			v.Default = line(f[1], 1000)
		}
		if secretish.MatchString(n) {
			v.Type, v.Default, v.Generate = "secret", "", 24
		} else if v.Default == "" {
			v.Required = true
			c.note("changed", where, "%s came from the other platform; enter it at install", name)
		}
		return c.add(v)
	})
}

// secret replaces a secret written into the definition by a generated one;
// the same value elsewhere gets the same variable.
func (c *converter) secret(where, key, value string) string {
	if n, ok := c.literals[value]; ok {
		return "${" + n + "}"
	}
	n := varName(key)
	for i := 2; c.m.variable(n) != nil; i++ {
		n = varName(key) + "_" + strconv.Itoa(i)
	}
	c.literals[value] = n
	c.note("changed", where, "%s had a fixed value anyone can read; each install generates its own", key)
	return c.add(Variable{Name: n, Label: key, Type: "secret", Generate: 24})
}

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func asList(v any) []any         { l, _ := v.([]any); return l }
func asText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// english reads a text that may be given per language.
func english(v any) string {
	if m := asMap(v); m != nil {
		for _, k := range []string{"en_US", "en_us", "en_GB", "en"} {
			if s := asText(m[k]); s != "" {
				return s
			}
		}
		return ""
	}
	return asText(v)
}

func (c *converter) environment(where string, v any) map[string]any {
	out := map[string]any{}
	set := func(k, s string) {
		if !envName.MatchString(k) {
			c.note("lost", where, "%q is not an environment name", clip(k))
			return
		}
		if s != "" && secretish.MatchString(k) && !strings.Contains(s, "$") {
			out[k] = c.secret(where, k, s)
			return
		}
		out[k] = c.text(where, s)
	}
	if m := asMap(v); m != nil {
		keys := []string{}
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			set(k, asText(m[k]))
		}
	}
	for _, e := range asList(v) {
		if m := asMap(e); m != nil { // {key, value}
			set(asText(m["key"]), asText(m["value"]))
			continue
		}
		k, s, ok := strings.Cut(asText(e), "=")
		if !ok {
			s = "${" + k + "}"
		}
		set(k, s)
	}
	// A literal seen first in one service may stand in another's plain
	// setting, such as a connection address.
	for k, s := range out {
		t := s.(string)
		for value, name := range c.literals {
			if len(value) >= 8 && strings.Contains(t, value) {
				t = strings.ReplaceAll(t, value, "${"+name+"}")
			}
		}
		out[k] = t
	}
	return out
}

func (c *converter) mount(service, source, target string, readonly bool) string {
	if !strings.HasPrefix(target, "/") {
		return ""
	}
	suffix := ""
	if readonly {
		suffix = ":ro"
	}
	for _, d := range c.data {
		if source != d && !strings.HasPrefix(source, d+"/") {
			continue
		}
		rest := strings.Trim(strings.TrimPrefix(source, d), "/")
		if ext := path.Ext(rest); (ext != "" && len(ext) < 6) || strings.HasPrefix(rest, "hooks/") {
			c.note("lost", service, "%s was a file the other platform put on the server; add it yourself if %s needs it", rest, target)
			return ""
		}
		name := slug(strings.TrimPrefix(rest, "data/"), 60)
		if rest == "" || rest == "data" {
			name = "data"
		}
		c.volumes[name] = nil
		c.note("changed", service, "%s is now the named volume %s", target, name)
		return name + ":" + target + suffix
	}
	if volumePattern.MatchString(source) {
		c.volumes[source] = nil
		return source + ":" + target + suffix
	}
	if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") || source == "." {
		c.note("lost", service, "%s was a file or directory beside the definition", source)
		return ""
	}
	if strings.Contains(source, "$") {
		name := strings.Trim(c.text(service, source), "${}")
		if !strings.Contains(name, "$") && varPattern.MatchString(name) {
			c.note("changed", service, "choose the server's directory for %s at install", target)
			return "${" + name + "}:" + target + suffix
		}
		c.note("lost", service, "%s was a directory of the other platform; mount one for %s yourself", clip(source), target)
		return ""
	}
	if !strings.HasPrefix(source, "/") {
		return ""
	}
	c.note("kept", service, "mounts %s of the server; an administrator has to accept that", source)
	return strings.TrimSuffix(source, "/") + ":" + target + suffix
}

func (c *converter) mounts(service string, v any) []any {
	out := []any{}
	for _, e := range asList(v) {
		var source, target string
		readonly := false
		if m := asMap(e); m != nil {
			source, target = asText(m["source"]), asText(m["target"])
			if source == "" {
				source, target = asText(m["hostPath"]), asText(m["containerPath"])
			}
			readonly = m["read_only"] == true || m["readOnly"] == true
		} else {
			// ${X:-/path}:/target holds a colon of its own.
			s := asText(e)
			i := strings.Index(s, "}")
			j := strings.Index(s[i+1:], ":")
			if j < 0 {
				continue
			}
			source = s[:i+1+j]
			rest, options, _ := strings.Cut(s[i+2+j:], ":")
			target, readonly = rest, strings.Contains(options, "ro")
		}
		if s := c.mount(service, source, target, readonly); s != "" && !slices.Contains(out, any(s)) {
			out = append(out, s)
		}
	}
	return out
}

// keptKeys are the service settings carried over as they are.
var keptKeys = []string{"restart", "user", "working_dir", "init", "read_only", "stop_signal", "stop_grace_period", "shm_size", "mem_limit", "mem_reservation", "cpus", "pids_limit", "ulimits", "stdin_open", "tty", "privileged", "network_mode", "pid", "ipc", "cap_add", "cap_drop", "devices", "security_opt", "sysctls", "tmpfs", "group_add", "extra_hosts"}

func (c *converter) deep(where string, v any) any {
	switch x := v.(type) {
	case string:
		for from, to := range c.rename {
			x = strings.ReplaceAll(x, from, to)
		}
		return c.text(where, x)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = c.deep(where, x[i])
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k := range x {
			out[k] = c.deep(where, x[k])
		}
		return out
	}
	return v
}

// service converts one Compose service, without its ports.
func (c *converter) service(name string, s map[string]any) map[string]any {
	out := map[string]any{"image": line(c.text(name, asText(s["image"])), 300), "restart": "unless-stopped"}
	seen := []string{"image", "environment", "volumes", "ports", "depends_on", "command", "entrypoint", "healthcheck", "container_name", "networks", "labels", "x-casaos", "deploy", "expose", "hostname"}
	for _, k := range keptKeys {
		if v, ok := s[k]; ok && v != nil && asText(v) != "" && asText(v) != "[]" {
			out[k] = c.deep(name, v)
		}
	}
	if out["network_mode"] == "bridge" {
		delete(out, "network_mode")
	}
	for _, k := range []string{"command", "entrypoint", "healthcheck"} {
		if v := s[k]; v != nil && asText(v) != "" {
			out[k] = c.deep(name, v)
		}
	}
	if env := c.environment(name, s["environment"]); len(env) > 0 {
		for k, v := range env {
			t := v.(string)
			for from, to := range c.rename {
				t = strings.ReplaceAll(t, from, to)
			}
			env[k] = t
		}
		out["environment"] = env
	}
	if v := c.mounts(name, s["volumes"]); len(v) > 0 {
		out["volumes"] = v
	}
	switch d := s["depends_on"].(type) {
	case []any:
		out["depends_on"] = d
	case map[string]any:
		out["depends_on"] = d
	}
	for k := range s {
		if !slices.Contains(seen, k) && !slices.Contains(keptKeys, k) {
			c.note("lost", name, "the setting %s is not part of the app format", clip(k))
		}
	}
	return out
}

// port publishes a container port through a variable.
func (c *converter) port(service string, target int, protocol, published string, web bool) string {
	name := "PORT_" + strconv.Itoa(target)
	if web {
		name = "HTTP_PORT"
	}
	if protocol == "udp" {
		name += "_UDP"
	}
	if n, err := strconv.Atoi(published); err != nil || n < 1 || n > 65535 {
		published = strconv.Itoa(target)
	}
	label := "Port " + strconv.Itoa(target)
	if web {
		label = "Web Port"
	}
	c.add(Variable{Name: name, Label: label, Type: "port", Default: published, Required: true})
	s := "${" + name + "}:" + strconv.Itoa(target)
	if protocol == "udp" {
		s += "/udp"
	}
	if web && c.m.Web == nil {
		c.m.Web = &Web{Service: service, Port: target, PortVariable: name}
	}
	return s
}

// ports converts published ports; web is the container or published port
// of the app's page, or empty for the first one.
func (c *converter) ports(service string, v any, web string, main bool) []any {
	out := []any{}
	for _, e := range asList(v) {
		var target, published, protocol string
		if m := asMap(e); m != nil {
			target, published, protocol = asText(m["target"]), asText(m["published"]), asText(m["protocol"])
			if target == "" {
				target, published = asText(m["containerPort"]), asText(m["hostPort"])
			}
		} else {
			s := c.shell(asText(e))
			s, protocol, _ = strings.Cut(s, "/")
			parts := strings.Split(s, ":")
			target = parts[len(parts)-1]
			if len(parts) > 1 {
				published = parts[len(parts)-2]
			}
		}
		published = c.shell(published)
		n, err := strconv.Atoi(target)
		if err != nil || n < 1 || n > 65535 {
			c.note("lost", service, "port %s is a range or not a number; publish single ports", clip(target))
			continue
		}
		isWeb := main && c.m.Web == nil && protocol != "udp" && (web == "" || web == published || web == target)
		out = append(out, c.port(service, n, protocol, published, isWeb))
	}
	return out
}

// shell takes a reference's fallback, for ports, which become variables.
func (c *converter) shell(s string) string {
	return shellRef.ReplaceAllStringFunc(s, func(ref string) string {
		if f := fallback.FindStringSubmatch(ref); f != nil {
			return f[1]
		}
		return ""
	})
}

// finish writes the manifest and checks it.
func (c *converter) finish() (Imported, error) {
	m := &c.m
	m.SchemaVersion, m.ID = SchemaVersion, slug(m.ID, 48)
	m.Name, m.Summary = line(m.Name, 80), line(m.Summary, 200)
	m.Description, m.Notes = paragraph(m.Description, 4000), paragraph(m.Notes, 4000)
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.Summary == "" {
		m.Summary = m.Name
	}
	if !verPattern.MatchString(m.Version) {
		c.note("changed", "Version", "the definition names none; it is 0 until you set it")
		m.Version = "0"
	}
	if len(m.Categories) == 0 {
		m.Categories = []string{"other"}
	}
	if m.Licence == "" {
		m.Licence = "Not stated"
		c.note("changed", "Licence", "the definition does not say how the app is licensed; look it up before you offer it to others")
	}
	m.Maintainer = "Imported"
	if m.Icon != "" && (link(m.Icon) == "" || !strings.HasPrefix(m.Icon, "https://")) {
		m.Icon = ""
	}
	for v := range c.volumes {
		m.Backup.Volumes = append(m.Backup.Volumes, v)
	}
	slices.Sort(m.Backup.Volumes)
	doc := map[string]any{"services": c.services}
	if len(c.volumes) > 0 {
		doc["volumes"] = c.volumes
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return Imported{}, err
	}
	m.Compose = string(b)
	// Variables nothing uses any more would only confuse the form.
	m.Variables = slices.DeleteFunc(m.Variables, func(v Variable) bool {
		used := strings.Contains(m.Compose, "${"+v.Name+"}")
		if !used {
			c.note("lost", v.Label, "the converted Compose file does not use this setting")
		}
		return !used
	})
	m.normalise()
	raw, err := yaml.Marshal(m)
	if err != nil {
		return Imported{}, err
	}
	out := Imported{ID: m.ID, Name: m.Name, Manifest: string(raw), Report: c.report, Problems: []Problem{}}
	if out.Report == nil {
		out.Report = []ReportItem{}
	}
	if _, err := Parse(raw); err != nil {
		var p Problems
		if errors.As(err, &p) {
			out.Problems = p
		} else {
			out.Problems = []Problem{{"manifest", err.Error()}}
		}
	}
	return out, nil
}

// decode reads a definition into plain values; JSON is YAML too.
func decode(what, s string) (map[string]any, error) {
	var out map[string]any
	if strings.TrimSpace(s) == "" {
		return nil, fmt.Errorf("Add the app's %s", what)
	}
	if err := yaml.Unmarshal([]byte(s), &out); err != nil || out == nil {
		return nil, fmt.Errorf("The %s could not be read", what)
	}
	return out, nil
}

func (c *converter) categories(list ...string) {
	known := map[string]string{"data": "files", "storage": "files", "cloud": "files", "backup": "files", "photography": "photos", "media": "media", "entertainment": "media", "music": "music", "books": "books",
		"developer": "development", "development": "development", "devops": "development", "productivity": "documents", "documents": "documents", "utilities": "other", "security": "security", "privacy": "security",
		"automation": "automation", "home": "home", "home-automation": "home", "social": "chat", "chat": "chat", "networking": "other", "network": "other", "cms": "website", "blog": "website", "wordpress": "website",
		"finance": "finance", "database": "database", "monitoring": "monitoring", "files": "files"}
	for _, s := range list {
		if to := known[slug(s, 40)]; to != "" && !slices.Contains(c.m.Categories, to) && len(c.m.Categories) < 5 {
			c.m.Categories = append(c.m.Categories, to)
		}
	}
}

func fromPortainer(main string) ([]Imported, []Skipped, error) {
	var doc struct {
		Templates []map[string]any `json:"templates"`
	}
	if json.Unmarshal([]byte(main), &doc) != nil || len(doc.Templates) == 0 {
		return nil, nil, errors.New("Not a template list: expected JSON with a version and templates")
	}
	if len(doc.Templates) > MaxApps {
		return nil, nil, fmt.Errorf("Import at most %d templates at once", MaxApps)
	}
	out, skipped, seen := []Imported{}, []Skipped{}, map[string]bool{}
	for _, t := range doc.Templates {
		title := asText(t["title"])
		if title == "" {
			title = asText(t["name"])
		}
		id := slug(title, 48)
		if asText(t["type"]) != "1" || asText(t["image"]) == "" {
			skipped = append(skipped, Skipped{id, "This is a stack whose Compose file is in a Git repository; import that file as a Stack"})
			continue
		}
		if seen[id] {
			skipped = append(skipped, Skipped{id, "The list has this name twice"})
			continue
		}
		seen[id] = true
		c := newConverter()
		c.m.ID, c.m.Name, c.m.Summary, c.m.Notes = id, title, asText(t["description"]), stripTags(asText(t["note"]))
		c.m.Icon = asText(t["logo"])
		for _, k := range asList(t["categories"]) {
			c.categories(asText(k))
		}
		s := map[string]any{"image": t["image"]}
		for _, k := range []string{"command", "privileged", "hostname"} {
			if v := t[k]; v != nil && v != false {
				s[k] = v
			}
		}
		if r := asText(t["restart_policy"]); r != "" {
			s["restart"] = r
		}
		if n := asText(t["network"]); n == "host" {
			s["network_mode"] = "host"
		}
		env := map[string]any{}
		for _, e := range asList(t["env"]) {
			x := asMap(e)
			name := asText(x["name"])
			if !envName.MatchString(name) {
				continue
			}
			v := Variable{Name: varName(name), Label: line(asText(x["label"]), 100), Description: line(asText(x["description"]), 500), Type: "text", Default: line(asText(x["default"]), 1000)}
			for _, o := range asList(x["select"]) {
				y := asMap(o)
				v.Type = "select"
				v.Options = append(v.Options, Option{Value: line(asText(y["value"]), 200), Label: line(asText(y["text"]), 200)})
				if y["default"] == true {
					v.Default = line(asText(y["value"]), 200)
				}
			}
			if x["preset"] == true && !secretish.MatchString(name) {
				env[name] = v.Default
				continue
			}
			if v.Type == "text" && secretish.MatchString(name) {
				v.Type, v.Default, v.Generate = "secret", "", 24
			}
			env[name] = c.add(v)
		}
		if len(env) > 0 {
			s["environment"] = env
		}
		mounts := []any{}
		for i, e := range asList(t["volumes"]) {
			x := asMap(e)
			from := asText(x["bind"])
			if from == "" {
				from = "data" + strconv.Itoa(i+1)
			}
			mounts = append(mounts, map[string]any{"source": from, "target": x["container"], "read_only": x["readonly"]})
		}
		s["volumes"] = mounts
		ports := []any{}
		for _, p := range asList(t["ports"]) {
			// A port alone is the container's, published anywhere.
			ports = append(ports, p)
		}
		svc := c.service("app", s)
		if p := c.ports("app", ports, "", true); len(p) > 0 && svc["network_mode"] == nil {
			svc["ports"] = p
		}
		c.services["app"] = svc
		i, err := c.finish()
		if err != nil {
			skipped = append(skipped, Skipped{id, err.Error()})
			continue
		}
		out = append(out, i)
	}
	return out, skipped, nil
}

var tags = regexp.MustCompile(`<[^>]*>`)

func stripTags(s string) string { return tags.ReplaceAllString(s, "") }

// serviceNames maps the definition's service names to valid ones.
func serviceNames(services map[string]any) ([]string, map[string]string) {
	names, to := []string{}, map[string]string{}
	for k := range services {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		to[k] = k
		if !servicePattern.MatchString(k) {
			to[k] = slug(k, 40)
		}
	}
	return names, to
}

func (c *converter) dependencies(s map[string]any, to map[string]string) {
	switch d := s["depends_on"].(type) {
	case []any:
		out := []any{}
		for _, x := range d {
			if n, ok := to[asText(x)]; ok {
				out = append(out, n)
			}
		}
		s["depends_on"] = out
	case map[string]any:
		out := map[string]any{}
		for k, v := range d {
			if n, ok := to[k]; ok {
				out[n] = v
			}
		}
		s["depends_on"] = out
	}
	if v := s["depends_on"]; v != nil && (len(asList(v)) == 0 && len(asMap(v)) == 0) {
		delete(s, "depends_on")
	}
}

func fromCasaOS(main string) (Imported, error) {
	doc, err := decode("docker-compose.yml", main)
	if err != nil {
		return Imported{}, err
	}
	x := asMap(doc["x-casaos"])
	services := asMap(doc["services"])
	if len(services) == 0 || x == nil {
		return Imported{}, errors.New("Not a CasaOS app: expected a Compose file with services and x-casaos")
	}
	c := newConverter()
	name := asText(doc["name"])
	c.m.ID, c.m.Name = name, english(x["title"])
	c.m.Summary, c.m.Description = english(x["tagline"]), english(x["description"])
	c.m.Version, c.m.Icon = asText(x["version"]), asText(x["icon"])
	c.m.Links = Links{Website: link(asText(x["website"])), Source: link(asText(x["repo"])), Docs: link(asText(x["docs"]))}
	c.m.Notes = english(asMap(x["tips"])["before_install"])
	c.categories(asText(x["category"]))
	c.data = []string{"/DATA/AppData/" + name, "/DATA/AppData/$AppID", "/DATA/AppData/${AppID}"}
	c.names["AppID"], c.names["PUID"], c.names["PGID"], c.names["TZ"] = "${APP_NAME}", "1000", "1000", "UTC"
	names, to := serviceNames(services)
	mainService := asText(x["main"])
	if len(names) == 1 {
		mainService = names[0]
	}
	for _, k := range names {
		s := asMap(services[k])
		if c.m.Version == "" && k == mainService {
			c.m.Version = tagVersion(asText(s["image"]))
		}
		c.dependencies(s, to)
		svc := c.service(to[k], s)
		if svc["network_mode"] == nil {
			if p := c.ports(to[k], s["ports"], c.shell(asText(x["port_map"])), k == mainService); len(p) > 0 {
				svc["ports"] = p
			}
		}
		c.services[to[k]] = svc
	}
	if p := asText(x["index"]); c.m.Web != nil && strings.HasPrefix(p, "/") {
		c.m.Web.Path = p
	}
	return c.finish()
}

func tagVersion(image string) string {
	image, _, _ = strings.Cut(image, "@")
	last := image[strings.LastIndex(image, "/")+1:]
	if _, tag, ok := strings.Cut(last, ":"); ok && strings.ContainsAny(tag, "0123456789") {
		return strings.TrimPrefix(tag, "v")
	}
	return ""
}

func fromRuntipi(main, compose string) (Imported, error) {
	info, err := decode("config.json", main)
	if err != nil {
		return Imported{}, err
	}
	doc, err := decode("docker-compose.json", compose)
	if err != nil {
		return Imported{}, err
	}
	list := asList(doc["services"])
	if len(list) == 0 || info["id"] == nil {
		return Imported{}, errors.New("Not a Runtipi app: expected its config.json and docker-compose.json")
	}
	c := newConverter()
	c.m.ID, c.m.Name, c.m.Version = asText(info["id"]), asText(info["name"]), strings.TrimPrefix(asText(info["version"]), "v")
	c.m.Summary, c.m.Description = asText(info["short_desc"]), asText(info["description"])
	c.m.Links = Links{Website: link(asText(info["website"])), Source: link(asText(info["source"]))}
	for _, k := range asList(info["categories"]) {
		c.categories(asText(k))
	}
	c.data = []string{"${APP_DATA_DIR}"}
	c.names["APP_DOMAIN"], c.names["APP_HOST"], c.names["APP_ID"], c.names["TZ"] = "${APP_HOST}", "${APP_HOST}", "${APP_NAME}", "UTC"
	for _, f := range asList(info["form_fields"]) {
		x := asMap(f)
		name := asText(x["env_variable"])
		if name == "" {
			continue
		}
		v := Variable{Name: varName(name), Label: line(asText(x["label"]), 100), Description: line(asText(x["hint"]), 500), Type: "text", Default: line(asText(x["default"]), 1000), Required: x["required"] == true}
		switch asText(x["type"]) {
		case "password":
			v.Type, v.Default = "secret", ""
		case "random":
			v.Type, v.Default, v.Generate = "secret", "", 32
		case "number":
			v.Type = "number"
		case "boolean":
			v.Type = "boolean"
			if v.Default == "" {
				v.Default = "false"
			}
		}
		if secretish.MatchString(v.Name) && v.Type == "text" {
			v.Type, v.Default = "secret", ""
		}
		for _, o := range asList(x["options"]) {
			y := asMap(o)
			v.Type = "select"
			v.Options = append(v.Options, Option{Value: asText(y["value"]), Label: asText(y["label"])})
		}
		c.add(v)
		c.note("kept", "Settings", "%s is asked at install", v.Label)
	}
	services := map[string]any{}
	for _, s := range list {
		services[asText(asMap(s)["name"])] = s
	}
	_, to := serviceNames(services)
	camel := map[string]string{"dependsOn": "depends_on", "healthCheck": "healthcheck", "workingDir": "working_dir", "shmSize": "shm_size", "capAdd": "cap_add", "capDrop": "cap_drop", "networkMode": "network_mode", "securityOpt": "security_opt", "stopSignal": "stop_signal", "stopGracePeriod": "stop_grace_period", "readOnly": "read_only", "stdinOpen": "stdin_open", "extraHosts": "extra_hosts"}
	for _, e := range list {
		s := asMap(e)
		name := asText(s["name"])
		isMain := s["isMain"] == true || len(list) == 1
		internal := asText(s["internalPort"])
		added := s["addPorts"]
		for _, k := range []string{"name", "isMain", "internalPort", "addPorts", "addToMainNetwork"} {
			delete(s, k)
		}
		for from, k := range camel {
			if v, ok := s[from]; ok {
				s[k] = v
				delete(s, from)
			}
		}
		if h := asMap(s["healthcheck"]); h != nil && h["startPeriod"] != nil {
			h["start_period"] = h["startPeriod"]
			delete(h, "startPeriod")
		}
		c.dependencies(s, to)
		svc := c.service(to[name], s)
		ports := []any{}
		if n, err := strconv.Atoi(internal); err == nil && isMain {
			ports = append(ports, c.port(to[name], n, "tcp", asText(info["port"]), true))
		}
		ports = append(ports, c.ports(to[name], added, "", false)...)
		if len(ports) > 0 && svc["network_mode"] == nil {
			svc["ports"] = ports
		}
		c.services[to[name]] = svc
	}
	return c.finish()
}

func fromUmbrel(main, compose string) (Imported, error) {
	info, err := decode("umbrel-app.yml", main)
	if err != nil {
		return Imported{}, err
	}
	doc, err := decode("docker-compose.yml", compose)
	if err != nil {
		return Imported{}, err
	}
	services := asMap(doc["services"])
	if len(services) == 0 || info["manifestVersion"] == nil {
		return Imported{}, errors.New("Not an Umbrel app: expected its umbrel-app.yml and docker-compose.yml")
	}
	c := newConverter()
	id := asText(info["id"])
	c.m.ID, c.m.Name, c.m.Version = id, asText(info["name"]), strings.TrimPrefix(asText(info["version"]), "v")
	c.m.Summary, c.m.Description = asText(info["tagline"]), asText(info["description"])
	c.m.Links = Links{Website: link(asText(info["website"])), Source: link(asText(info["repo"])), Docs: link(asText(info["support"]))}
	c.m.Icon = asText(info["icon"])
	c.categories(asText(info["category"]))
	if u := asText(info["defaultUsername"]); u != "" {
		c.m.Notes = "Sign in for the first time as " + u + "."
	}
	for _, d := range asList(info["dependencies"]) {
		c.note("lost", "Requires", "it used the app %s on the other platform; point its settings at your own", clip(asText(d)))
	}
	c.data = []string{"${APP_DATA_DIR}"}
	c.names["APP_DOMAIN"], c.names["DEVICE_DOMAIN_NAME"], c.names["DEVICE_HOSTNAME"], c.names["TZ"] = "${APP_HOST}", "${APP_HOST}", "${APP_HOST}", "UTC"
	// The platform's proxy in front of the app names its service and port.
	webService, webPort := "", 0
	if p := asMap(services["app_proxy"]); p != nil {
		env := map[string]string{}
		if m := asMap(p["environment"]); m != nil {
			for k, v := range m {
				env[k] = asText(v)
			}
		}
		for _, e := range asList(p["environment"]) {
			k, v, _ := strings.Cut(asText(e), "=")
			env[k] = v
		}
		webService = strings.TrimSuffix(strings.TrimPrefix(env["APP_HOST"], id+"_"), "_1")
		webPort, _ = strconv.Atoi(env["APP_PORT"])
		delete(services, "app_proxy")
		c.note("changed", "Sign-In", "the other platform asked for its password before the app; route it through a proxy that does, or rely on the app's own sign-in")
	}
	names, to := serviceNames(services)
	for _, k := range names {
		c.rename[id+"_"+k+"_1"] = to[k]
	}
	for _, k := range names {
		s := asMap(services[k])
		c.dependencies(s, to)
		if strings.Contains(asText(s["entrypoint"]), "umbrel-migration-hook") {
			delete(s, "entrypoint")
			c.note("lost", to[k], "a start script of the other platform was left out")
		}
		svc := c.service(to[k], s)
		ports := []any{}
		if k == webService && webPort > 0 {
			ports = append(ports, c.port(to[k], webPort, "tcp", asText(info["port"]), true))
		}
		ports = append(ports, c.ports(to[k], s["ports"], "", webService == "")...)
		if len(ports) > 0 && svc["network_mode"] == nil {
			svc["ports"] = ports
		}
		c.services[to[k]] = svc
	}
	return c.finish()
}
