// Package definitions is the file format of workspace definitions, shared
// by Git synchronization and the wmi CLI:
//
//	actions/<name>.yaml        an Action's settings, with scriptFile
//	actions/<name>.ts          its script (extension by runtime)
//	flows/<name>.yaml          a Flow (OpenFlow definition)
//	apps/<name>/app.yaml       an App's settings
//	apps/<name>/files/...      its source files
//	routes/<name>.yaml         an HTTP route
//	schedules/<name>.yaml      a Schedule
//	triggers/<name>.yaml       an event Trigger
//	variables.yaml             shared variables (secrets by name only)
//	variables.<env>.yaml       values for one environment, over variables.yaml
//
// Each YAML file holds the item's name, its folder and its settings; other
// items are named, never referred to by ID.
package definitions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Item is one workspace definition.
type Item struct {
	Kind   string         `json:"kind"`
	Name   string         `json:"name"`
	Folder string         `json:"folder,omitempty"`
	Spec   map[string]any `json:"spec"`
}

// Variable is a shared variable or secret; secret values are never
// exported (Value is nil).
type Variable struct {
	Name   string  `json:"name"`
	Value  *string `json:"value,omitempty"`
	Secret bool    `json:"secret"`
}

// Bundle is a workspace's definitions.
type Bundle struct {
	Items     []Item     `json:"items"`
	Variables []Variable `json:"variables,omitempty"`
}

// Kinds are the item kinds in the order they are applied, with the spec
// keys each takes.
var Kinds = []string{"action", "flow", "app", "route", "schedule", "trigger"}

// Fields are each kind's spec keys (settings and named references).
var Fields = map[string][]string{
	"action":   {"runtime", "settings", "description", "script", "arguments", "schema", "codebase"},
	"flow":     {"description", "definition"},
	"app":      {"description", "path", "framework", "files", "access", "runAs", "settings", "tables"},
	"route":    {"description", "method", "path", "kind", "mode", "auth", "requestArg", "rawResponse", "timeoutSeconds", "enabled", "action", "flow", "preprocessor"},
	"schedule": {"kind", "expression", "timezone", "runAt", "missedPolicy", "enabled", "args", "primary", "action", "flow", "checkAction", "errorHandler", "recoveryHandler"},
	"trigger":  {"description", "kind", "config", "secret", "argument", "enabled", "action", "flow"},
}

// Hash identifies an item's content.
func (i Item) Hash() string {
	raw, _ := json.Marshal(struct {
		Kind, Name, Folder string
		Spec               map[string]any
	}{i.Kind, i.Name, i.Folder, i.Spec})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Key names an item within a bundle.
func (i Item) Key() string { return i.Kind + "/" + i.Name }

// Text renders an item as YAML, for reading and comparing.
func Text(i Item) string {
	raw, _ := yaml.Marshal(map[string]any{"kind": i.Kind, "name": i.Name, "folder": i.Folder, "spec": Normalize(i.Spec)})
	return string(raw)
}

// Normalize turns JSON numbers that are integers into ints for YAML.
func Normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = Normalize(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = Normalize(e)
		}
		return out
	case float64:
		if x == float64(int64(x)) {
			return int64(x)
		}
	}
	return v
}

