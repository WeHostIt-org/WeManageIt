package compliance

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/environments"
)

// Masked stands for a value that Core keeps hidden or does not have, as in
// a deploy's kept configuration (stacks.Masked). What it is part of is not
// compared: not knowing a value is not drift.
const Masked = "••••••"

func unknown(v any) bool { return strings.Contains(fmt.Sprint(v), Masked) }

func asStrings(v any) []string {
	out := []string{}
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
	case []string:
		out = append(out, t...)
	}
	return out
}

// declared is what a Stack's Compose files say it runs.
type declared struct {
	services map[string]map[string]any
	// partial says that more services may be declared in files Core did not
	// read (include).
	partial bool
}

var composeVariable = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// declaredServices reads the services a Stack should run: the configuration
// its last deploy rendered, or its Compose files merged and their variables
// filled in the way Compose does.
func declaredServices(s SavedStack) (declared, error) {
	env := map[string]string{}
	for k, v := range s.Env {
		env[k] = v
	}
	fromFiles := declared{services: map[string]map[string]any{}}
	for _, f := range append([]string{s.Definition}, s.Overrides...) {
		if s.OpenEnv {
			for _, m := range composeVariable.FindAllStringSubmatch(f, -1) {
				if _, known := env[m[1]]; !known {
					env[m[1]] = Masked
				}
			}
		}
		if err := fromFiles.add(f, env); err != nil && s.Rendered == "" {
			return fromFiles, err
		}
	}
	if s.Rendered == "" {
		return fromFiles, nil
	}
	rendered := declared{services: map[string]map[string]any{}, partial: fromFiles.partial}
	if err := rendered.add(s.Rendered, nil); err != nil {
		return rendered, err
	}
	// Compose leaves out the services of profiles that are off; one that
	// runs is declared all the same.
	for name, svc := range fromFiles.services {
		if rendered.services[name] == nil {
			rendered.services[name] = map[string]any{"profiles": svc["profiles"]}
		}
	}
	return rendered, nil
}

// add merges a Compose file over what is there. A nil env leaves variables
// as they are.
func (d *declared) add(file string, env map[string]string) error {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(file), &doc); err != nil {
		return fmt.Errorf("The Compose file is not valid YAML: %w", err)
	}
	if doc["include"] != nil {
		d.partial = true
	}
	list, _ := doc["services"].(map[string]any)
	for name, raw := range list {
		svc, _ := fill(raw, env).(map[string]any)
		into := d.services[name]
		if into == nil {
			into = map[string]any{}
			d.services[name] = into
		}
		for key, v := range svc {
			switch key {
			case "environment":
				v = union(environmentNames(into[key]), environmentNames(v))
			case "ports":
				had, _ := into[key].([]any)
				more, _ := v.([]any)
				v = append(slices.Clone(had), more...)
			}
			into[key] = v
		}
	}
	return nil
}

func union(a, b []string) []string {
	for _, x := range b {
		if !slices.Contains(a, x) {
			a = append(a, x)
		}
	}
	return a
}

// fill replaces the variables in every string.
func fill(v any, env map[string]string) any {
	switch t := v.(type) {
	case string:
		if env != nil {
			return environments.Interpolate(t, env)
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = fill(x, env)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = fill(x, env)
		}
		return out
	}
	return v
}

