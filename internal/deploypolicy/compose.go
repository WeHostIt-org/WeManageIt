package deploypolicy

import (
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Limits on what one check reads, so a file cannot be made to grow without
// end through aliases.
const (
	maxNodes = 200_000
	maxDepth = 64
	maxFiles = 32
)

// Source is a deployment as Compose would read it.
type Source struct {
	// Files are the Compose files in order, later ones over earlier ones.
	Files []string
	// Variables are what is known to fill in ${NAME}. A variable that is
	// not here is unknown, and a rule that needs it counts as broken.
	Variables map[string]string
	// Partial says other values may be set where the file runs (env files
	// on the server): a default in ${NAME:-default} is then not trusted.
	Partial bool
	// Services limits the check to these services; empty is all of them.
	Services []string
	// Missing says, in words, what of the deployment is not in Files.
	Missing []string
	// Swarm says docker stack deploy reads the files, not Compose.
	Swarm bool
}

// EnvFile reads KEY=value lines.
func EnvFile(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) > 1 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return out
}

// value is a scalar: its text as written, and with variables filled in.
// missing names the variable that kept it from being known.
type value struct {
	raw, text, missing string
	null               bool
}

// merge directives a file can put on a value.
type directive struct {
	kind string // reset or override
	v    any
}

type reader struct {
	src   Source
	nodes int
}

var errTooLarge = errors.New("The Compose file is too large to check")

// tree turns a YAML node into maps, lists and values, following aliases and
// merge keys and filling in variables.
func (r *reader) tree(n *yaml.Node, depth int) (any, error) {
	r.nodes++
	if r.nodes > maxNodes || depth > maxDepth {
		return nil, errTooLarge
	}
	switch n.Tag {
	case "!reset":
		return directive{kind: "reset"}, nil
	case "!override":
		c := *n
		c.Tag = ""
		v, err := r.tree(&c, depth+1)
		return directive{kind: "override", v: v}, err
	}
	switch n.Kind {
	case yaml.AliasNode:
		return r.tree(n.Alias, depth+1)
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			return value{null: true}, nil
		}
		text, missing := r.fill(n.Value)
		return value{raw: n.Value, text: text, missing: missing}, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := r.tree(c, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		out := map[string]any{}
		merged := []any{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			v, err := r.tree(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			if k.Kind == yaml.ScalarNode && k.Value == "<<" && k.Style == 0 {
				if list, ok := v.([]any); ok {
					merged = append(merged, list...)
				} else {
					merged = append(merged, v)
				}
				continue
			}
			key := k.Value
			if k.Kind == yaml.AliasNode {
				key = k.Alias.Value
			}
			out[key] = v
		}
		for _, m := range merged {
			if mm, ok := m.(map[string]any); ok {
				for k, v := range mm {
					if _, own := out[k]; !own {
						out[k] = v
					}
				}
			}
		}
		return out, nil
	}
	return nil, nil
}

func nameByte(c byte, first bool) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || !first && c >= '0' && c <= '9'
}

// fill replaces variables the way Compose does: $NAME, ${NAME} and the
// :- - :+ + :? ? forms, $$ being a dollar sign. It returns the first
// variable whose value is not known.
func (r *reader) fill(s string) (string, string) { return r.fillAt(s, 0) }

