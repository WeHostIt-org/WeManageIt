package actions

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
)

// Windmill import reads the files of a `wmill sync pull` folder (or single
// scripts) and turns each script into an Action definition for the
// browser to review and create. Nothing is saved here: creating goes
// through the ordinary Action API, with its validation and permissions.

type WindmillFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// WindmillImportInput holds the files of a wmill sync folder, with their
// paths relative to it.
type WindmillImportInput struct {
	Files []WindmillFile `json:"files"`
}

type WindmillScript struct {
	// Path is the script's Windmill path, such as f/operations/rotate_logs.
	Path        string  `json:"path"`
	Folder      string  `json:"folder"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Language    string  `json:"language"`
	Runtime     string  `json:"runtime"`
	Dialect     string  `json:"dialect,omitempty"`
	Script      string  `json:"script"`
	Schema      *Schema `json:"schema"`
	// Warnings explain what needs attention before the script runs here.
	Warnings []string `json:"warnings"`
}

type WindmillSkipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type WindmillImport struct {
	Scripts []WindmillScript  `json:"scripts"`
	Skipped []WindmillSkipped `json:"skipped"`
}

type windmillLanguage struct{ runtime, dialect string }

// windmillLanguages maps Windmill's script languages to runtimes.
var windmillLanguages = map[string]windmillLanguage{
	"python3":    {"python", ""},
	"deno":       {"deno", ""},
	"bun":        {"bun", ""},
	"bunnative":  {"bun", ""},
	"nativets":   {"bun", ""},
	"go":         {"go", ""},
	"bash":       {"bash", ""},
	"powershell": {"powershell", ""},
	"postgresql": {"sql", "postgresql"},
	"mysql":      {"sql", "mysql"},
	"bigquery":   {"sql", "bigquery"},
	"snowflake":  {"sql", "snowflake"},
	"mssql":      {"sql", "mssql"},
	"oracledb":   {"sql", "oracle"},
	"duckdb":     {"duckdb", ""},
	"php":        {"php", ""},
	"rust":       {"rust", ""},
	"csharp":     {"csharp", ""},
	"nu":         {"nushell", ""},
	"java":       {"java", ""},
	"ruby":       {"ruby", ""},
	"ansible":    {"ansible", ""},
}

// windmillExtensions are the file suffixes `wmill sync` writes, longest
// first, with the language each implies.
var windmillExtensions = []struct{ suffix, language string }{
	{".duckdb.sql", "duckdb"},
	{".playbook.yml", "ansible"},
	{".deno.ts", "deno"},
	{".bun.ts", "bun"},
	{".fetch.ts", "nativets"},
	{".pg.sql", "postgresql"},
	{".my.sql", "mysql"},
	{".bq.sql", "bigquery"},
	{".sf.sql", "snowflake"},
	{".ms.sql", "mssql"},
	{".odb.sql", "oracledb"},
	{".ts", "bun"},
	{".py", "python3"},
	{".go", "go"},
	{".sh", "bash"},
	{".ps1", "powershell"},
	{".php", "php"},
	{".rs", "rust"},
	{".cs", "csharp"},
	{".nu", "nu"},
	{".java", "java"},
	{".rb", "ruby"},
	{".gql", "graphql"},
}

type windmillMeta struct {
	Summary     string         `yaml:"summary" json:"summary"`
	Description string         `yaml:"description" json:"description"`
	Language    string         `yaml:"language" json:"language"`
	Kind        string         `yaml:"kind" json:"kind"`
	Schema      map[string]any `yaml:"schema" json:"schema"`
	Tag         string         `yaml:"tag" json:"tag"`
}

const (
	maxWindmillFiles = 2000
	maxWindmillBytes = 16 << 20
)

func (m *Module) importWindmill(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxWindmillBytes+1<<20)
	var in WindmillImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Files) == 0 || len(in.Files) > maxWindmillFiles {
		platform.Error(w, 400, fmt.Sprintf("Choose between 1 and %d files", maxWindmillFiles))
		return
	}
	platform.JSON(w, 200, ParseWindmill(in.Files))
}

// ParseWindmill pairs each script's code with its .script.yaml (or
// .script.json) metadata. Code without metadata is read by its extension.
func ParseWindmill(files []WindmillFile) WindmillImport {
	out := WindmillImport{Scripts: []WindmillScript{}, Skipped: []WindmillSkipped{}}
	byPath := map[string]string{}
	paths := []string{}
	for _, f := range files {
		p := cleanWindmillPath(f.Path)
		if p == "" {
			continue
		}
		byPath[p] = f.Content
		paths = append(paths, p)
	}
	sort.Strings(paths)
	used := map[string]bool{}
	metas := map[string]windmillMeta{}
	for _, p := range paths {
		base, ok := strings.CutSuffix(p, ".script.yaml")
		if !ok {
			base, ok = strings.CutSuffix(p, ".script.json")
		}
		if !ok {
			continue
		}
		used[p] = true
		var meta windmillMeta
		var err error
		if strings.HasSuffix(p, ".json") {
			err = json.Unmarshal([]byte(byPath[p]), &meta)
		} else {
			err = yaml.Unmarshal([]byte(byPath[p]), &meta)
		}
		if err != nil {
			out.Skipped = append(out.Skipped, WindmillSkipped{p, "The metadata is not valid YAML or JSON"})
			continue
		}
		metas[base] = meta
	}
	// Metadata first, so its code file is claimed by the right script.
	bases := make([]string, 0, len(metas))
	for b := range metas {
		bases = append(bases, b)
	}
	sort.Strings(bases)
	for _, base := range bases {
		meta := metas[base]
		code := ""
		for _, p := range paths {
			if used[p] || !strings.HasPrefix(p, base+".") {
				continue
			}
			if _, lang := windmillExtension(p); lang != "" && !strings.Contains(strings.TrimPrefix(p, base+"."), "/") {
				code = p
				break
			}
		}
		if code == "" {
			out.Skipped = append(out.Skipped, WindmillSkipped{base + ".script.yaml", "The script's code file is missing"})
			continue
		}
		used[code] = true
		lang := meta.Language
		if lang == "" {
			_, lang = windmillExtension(code)
		}
		if s, reason := windmillScript(base, lang, byPath[code], meta); reason != "" {
			out.Skipped = append(out.Skipped, WindmillSkipped{code, reason})
		} else {
			out.Scripts = append(out.Scripts, s)
		}
	}
	for _, p := range paths {
		if used[p] {
			continue
		}
		if reason := windmillOther(p); reason != "" {
			out.Skipped = append(out.Skipped, WindmillSkipped{p, reason})
			continue
		}
		base, lang := windmillExtension(p)
		if lang == "" {
			out.Skipped = append(out.Skipped, WindmillSkipped{p, "Not a Windmill script"})
			continue
		}
		if s, reason := windmillScript(base, lang, byPath[p], windmillMeta{}); reason != "" {
			out.Skipped = append(out.Skipped, WindmillSkipped{p, reason})
		} else {
			out.Scripts = append(out.Scripts, s)
		}
	}
	dedupeWindmillNames(out.Scripts)
	return out
}

func cleanWindmillPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	p = path.Clean("/" + p)[1:]
	if p == "." {
		return ""
	}
	// A chosen folder may be the sync root or contain it: keep from f/ or
	// u/ on, so paths match Windmill's.
	parts := strings.Split(p, "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "f" || parts[i] == "u" {
			return strings.Join(parts[i:], "/")
		}
	}
	return p
}

// windmillOther explains files that are not scripts.
func windmillOther(p string) string {
	switch {
	case strings.Contains(p, ".flow/") || strings.HasSuffix(p, ".flow.yaml") || strings.HasSuffix(p, ".flow.json"):
		return "A flow: import its flow.yaml under Flows → Import OpenFlow"
	case strings.Contains(p, ".app/") || strings.HasSuffix(p, ".app.yaml"):
		return "A low-code app: not imported"
	case strings.HasSuffix(p, ".resource.yaml") || strings.HasSuffix(p, ".resource.json"):
		return "A resource: add its connection details as a Shared configuration secret"
	case strings.HasSuffix(p, ".resource-type.yaml") || strings.HasSuffix(p, ".resource-type.json"):
		return "A resource type: not needed here"
	case strings.HasSuffix(p, ".variable.yaml") || strings.HasSuffix(p, ".variable.json"):
		return "A variable: add it as a Shared configuration value"
	case strings.HasSuffix(p, ".schedule.yaml") || strings.HasSuffix(p, ".schedule.json"):
		return "A schedule: recreate it under Schedules after importing"
	case strings.HasSuffix(p, ".script.lock") || strings.HasSuffix(p, ".lock"):
		return "A lockfile: dependencies are resolved again when the script deploys"
	case strings.HasSuffix(p, "folder.meta.yaml") || strings.HasSuffix(p, "folder.meta.json"):
		return "Folder settings: folders are created from script paths"
	case strings.HasSuffix(p, "wmill.yaml") || strings.HasSuffix(p, "wmill-lock.yaml") || strings.HasSuffix(p, ".wmillignore"):
		return "wmill configuration: not needed here"
	}
	return ""
}

func windmillExtension(p string) (base, language string) {
	for _, e := range windmillExtensions {
		if b, ok := strings.CutSuffix(p, e.suffix); ok && b != "" && !strings.HasSuffix(b, "/") {
			return b, e.language
		}
	}
	return "", ""
}

var (
	windmillClientTS = regexp.MustCompile(`(?m)(from\s+["'](npm:)?windmill-client(@[^"']*)?["']|require\(\s*["']windmill-client)`)
	windmillClientPy = regexp.MustCompile(`(?m)^\s*(import\s+wmill\b|from\s+wmill\s+import)`)
	windmillCalls    = regexp.MustCompile(`\bwmill\.(\w+)`)
	windmillPyImport = regexp.MustCompile(`(?m)^(\s*from\s+)[fu]\.[\w]+\.((?:[\w]+\.)*)([\w]+)(\s+import\b)`)
	windmillTSImport = regexp.MustCompile(`(from\s+["'])(?:\.\./)*\.?/?[fu]/[\w-]+/((?:[\w-]+/)*)([\w-]+?)(\.ts)?(["'])`)
	windmillPgArg    = regexp.MustCompile(`(?m)^--\s*database\s+\S+\s*$`)
)

func windmillScript(base, lang, code string, meta windmillMeta) (WindmillScript, string) {
	target, ok := windmillLanguages[lang]
	if !ok {
		if lang == "graphql" {
			return WindmillScript{}, "GraphQL scripts are not supported"
		}
		return WindmillScript{}, fmt.Sprintf("The %q language is not supported", lang)
	}
	if strings.TrimSpace(code) == "" {
		return WindmillScript{}, "The script is empty"
	}
	if len(code) > maxScript || !utf8.ValidString(code) {
		return WindmillScript{}, "The script is larger than 256 KiB or not UTF-8 text"
	}
	parts := strings.Split(base, "/")
	folder := ""
	if len(parts) >= 3 && parts[0] == "f" {
		folder = parts[1]
	}
	s := WindmillScript{
		Path:     base,
		Folder:   folder,
		Name:     truncate(parts[len(parts)-1], 80),
		Language: lang,
		Runtime:  target.runtime,
		Dialect:  target.dialect,
		Warnings: []string{},
	}
	if len(parts) >= 2 && parts[0] == "u" {
		s.Warnings = append(s.Warnings, "From user "+parts[1]+"'s private space; it is imported without a folder")
	}
	summary, description := strings.TrimSpace(meta.Summary), strings.TrimSpace(meta.Description)
	switch {
	case summary != "" && description != "" && summary != description:
		s.Description = summary + " — " + description
	case summary != "":
		s.Description = summary
	default:
		s.Description = description
	}
	s.Description = truncate(s.Description, 500)
	if meta.Kind != "" && meta.Kind != "script" {
		s.Warnings = append(s.Warnings, "A Windmill "+meta.Kind+" script: it is imported as an ordinary script")
	}
	if meta.Tag != "" {
		s.Warnings = append(s.Warnings, "Windmill ran it on workers tagged "+meta.Tag+"; choose where it runs in Settings")
	}
	// Relative imports name other scripts by path; here they import by name.
	if lang == "python3" {
		if windmillPyImport.MatchString(code) {
			code = windmillPyImport.ReplaceAllString(code, "${1}${3}${4}")
			s.Warnings = append(s.Warnings, "Imports of other Windmill scripts now import them by name; import those scripts too")
		}
	} else if target.runtime == "deno" || target.runtime == "bun" {
		if windmillTSImport.MatchString(code) {
			code = windmillTSImport.ReplaceAllString(code, "${1}./${3}.ts${5}")
			s.Warnings = append(s.Warnings, "Imports of other Windmill scripts now import them by name; import those scripts too")
		}
	}
	if windmillClientTS.MatchString(code) || windmillClientPy.MatchString(code) {
		calls := []string{}
		for _, m := range windmillCalls.FindAllStringSubmatch(code, -1) {
			if !slices.Contains(calls, m[1]) {
				calls = append(calls, m[1])
			}
		}
		msg := "Uses the Windmill client"
		if len(calls) > 0 {
			msg += " (" + strings.Join(calls, ", ") + ")"
		}
		s.Warnings = append(s.Warnings, msg+": take secrets as inputs with a secret picker and call WeManageIt through wmi or WMI_TOKEN instead")
	}
	switch target.runtime {
	case "go":
		s.Warnings = append(s.Warnings, "Windmill Go scripts are a package with a main function that takes inputs; here Go runs as a program that reads WMI_ARGS")
	case "rust", "csharp", "java":
		s.Warnings = append(s.Warnings, "The entry point differs from Windmill's: inputs arrive as WMI_ARGS and the result is written to WMI_RESULT")
	case "ansible":
		s.Warnings = append(s.Warnings, "Windmill's playbook header (inventory, files, options) is not read; set the inventory in Settings")
	case "sql":
		s.Warnings = append(s.Warnings, "Choose the database connection in Settings: a Shared configuration secret")
		code = windmillPgArg.ReplaceAllString(code, "")
	}
	s.Script = code
	schema, warnings := windmillSchema(meta.Schema, target.runtime == "sql")
	s.Warnings = append(s.Warnings, warnings...)
	if schema != nil {
		schema = InferSchema(target.runtime, code, schema)
		if err := schema.Validate(); err != nil {
			s.Warnings = append(s.Warnings, "The inputs could not be kept ("+err.Error()+"); they are read from main again")
			schema = InferSchema(target.runtime, code, nil)
		}
	} else {
		schema = InferSchema(target.runtime, code, nil)
	}
	s.Schema = schema
	return s, ""
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// windmillSchema converts Windmill's JSON Schema to the inputs schema.
func windmillSchema(in map[string]any, sql bool) (*Schema, []string) {
	if len(in) == 0 {
		return nil, nil
	}
	warnings := []string{}
	out := windmillProperty(in, "", &warnings, 0)
	if out == nil {
		return nil, warnings
	}
	out.Type = "object"
	out.Default = nil
	if sql {
		// SQL scripts connect through Settings, not a database input.
		props, _ := in["properties"].(map[string]any)
		for name, raw := range props {
			p, _ := raw.(map[string]any)
			if f, _ := p["format"].(string); strings.HasPrefix(f, "resource-") {
				delete(out.Properties, name)
				out.Order = slices.DeleteFunc(out.Order, func(n string) bool { return n == name })
				out.Required = slices.DeleteFunc(out.Required, func(n string) bool { return n == name })
				warnings = slices.DeleteFunc(warnings, func(w string) bool { return strings.HasPrefix(w, "Input "+name+" was a Windmill") })
			}
		}
	}
	return out, warnings
}

func windmillProperty(in map[string]any, name string, warnings *[]string, depth int) *Schema {
	if depth > 8 {
		return nil
	}
	s := &Schema{}
	str := func(k string) string { v, _ := in[k].(string); return v }
	s.Type = str("type")
	if !slices.Contains(types, s.Type) {
		s.Type = ""
	}
	s.Description = truncate(str("description"), 1000)
	s.Title = truncate(str("title"), 120)
	if p := str("pattern"); p != "" {
		if _, err := regexp.Compile(p); err == nil {
			s.Pattern = p
		}
	}
	format := str("format")
	switch {
	case strings.HasPrefix(format, "resource-"):
		*warnings = append(*warnings, fmt.Sprintf("Input %s was a Windmill %s resource: pass its details as an input or a secret", name, strings.TrimPrefix(format, "resource-")))
		s.Type = "object"
	case format == "email", format == "uri", format == "date", format == "date-time", format == "time", format == "password":
		s.Format = format
	case format != "":
		// Other Windmill formats (sql, yaml, json, …) are text.
	}
	if str("contentEncoding") == "base64" {
		*warnings = append(*warnings, fmt.Sprintf("Input %s was a file upload: it arrives as base64 text", name))
		s.Type = "string"
	}
	if d, ok := in["default"]; ok && d != nil {
		if t, isText := d.(string); isText && (strings.HasPrefix(t, "$var:") || strings.HasPrefix(t, "$res:")) {
			*warnings = append(*warnings, fmt.Sprintf("Input %s defaulted to %s: set a default that exists here", name, t))
		} else {
			s.Default = d
		}
	}
	if e, ok := in["enum"].([]any); ok && len(e) > 0 {
		s.Enum = e
	}
	num := func(k string) *float64 {
		switch v := in[k].(type) {
		case int:
			f := float64(v)
			return &f
		case float64:
			return &v
		}
		return nil
	}
	s.Minimum, s.Maximum = num("minimum"), num("maximum")
	if props, ok := in["properties"].(map[string]any); ok {
		s.Properties = map[string]*Schema{}
		for k, v := range props {
			child, _ := v.(map[string]any)
			if child == nil || !propertyName.MatchString(k) {
				continue
			}
			if c := windmillProperty(child, k, warnings, depth+1); c != nil {
				s.Properties[k] = c
			}
		}
		for _, list := range []struct {
			key string
			to  *[]string
		}{{"order", &s.Order}, {"required", &s.Required}} {
			if names, ok := in[list.key].([]any); ok {
				for _, n := range names {
					if t, ok := n.(string); ok {
						if _, known := s.Properties[t]; known {
							*list.to = append(*list.to, t)
						}
					}
				}
			}
		}
	}
	if items, ok := in["items"].(map[string]any); ok {
		s.Items = windmillProperty(items, name+"[]", warnings, depth+1)
	}
	return s
}

// dedupeWindmillNames keeps names unique, since folders don't separate them
// here: later duplicates take their folder as a prefix.
func dedupeWindmillNames(scripts []WindmillScript) {
	seen := map[string]bool{}
	for i := range scripts {
		s := &scripts[i]
		key := strings.ToLower(s.Name)
		if seen[key] {
			prefix := s.Folder
			if prefix == "" {
				prefix = strings.Split(s.Path, "/")[0]
			}
			name := truncate(prefix+"_"+s.Name, 80)
			for n := 2; seen[strings.ToLower(name)]; n++ {
				name = truncate(fmt.Sprintf("%s_%s_%d", prefix, s.Name, n), 80)
			}
			s.Warnings = append(s.Warnings, "Renamed "+name+": another script is named "+s.Name)
			s.Name = name
			key = strings.ToLower(name)
		}
		seen[key] = true
	}
}