// environmentNames are the variables a service sets. One named without a
// value is passed on only when the Server has it, so it is left out.
func environmentNames(v any) []string {
	out := []string{}
	switch e := v.(type) {
	case []string:
		return e
	case map[string]any:
		for k, x := range e {
			if x != nil {
				out = append(out, k)
			}
		}
	case []any:
		for _, x := range e {
			if k, _, ok := strings.Cut(fmt.Sprint(x), "="); ok {
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// restartPolicy is a service's restart policy as the engine names it: how
// often on-failure tries again is not part of what an agent reports.
func restartPolicy(svc map[string]any) string {
	if r, ok := svc["restart"].(string); ok && r != "" {
		if !unknown(r) {
			r, _, _ = strings.Cut(r, ":")
		}
		return r
	}
	deploy, _ := svc["deploy"].(map[string]any)
	policy, ok := deploy["restart_policy"].(map[string]any)
	if !ok {
		return "no"
	}
	switch c, _ := policy["condition"].(string); c {
	case "", "any":
		return "always"
	case "none":
		return "no"
	default:
		return c
	}
}

// publishedPorts normalizes a service's ports to "<host port>/<protocol>",
// as an agent reports them. ok is false when one of them is not known. A
// port without a host port gets one from the engine and is not listed.
func publishedPorts(v any) (out []string, ok bool) {
	list, _ := v.([]any)
	for _, raw := range list {
		if unknown(raw) {
			return nil, false
		}
		host, target, proto := "", "", ""
		if long, is := raw.(map[string]any); is {
			text := func(k string) string {
				if long[k] == nil {
					return ""
				}
				return fmt.Sprint(long[k])
			}
			host, target, proto = text("published"), text("target"), text("protocol")
		} else {
			var p string
			p, proto, _ = strings.Cut(fmt.Sprint(raw), "/")
			parts := strings.Split(p, ":")
			target = parts[len(parts)-1]
			if len(parts) >= 2 {
				host = parts[len(parts)-2]
			}
		}
		if proto == "" {
			proto = "tcp"
		}
		if host == "" || host == "0" {
			continue
		}
		for _, port := range hostPorts(host, target) {
			out = append(out, port+"/"+proto)
		}
	}
	return distinct(out), true
}

// hostPorts lists a range of host ports one by one when each has its own
// container port, as Compose does. For a single container port the engine
// keeps the range and picks one.
func hostPorts(host, target string) []string {
	from, to, ok := portRange(host)
	first, last, many := portRange(target)
	if !ok || !many || to-from != last-first || to-from > 65535 {
		return []string{host}
	}
	out := []string{}
	for p := from; p <= to; p++ {
		out = append(out, strconv.Itoa(p))
	}
	return out
}

func portRange(s string) (from, to int, ok bool) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return 0, 0, false
	}
	from, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, false
	}
	to, err = strconv.Atoi(b)
	return from, to, err == nil && from <= to
}

func distinct(list []string) []string {
	list = slices.Clone(list)
	sort.Strings(list)
	return slices.Compact(list)
}

// StackDrift compares a saved stack's services with the containers that
// run them (Compose project and service labels): missing and extra
// services, and per service the image, privileged mode, restart policy,
// declared environment variable names and published ports.
func StackDrift(s SavedStack, containers []map[string]any) ([]DriftItem, error) {
	want, err := declaredServices(s)
	if err != nil {
		return nil, err
	}
	services := want.services
	running := map[string][]map[string]any{}
	for _, c := range containers {
		labels, _ := c["labels"].(map[string]any)
		if fmt.Sprint(labels["com.docker.compose.project"]) != s.Name {
			continue
		}
		// `docker compose run` leaves containers that are no service's.
		if strings.EqualFold(fmt.Sprint(labels["com.docker.compose.oneoff"]), "true") {
			continue
		}
		svc := fmt.Sprint(labels["com.docker.compose.service"])
		running[svc] = append(running[svc], c)
	}
	items := []DriftItem{}
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		svc := services[name]
		if _, profiled := svc["profiles"]; profiled {
			continue
		}
		deploy, _ := svc["deploy"].(map[string]any)
		if fmt.Sprint(deploy["replicas"]) == "0" || fmt.Sprint(svc["scale"]) == "0" {
			continue
		}
		list := running[name]
		if len(list) == 0 {
			items = append(items, DriftItem{Key: "service " + name, Kind: "missing", Desired: "running", Actual: "no container"})
			continue
		}
		if svc["extends"] != nil {
			// The rest of the service is in another file.
			continue
		}
		c := list[0]
		if image, ok := svc["image"].(string); ok && image != "" && !unknown(image) {
			actual := fmt.Sprint(c["image"])
			if normalizeImage(image) != normalizeImage(actual) && !strings.HasPrefix(normalizeImage(actual), normalizeImage(image)+"@") {
				items = append(items, DriftItem{Key: "service " + name + ": image", Kind: "changed", Desired: image, Actual: actual,
					Diff: "- image: " + image + "\n+ image: " + actual})
			}
		}
		wantPriv := strings.EqualFold(fmt.Sprint(svc["privileged"]), "true")
		if got, _ := c["privileged"].(bool); got != wantPriv && !unknown(svc["privileged"]) {
			items = append(items, DriftItem{Key: "service " + name + ": privileged", Kind: "changed", Desired: fmt.Sprint(wantPriv), Actual: fmt.Sprint(got)})
		}
		wantRestart := restartPolicy(svc)
		if got, _, _ := strings.Cut(fmt.Sprint(c["restart"]), ":"); got != "" && got != "<nil>" && got != wantRestart && !unknown(wantRestart) {
			items = append(items, DriftItem{Key: "service " + name + ": restart", Kind: "changed", Desired: wantRestart, Actual: got,
				Diff: "- restart: " + wantRestart + "\n+ restart: " + got})
		}
		envNames := asStrings(c["envNames"])
		declaredEnv := distinct(environmentNames(svc["environment"]))
		missingEnv := []string{}
		for _, k := range declaredEnv {
			if len(envNames) > 0 && !unknown(k) && !slices.Contains(envNames, k) {
				missingEnv = append(missingEnv, k)
			}
		}
		if len(missingEnv) > 0 {
			items = append(items, DriftItem{Key: "service " + name + ": environment", Kind: "changed", Desired: strings.Join(declaredEnv, ","), Actual: "missing " + strings.Join(missingEnv, ",")})
		}
		// A service on the host's network publishes nothing.
		if declaredPorts, known := publishedPorts(svc["ports"]); known && c["publishedPorts"] != nil && fmt.Sprint(svc["network_mode"]) != "host" {
			actualPorts := distinct(asStrings(c["publishedPorts"]))
			if !slices.Equal(declaredPorts, actualPorts) {
				items = append(items, DriftItem{Key: "service " + name + ": ports", Kind: "changed", Desired: strings.Join(declaredPorts, ","), Actual: strings.Join(actualPorts, ",")})
			}
		}
	}
	if want.partial {
		return items, nil
	}
	extra := []string{}
	for svc := range running {
		if _, ok := services[svc]; !ok {
			extra = append(extra, svc)
		}
	}
	sort.Strings(extra)
	for _, svc := range extra {
		items = append(items, DriftItem{Key: "service " + svc, Kind: "extra", Desired: "not declared", Actual: fmt.Sprintf("%d container(s)", len(running[svc]))})
	}
	return items, nil
}