func (r *reader) fillAt(s string, depth int) (string, string) {
	if !strings.Contains(s, "$") {
		return s, ""
	}
	if depth > 8 {
		return s, "nested variables"
	}
	var b strings.Builder
	missing := ""
	note := func(m string) {
		if missing == "" {
			missing = m
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch {
		case s[i+1] == '$':
			b.WriteByte('$')
			i++
		case s[i+1] == '{':
			end, open := -1, 0
			for j := i + 2; j < len(s); j++ {
				if s[j] == '{' {
					open++
				} else if s[j] == '}' {
					if open == 0 {
						end = j
						break
					}
					open--
				}
			}
			if end < 0 {
				b.WriteString(s[i:])
				return b.String(), missing
			}
			text, m := r.expand(s[i+2:end], depth)
			b.WriteString(text)
			note(m)
			i = end
		case nameByte(s[i+1], true):
			j := i + 1
			for j < len(s) && nameByte(s[j], false) {
				j++
			}
			text, m := r.expand(s[i+1:j], depth)
			b.WriteString(text)
			note(m)
			i = j - 1
		default:
			b.WriteByte('$')
		}
	}
	return b.String(), missing
}

// expand is the inside of ${…}.
func (r *reader) expand(s string, depth int) (string, string) {
	j := 0
	for j < len(s) && nameByte(s[j], j == 0) {
		j++
	}
	name, rest := s[:j], s[j:]
	v, set := r.src.Variables[name]
	colon := strings.HasPrefix(rest, ":")
	rest = strings.TrimPrefix(rest, ":")
	op, arg := byte(0), ""
	if rest != "" {
		op, arg = rest[0], rest[1:]
	}
	has := set && (!colon || v != "")
	switch op {
	case '-':
		if has {
			return v, ""
		}
		if !set && r.src.Partial {
			return "", name
		}
		return r.fillAt(arg, depth+1)
	case '+':
		if has {
			return r.fillAt(arg, depth+1)
		}
		if !set {
			return "", name
		}
		return "", ""
	}
	if !set {
		return "", name
	}
	return v, ""
}

// replaced are the service settings a later file replaces instead of adding
// to.
var replaced = map[string]bool{"command": true, "entrypoint": true}

// overlay puts a later file's value over an earlier one, as Compose merges:
// mappings by key, lists one after the other, everything else replaced.
func overlay(base, over any, key string) any {
	switch o := over.(type) {
	case directive:
		if o.kind == "reset" {
			return nil
		}
		return o.v
	case map[string]any:
		if b, ok := pairsOf(base, key); ok {
			out := map[string]any{}
			for k, v := range b {
				out[k] = v
			}
			for k, v := range o {
				if merged := overlay(out[k], v, k); merged == nil {
					delete(out, k)
				} else {
					out[k] = merged
				}
			}
			return out
		}
		return plainTree(o)
	case []any:
		if b, ok := base.(map[string]any); ok {
			if m, ok := pairsOf(o, key); ok {
				return overlay(b, m, key)
			}
		}
		if b, ok := base.([]any); ok && !replaced[key] {
			return append(slices.Clone(b), o...)
		}
		return o
	}
	return over
}

// plainTree drops the merge directives of a value nothing lies under.
func plainTree(v any) any {
	switch t := v.(type) {
	case directive:
		if t.kind == "reset" {
			return nil
		}
		return plainTree(t.v)
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			if x = plainTree(x); x != nil {
				out[k] = x
			}
		}
		return out
	}
	return v
}

// pairsOf reads a mapping, also where Compose takes a list for it: labels
// as KEY=value, and networks, configs and the like as names.
func pairsOf(v any, key string) (map[string]any, bool) {
	switch t := v.(type) {
	case map[string]any:
		return t, true
	case []any:
		switch key {
		case "labels", "networks", "sysctls", "extra_hosts":
		default:
			return nil, false
		}
		out := map[string]any{}
		for _, x := range t {
			s, ok := x.(value)
			if !ok {
				return nil, false
			}
			k, val, _ := strings.Cut(s.text, "=")
			out[k] = value{raw: val, text: val, missing: s.missing}
		}
		return out, true
	}
	return nil, false
}

func (r *reader) documents() (map[string]any, []string, error) {
	missing := slices.Clone(r.src.Missing)
	if len(r.src.Files) > maxFiles {
		return nil, nil, errTooLarge
	}
	var doc any = map[string]any{}
	for _, f := range r.src.Files {
		dec := yaml.NewDecoder(strings.NewReader(f))
		for {
			var n yaml.Node
			err := dec.Decode(&n)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, nil, fmt.Errorf("The Compose file is not valid YAML: %w", err)
			}
			if n.Kind != yaml.DocumentNode || len(n.Content) == 0 {
				continue
			}
			t, err := r.tree(n.Content[0], 0)
			if err != nil {
				return nil, nil, err
			}
			if v, ok := t.(value); ok && v.null {
				continue
			}
			if _, ok := t.(map[string]any); !ok {
				return nil, nil, errors.New("A Compose file is a mapping with services")
			}
			doc = overlay(doc, t, "")
		}
	}
	m, _ := doc.(map[string]any)
	if m["include"] != nil {
		missing = append(missing, "it includes other files")
	}
	return m, missing, nil
}

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func list(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case value:
		if !t.null {
			return []any{t}
		}
	}
	return nil
}
func scalar(v any) value {
	s, ok := v.(value)
	if !ok {
		return value{null: true}
	}
	return s
}