// Diff compares two texts line by line: unchanged lines start with two
// spaces, removed ones with "- " and added ones with "+ "; long unchanged
// stretches are shortened.
func Diff(a, b string) string {
	if a == b {
		return ""
	}
	x, y := lines(a), lines(b)
	n, k := len(x), len(y)
	var ops []string
	if n*k > 4_000_000 {
		for _, l := range x {
			ops = append(ops, "- "+l)
		}
		for _, l := range y {
			ops = append(ops, "+ "+l)
		}
	} else {
		lcs := make([][]int32, n+1)
		for i := range lcs {
			lcs[i] = make([]int32, k+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := k - 1; j >= 0; j-- {
				if x[i] == y[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else {
					lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n || j < k {
			switch {
			case i < n && j < k && x[i] == y[j]:
				ops = append(ops, "  "+x[i])
				i, j = i+1, j+1
			case i < n && (j == k || lcs[i+1][j] >= lcs[i][j+1]):
				ops = append(ops, "- "+x[i])
				i++
			default:
				ops = append(ops, "+ "+y[j])
				j++
			}
		}
	}
	keep := make([]bool, len(ops))
	for i, op := range ops {
		if !strings.HasPrefix(op, "  ") {
			for j := max(0, i-3); j <= min(len(ops)-1, i+3); j++ {
				keep[j] = true
			}
		}
	}
	var out strings.Builder
	skipped := 0
	for i, op := range ops {
		if !keep[i] {
			skipped++
			continue
		}
		if skipped > 0 {
			fmt.Fprintf(&out, "@@ %d unchanged lines @@\n", skipped)
			skipped = 0
		}
		out.WriteString(op + "\n")
	}
	if skipped > 0 {
		fmt.Fprintf(&out, "@@ %d unchanged lines @@\n", skipped)
	}
	return out.String()
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Extensions are script file extensions by runtime.
var Extensions = map[string]string{
	"deno": ".ts", "bun": ".ts", "python": ".py", "php": ".php", "ruby": ".rb", "go": ".go", "rust": ".rs", "csharp": ".cs", "java": ".java",
	"r": ".r", "bash": ".sh", "sh": ".sh", "ssh": ".sh", "powershell": ".ps1", "nushell": ".nu", "perl": ".pl", "lua": ".lua", "sql": ".sql",
	"ansible": ".playbook.yml",
}

var unsafe = regexp.MustCompile(`[^a-z0-9._-]+`)

// Slug is an item's file name.
func Slug(name string) string {
	s := strings.Trim(unsafe.ReplaceAllString(strings.ToLower(name), "-"), "-.")
	if s == "" {
		s = "item"
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func plural(kind string) string { return kind + "s" }

// ToFiles writes a bundle as files.
func ToFiles(b Bundle) map[string][]byte {
	out := map[string][]byte{}
	used := map[string]bool{}
	for _, it := range b.Items {
		base := Slug(it.Name)
		for n := 2; used[it.Kind+"/"+base]; n++ {
			base = fmt.Sprintf("%s-%d", Slug(it.Name), n)
		}
		used[it.Kind+"/"+base] = true
		doc := map[string]any{"name": it.Name}
		if it.Folder != "" {
			doc["folder"] = it.Folder
		}
		for k, v := range it.Spec {
			doc[k] = Normalize(v)
		}
		dir := plural(it.Kind) + "/"
		file := dir + base + ".yaml"
		switch it.Kind {
		case "action":
			if script, ok := it.Spec["script"].(string); ok {
				runtime, _ := it.Spec["runtime"].(string)
				ext := Extensions[runtime]
				if ext == "" {
					ext = ".txt"
				}
				out[dir+base+ext] = []byte(script)
				delete(doc, "script")
				doc["scriptFile"] = base + ext
			}
		case "app":
			file = dir + base + "/app.yaml"
			if files, ok := it.Spec["files"].(map[string]any); ok {
				for name, body := range files {
					if s, ok := body.(string); ok && validFile(name) {
						out[dir+base+"/files/"+name] = []byte(s)
					}
				}
				delete(doc, "files")
			}
		}
		raw, _ := yaml.Marshal(doc)
		out[file] = raw
	}
	if len(b.Variables) > 0 {
		vars := map[string]any{}
		for _, v := range b.Variables {
			entry := map[string]any{}
			if v.Secret {
				entry["secret"] = true
			}
			if v.Value != nil && !v.Secret {
				entry["value"] = *v.Value
			}
			vars[v.Name] = entry
		}
		raw, _ := yaml.Marshal(vars)
		out["variables.yaml"] = raw
	}
	return out
}

func validFile(name string) bool {
	return name != "" && !strings.HasPrefix(name, "/") && !strings.Contains(name, "..") && !strings.Contains(name, "\\")
}

// Owned are the paths a bundle's files fully own in a directory: what is
// there and not written is removed.
func Owned(dir string) []string {
	var out []string
	for _, k := range Kinds {
		out = append(out, path.Join(dir, plural(k)))
	}
	return append(out, path.Join(dir, "variables.yaml"))
}

// Problem is something wrong in a definition file.
type Problem struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Message)
	}
	return p.File + ": " + p.Message
}

// Problems is a list of problems as an error.
type Problems []Problem

func (p Problems) Error() string {
	var s []string
	for _, x := range p {
		s = append(s, x.String())
	}
	return strings.Join(s, "\n")
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

// FromFiles reads a bundle from files, with env's variable values over the
// shared ones when env is set. It reports every problem it finds.
func FromFiles(files map[string][]byte, env string) (Bundle, error) {
	var b Bundle
	var problems Problems
	add := func(file string, err error) {
		p := Problem{File: file, Message: err.Error()}
		if g := yamlLine.FindStringSubmatch(err.Error()); g != nil {
			fmt.Sscan(g[1], &p.Line)
		}
		problems = append(problems, p)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	seen := map[string]string{}
	for _, name := range names {
		kind, file, ok := itemFile(name)
		if !ok {
			continue
		}
		var node yaml.Node
		if err := yaml.Unmarshal(files[name], &node); err != nil {
			add(name, err)
			continue
		}
		var doc map[string]any
		if err := node.Decode(&doc); err != nil {
			add(name, err)
			continue
		}
		allowed := map[string]bool{"name": true, "folder": true}
		for _, f := range Fields[kind] {
			allowed[f] = true
		}
		if kind == "action" {
			allowed["scriptFile"] = true
		}
		for k := range doc {
			if !allowed[k] {
				problems = append(problems, Problem{File: name, Line: keyLine(&node, k), Message: fmt.Sprintf("%s is not a setting of a %s", k, kind)})
			}
		}
		it := Item{Kind: kind, Spec: map[string]any{}}
		it.Name, _ = doc["name"].(string)
		it.Folder, _ = doc["folder"].(string)
		if strings.TrimSpace(it.Name) == "" {
			problems = append(problems, Problem{File: name, Message: "give the " + kind + " a name"})
			continue
		}
		if other, dup := seen[kind+"/"+it.Name]; dup {
			problems = append(problems, Problem{File: name, Message: fmt.Sprintf("%s also defines the %s %s", other, kind, it.Name)})
			continue
		}
		seen[kind+"/"+it.Name] = name
		for k, v := range doc {
			if k != "name" && k != "folder" && k != "scriptFile" && allowed[k] {
				it.Spec[k] = v
			}
		}
		switch kind {
		case "action":
			if sf, _ := doc["scriptFile"].(string); sf != "" {
				body, ok := files[path.Join(path.Dir(name), sf)]
				if !ok || !validFile(sf) {
					problems = append(problems, Problem{File: name, Line: keyLine(&node, "scriptFile"), Message: "the script file " + sf + " is missing"})
					continue
				}
				it.Spec["script"] = string(body)
			}
		case "app":
			appFiles := map[string]any{}
			prefix := path.Dir(name) + "/files/"
			for _, f := range names {
				if strings.HasPrefix(f, prefix) {
					appFiles[strings.TrimPrefix(f, prefix)] = string(files[f])
				}
			}
			it.Spec["files"] = appFiles
		}
		// JSON numbers, as the API has them.
		raw, err := json.Marshal(it.Spec)
		if err != nil {
			add(name, err)
			continue
		}
		it.Spec = nil
		_ = json.Unmarshal(raw, &it.Spec)
		for _, msg := range check(it) {
			problems = append(problems, Problem{File: name, Message: msg})
		}
		_ = file
		b.Items = append(b.Items, it)
	}
	vars := map[string]Variable{}
	for _, file := range []string{"variables.yaml", "variables." + env + ".yaml"} {
		if file == "variables..yaml" {
			continue
		}
		raw, ok := files[file]
		if !ok {
			if file != "variables.yaml" && env != "" {
				problems = append(problems, Problem{File: file, Message: "no values for the environment " + env})
			}
			continue
		}
		var doc map[string]struct {
			Value  *string `yaml:"value"`
			Secret bool    `yaml:"secret"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			add(file, err)
			continue
		}
		for name, v := range doc {
			cur := vars[name]
			cur.Name = name
			cur.Secret = cur.Secret || v.Secret
			if v.Value != nil {
				value := *v.Value
				cur.Value = &value
			}
			vars[name] = cur
		}
	}
	for _, name := range sortedKeys(vars) {
		b.Variables = append(b.Variables, vars[name])
	}
	sort.SliceStable(b.Items, func(i, j int) bool { return order(b.Items[i]) < order(b.Items[j]) })
	if len(problems) > 0 {
		return b, problems
	}
	return b, nil
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func order(i Item) string {
	for n, k := range Kinds {
		if k == i.Kind {
			return fmt.Sprintf("%02d/%s", n, i.Name)
		}
	}
	return "99/" + i.Name
}

// itemFile recognizes an item's YAML file.
func itemFile(name string) (string, string, bool) {
	for _, k := range Kinds {
		dir := plural(k) + "/"
		if !strings.HasPrefix(name, dir) {
			continue
		}
		rest := strings.TrimPrefix(name, dir)
		if k == "app" {
			if strings.Count(rest, "/") == 1 && strings.HasSuffix(rest, "/app.yaml") {
				return k, rest, true
			}
			return "", "", false
		}
		if !strings.Contains(rest, "/") && strings.HasSuffix(rest, ".yaml") && !strings.HasSuffix(rest, ".playbook.yml") {
			return k, rest, true
		}
	}
	return "", "", false
}

func keyLine(n *yaml.Node, key string) int {
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i].Line
		}
	}
	return 0
}

// check finds problems the server would refuse, without asking it.
func check(it Item) []string {
	var out []string
	need := func(keys ...string) {
		for _, k := range keys {
			if v, ok := it.Spec[k]; !ok || v == nil || v == "" {
				out = append(out, "set "+k)
			}
		}
	}
	str := func(k string) string { s, _ := it.Spec[k].(string); return s }
	switch it.Kind {
	case "action":
		need("runtime", "script")
	case "flow":
		def, _ := it.Spec["definition"].(map[string]any)
		value, _ := def["value"].(map[string]any)
		if _, ok := value["modules"].([]any); !ok {
			out = append(out, "definition.value.modules lists the steps")
		}
	case "app":
		need("path", "framework")
	case "route":
		need("method", "path")
		if str("action") == "" && str("flow") == "" {
			out = append(out, "name the action or flow the route runs")
		}
	case "schedule":
		if str("action") == "" && str("flow") == "" {
			out = append(out, "name the action or flow the schedule runs")
		}
		if str("expression") == "" && it.Spec["runAt"] == nil {
			out = append(out, "set expression (cron) or runAt")
		}
	case "trigger":
		need("kind")
		if str("action") == "" && str("flow") == "" {
			out = append(out, "name the action or flow the trigger runs")
		}
	}
	return out
}

// Lint reads files and also checks that what items name is defined, either
// in the files or in known (names the server has, as kind/name).
func Lint(files map[string][]byte, env string, known map[string]bool) Problems {
	b, err := FromFiles(files, env)
	var problems Problems
	if err != nil && !errors.As(err, &problems) {
		return Problems{{File: ".", Message: err.Error()}}
	}
	have := map[string]bool{}
	for _, it := range b.Items {
		have[it.Key()] = true
	}
	vars := map[string]bool{}
	for _, v := range b.Variables {
		vars[v.Name] = true
	}
	refs := map[string]string{"action": "action", "flow": "flow", "preprocessor": "action", "checkAction": "action", "errorHandler": "action", "recoveryHandler": "action"}
	for _, it := range b.Items {
		for key, kind := range refs {
			name, _ := it.Spec[key].(string)
			if name != "" && !have[kind+"/"+name] && !known[kind+"/"+name] {
				problems = append(problems, Problem{File: plural(it.Kind) + "/" + Slug(it.Name) + ".yaml", Message: fmt.Sprintf("the %s %s is not defined", kind, name)})
			}
		}
		if s, _ := it.Spec["secret"].(string); s != "" && !vars[s] && !known["variable/"+s] {
			problems = append(problems, Problem{File: plural(it.Kind) + "/" + Slug(it.Name) + ".yaml", Message: "the shared secret " + s + " is not listed in variables.yaml"})
		}
	}
	return problems
}