// extended is a service with what it takes from others of the same file.
func extended(services map[string]any, name string, seen []string, missing *[]string) map[string]any {
	svc := object(services[name])
	ext := svc["extends"]
	if ext == nil || slices.Contains(seen, name) || len(seen) > 16 {
		return svc
	}
	from := scalar(ext)
	if m := object(ext); m != nil {
		if m["file"] != nil {
			*missing = append(*missing, "service "+name+" extends one from another file")
			return svc
		}
		from = scalar(m["service"])
	}
	base := extended(services, from.text, append(seen, name), missing)
	if base == nil {
		*missing = append(*missing, "service "+name+" extends one that is not in the file")
		return svc
	}
	own := map[string]any{}
	for k, v := range svc {
		if k != "extends" {
			own[k] = v
		}
	}
	base = object(plainTree(base))
	out := map[string]any{}
	for k, v := range base {
		if k != "extends" && k != "depends_on" {
			out[k] = v
		}
	}
	return object(overlay(out, own, ""))
}

// FromCompose reads the services a deployment would run. The second result
// says what of it could not be read.
func FromCompose(src Source) ([]Item, []string, error) {
	r := &reader{src: src}
	doc, missing, err := r.documents()
	if err != nil {
		return nil, nil, err
	}
	services := object(doc["services"])
	names := make([]string, 0, len(services))
	for n := range services {
		if len(src.Services) == 0 || slices.Contains(src.Services, n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := make([]Item, 0, len(names))
	for _, n := range names {
		svc := extended(services, n, nil, &missing)
		it := composeItem(n, svc, doc)
		if src.Swarm {
			swarmItem(&it, svc)
		}
		out = append(out, it)
	}
	return out, missing, nil
}

func truth(v any) fact {
	s := scalar(v)
	if s.missing != "" {
		return fact{missing: s.missing}
	}
	switch strings.ToLower(s.text) {
	case "true", "yes", "on", "y", "1":
		return fact{is: true}
	}
	return fact{}
}

func is(v any, want string) fact {
	s := scalar(v)
	if s.missing != "" {
		return fact{missing: s.missing}
	}
	return fact{is: strings.EqualFold(strings.TrimSpace(s.text), want)}
}

// limited reports a limit above zero.
func limited(vs ...any) fact {
	out := fact{}
	for _, v := range vs {
		s := scalar(v)
		if s.missing != "" {
			out.missing = s.missing
			continue
		}
		if t := strings.TrimSpace(s.text); !s.null && t != "" && !strings.HasPrefix(t, "-") && strings.ContainsAny(t, "123456789") {
			return fact{is: true}
		}
	}
	return out
}

func composeItem(name string, svc, doc map[string]any) Item {
	it := Item{Name: name, Image: scalar(svc["image"]), Built: svc["build"] != nil, Labels: map[string]value{}, Kind: "service"}
	it.Privileged = truth(svc["privileged"])
	mode := scalar(svc["network_mode"])
	it.HostNetwork = is(svc["network_mode"], "host")
	for _, ns := range []string{"pid", "ipc", "uts", "userns_mode", "cgroup"} {
		f := is(svc[ns], "host")
		if f.is || f.missing != "" {
			it.HostNamespaces = append(it.HostNamespaces, named{strings.TrimSuffix(ns, "_mode"), f})
		}
	}
	limits := object(object(object(svc["deploy"])["resources"])["limits"])
	it.Memory = limited(svc["mem_limit"], limits["memory"])
	it.CPU = limited(svc["cpus"], svc["cpu_quota"], limits["cpus"])
	if h := object(svc["healthcheck"]); h != nil {
		off := truth(h["disable"])
		test := list(h["test"])
		it.Health = fact{is: !off.is && len(test) > 0 && !strings.EqualFold(scalar(test[0]).text, "none"), missing: off.missing}
	}
	labels, _ := pairsOf(svc["labels"], "labels")
	for k, v := range labels {
		it.Labels[k] = scalar(v)
	}
	volumes := object(doc["volumes"])
	for _, v := range list(svc["volumes"]) {
		it.mount(composeMount(v, volumes))
	}
	if truth(svc["use_api_socket"]).is {
		it.mount(value{raw: "use_api_socket", text: "/var/run/docker.sock"}, true)
	}
	for _, kind := range []string{"secrets", "configs"} {
		top := object(doc[kind])
		for _, v := range list(svc[kind]) {
			ref := scalar(v)
			if m := object(v); m != nil {
				ref = scalar(m["source"])
			}
			if f := scalar(object(top[ref.text])["file"]); !f.null {
				it.mount(f, true)
			}
		}
	}
	for _, v := range list(svc["cap_add"]) {
		it.Caps = append(it.Caps, scalar(v))
	}
	it.Devices = len(list(svc["devices"])) > 0 || len(list(svc["device_cgroup_rules"])) > 0 || svc["gpus"] != nil ||
		len(list(object(object(object(svc["deploy"])["resources"])["reservations"])["devices"])) > 0
	it.Restart = scalar(svc["restart"])
	if it.Restart.null {
		switch c := scalar(object(object(svc["deploy"])["restart_policy"])["condition"]); c.text {
		case "any":
			it.Restart = value{raw: "any", text: "always"}
		case "on-failure":
			it.Restart = c
		default:
			it.Restart = value{text: "no", missing: c.missing}
		}
	}
	for _, v := range list(svc["ports"]) {
		it.ports(v)
	}
	// A project's own networks are its own; a network that is external, or
	// that has a name of its own, is shared.
	top := object(doc["networks"])
	joined, ok := pairsOf(svc["networks"], "networks")
	if !ok && mode.null {
		joined = map[string]any{"default": value{null: true}}
	}
	for n := range joined {
		def := object(top[n])
		ext := truth(def["external"])
		own := scalar(def["name"])
		if m := object(def["external"]); m != nil {
			ext, own = fact{is: true}, scalar(m["name"])
		}
		if ext.is || ext.missing != "" || !own.null {
			if own.null {
				own = value{raw: n, text: n, missing: ext.missing}
			}
			it.Networks = append(it.Networks, own)
		}
	}
	switch m := strings.TrimSpace(mode.text); {
	case mode.null || m == "none" || m == "host" || m == "bridge" || m == "default" || strings.HasPrefix(m, "service:"):
	default:
		it.Networks = append(it.Networks, mode)
	}
	sort.Slice(it.Networks, func(i, j int) bool { return it.Networks[i].raw < it.Networks[j].raw })
	return it
}

// composeMount is a volume's host path, when it has one: a bind mount, or a
// named volume that is bound to a folder of the server.
func composeMount(v any, volumes map[string]any) (value, bool) {
	name := value{null: true}
	if m := object(v); m != nil {
		src := scalar(m["source"])
		if src.null {
			src = scalar(m["src"])
		}
		switch t := scalar(m["type"]); {
		case t.text == "bind" || t.missing != "":
			return src, !src.null
		case t.text == "volume" || t.null:
			name = src
		default:
			return value{}, false
		}
	} else {
		s := scalar(v)
		if s.missing != "" && s.raw != "" {
			// The host side of the raw text decides, before the first
			// separator outside ${…}. Without one the variable may hold
			// the whole mount.
			if !strings.Contains(hostSide(s.raw), "$") {
				s.text, s.missing = s.raw, ""
			} else {
				return value{raw: hostSide(s.raw), missing: s.missing}, true
			}
		}
		src, _, ok := strings.Cut(s.text, ":")
		if !ok {
			return value{}, false
		}
		if strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") {
			return value{raw: hostSide(s.raw), text: src}, true
		}
		name = value{raw: src, text: src}
	}
	opts := object(object(volumes[name.text])["driver_opts"])
	if dev := scalar(opts["device"]); !dev.null && (dev.missing != "" || strings.HasPrefix(dev.text, "/")) {
		return dev, true
	}
	return value{}, false
}

// hostSide is the text before the first colon that is not inside ${…}.
func hostSide(s string) string {
	open := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			open++
		case '}':
			open--
		case ':':
			if open <= 0 {
				return s[:i]
			}
		}
	}
	return s
}

// hostPath is a path of the server in one form. /var/run is /run on every
// common system, so both name the same place.
func hostPath(p string) string {
	p = path.Clean(p)
	if p == "/var/run" || strings.HasPrefix(p, "/var/run/") {
		p = strings.TrimPrefix(p, "/var")
	}
	return p
}
