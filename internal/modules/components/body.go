package components

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/apps"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/secretscan"
)

// The kinds of components.
const (
	Script       = "script"
	Flow         = "flow"
	App          = "app"
	ResourceType = "resource_type"
)

var kinds = []string{Script, Flow, App, ResourceType}

const maxBody = 4 << 20

// Body is what a component is made of. It holds no server, credential,
// connection or environment value: those belong to a workspace.
type Body struct {
	// Scripts.
	Runtime string `json:"runtime,omitempty"`
	Script  string `json:"script,omitempty"`
	Dialect string `json:"dialect,omitempty"`
	Image   string `json:"image,omitempty"`
	Command string `json:"command,omitempty"`
	// Schema is a script's inputs, or a connection type's fields.
	Schema *actions.Schema `json:"schema,omitempty"`
	// Flows: a graph, or the steps of a Flow of steps.
	Graph      json.RawMessage `json:"graph,omitempty"`
	Definition json.RawMessage `json:"definition,omitempty"`
	// Apps.
	Framework string            `json:"framework,omitempty"`
	Files     map[string]string `json:"files,omitempty"`
	// Title is a connection type's title.
	Title string `json:"title,omitempty"`
	// Fill lists what somebody sets after adding it.
	Fill []string `json:"fill,omitempty"`
}

// File is a part of a component as text, for reading and comparing.
type File struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Text     string `json:"text"`
}

var (
	hostPattern     = regexp.MustCompile(`https?://([A-Za-z0-9][A-Za-z0-9.-]*\.[A-Za-z]{2,})`)
	resourcePattern = regexp.MustCompile(`\$res:([A-Za-z0-9_./-]+)`)
	typeName        = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	languages       = map[string]string{"deno": "typescript", "bun": "typescript", "node": "typescript", "python": "python", "browser": "python", "sql": "sql", "duckdb": "sql",
		"bash": "shell", "sh": "shell", "powershell": "powershell", "go": "go", "php": "php", "rust": "rust", "csharp": "csharp", "java": "java", "ruby": "ruby", "perl": "perl", "lua": "lua", "r": "r", "ansible": "yaml"}
	extensions = map[string]string{"ts": "typescript", "tsx": "typescript", "js": "javascript", "jsx": "javascript", "css": "css", "html": "html", "json": "json", "py": "python", "svelte": "html", "sql": "sql"}
	// placeholders are hosts that stand for somebody's own.
	placeholders = []string{"example.com", "example.org", "example.net", "www.w3.org"}
	secretKinds  = map[string]string{secretscan.PrivateKey: "a private key", secretscan.CloudKey: "a cloud key", secretscan.GitToken: "a Git token",
		secretscan.PaymentKey: "a payment key", secretscan.PlatformToken: "an access token", secretscan.APIKey: "an API key"}
)

// clean checks a body of a kind and drops what a component does not keep.
// asks lists what it reaches or needs.
func (b *Body) clean(kind string) (asks []string, err error) {
	switch kind {
	case Script:
		if b.Runtime == "" || strings.TrimSpace(b.Script) == "" {
			return nil, errors.New("A script has a language and code")
		}
		*b = Body{Runtime: b.Runtime, Script: b.Script, Dialect: b.Dialect, Image: b.Image, Command: b.Command, Schema: b.Schema, Fill: b.Fill}
		if b.Schema != nil {
			if err = b.Schema.Validate(); err != nil {
				return nil, err
			}
		}
		if b.Dialect != "" {
			asks = append(asks, dialects[b.Dialect]+" connection")
		}
	case Flow:
		*b = Body{Graph: b.Graph, Definition: b.Definition, Fill: b.Fill}
		if len(b.Graph) > 0 {
			b.Definition = nil
			if b.Graph, asks, err = flows.ComponentGraph(b.Graph); err != nil {
				return nil, err
			}
		} else {
			var d flows.OpenFlow
			if json.Unmarshal(b.Definition, &d) != nil || len(d.Value.Modules) == 0 {
				return nil, errors.New("The Flow has no steps")
			}
			b.Definition, _ = json.Marshal(d)
		}
	case App:
		*b = Body{Framework: b.Framework, Files: b.Files, Fill: b.Fill}
		if err = apps.CheckFiles(b.Framework, b.Files); err != nil {
			return nil, err
		}
	case ResourceType:
		*b = Body{Title: b.Title, Schema: b.Schema, Fill: b.Fill}
		if b.Schema == nil || len(b.Schema.Properties) == 0 {
			return nil, errors.New("A connection type has fields")
		}
		if err = b.Schema.Validate(); err != nil {
			return nil, err
		}
		for _, n := range b.Schema.Names() {
			if p := b.Schema.Properties[n]; p.Format == "password" {
				title := p.Title
				if title == "" {
					title = n
				}
				asks = append(asks, "Secret "+title)
			}
		}
	default:
		return nil, errors.New("A component is a script, flow, app or resource_type")
	}
	if len(b.Fill) > 20 {
		return nil, errors.New("A component lists at most 20 things to set")
	}
	if raw, _ := json.Marshal(b); len(raw) > maxBody {
		return nil, fmt.Errorf("A component is at most %d MiB", maxBody>>20)
	}
	var hosts []string
	for _, f := range b.files(kind) {
		if !utf8.ValidString(f.Text) {
			return nil, errors.New(f.Name + " is not text")
		}
		for _, x := range resourcePattern.FindAllStringSubmatch(f.Text, -1) {
			if ask := "Connection " + x[1]; !slices.Contains(asks, ask) {
				asks = append(asks, ask)
			}
		}
		for _, x := range hostPattern.FindAllStringSubmatch(f.Text, -1) {
			h := strings.ToLower(x[1])
			if !slices.Contains(hosts, h) && !slices.ContainsFunc(placeholders, func(p string) bool { return h == p || strings.HasSuffix(h, "."+p) }) {
				hosts = append(hosts, h)
			}
		}
	}
	if len(hosts) > 0 {
		if n := len(hosts) - 5; n > 0 {
			hosts = append(hosts[:5], fmt.Sprintf("%d more", n))
		}
		asks = append(asks, "Network: "+strings.Join(hosts, ", "))
	}
	return asks, nil
}

var dialects = map[string]string{"postgresql": "PostgreSQL", "mysql": "MySQL", "mssql": "SQL Server", "oracle": "Oracle", "bigquery": "BigQuery", "snowflake": "Snowflake"}

// files are the body as texts.
func (b Body) files(kind string) []File {
	text := func(v any) string {
		raw, _ := json.Marshal(v)
		var plain any
		_ = json.Unmarshal(raw, &plain)
		out, _ := yaml.Marshal(plain)
		return string(out)
	}
	switch kind {
	case Script:
		out := []File{{Name: "Script", Language: languages[b.Runtime], Text: b.Script}}
		about := map[string]any{"language": b.Runtime}
		for k, v := range map[string]string{"database": b.Dialect, "image": b.Image, "command": b.Command} {
			if v != "" {
				about[k] = v
			}
		}
		if b.Schema != nil && len(b.Schema.Properties) > 0 {
			about["inputs"] = b.Schema.Properties
		}
		return append(out, File{Name: "Settings and Inputs", Language: "yaml", Text: text(about)})
	case Flow:
		if len(b.Graph) == 0 {
			var d any
			_ = json.Unmarshal(b.Definition, &d)
			return []File{{Name: "Steps", Language: "yaml", Text: text(d)}}
		}
		// Where nodes stand on the canvas is not worth reading.
		var g map[string]any
		_ = json.Unmarshal(b.Graph, &g)
		nodes, _ := g["nodes"].([]any)
		for _, n := range nodes {
			if n, ok := n.(map[string]any); ok {
				delete(n, "position")
				if s, _ := n["settings"].(map[string]any); len(s) == 0 {
					delete(n, "settings")
				}
			}
		}
		return []File{{Name: "Steps", Language: "yaml", Text: text(g)}}
	case App:
		out := []File{}
		for name, body := range b.Files {
			ext := name[strings.LastIndex(name, ".")+1:]
			language := extensions[ext]
			if language == "" {
				language = "plaintext"
			}
			out = append(out, File{Name: name, Language: language, Text: body})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out
	}
	return []File{{Name: "Fields", Language: "yaml", Text: text(map[string]any{"title": b.Title, "fields": b.Schema})}}
}

// secret finds a key or token written into a component, and says where.
func (b Body) secret(kind string) string {
	for _, f := range b.files(kind) {
		for _, x := range secretscan.FindAll(f.Text) {
			if what := secretKinds[x.Kind]; what != "" {
				return fmt.Sprintf("Line %d of %s looks like %s. Take it out, and read it from a Credential or Shared configuration instead.", 1+strings.Count(f.Text[:x.Start], "\n"), f.Name, what)
			}
		}
	}
	return ""
}

// detail is a short word on a component of its kind, such as "TypeScript".
func (b Body) detail(kind string) string {
	switch kind {
	case Script:
		if name := runtimeNames[b.Runtime]; name != "" {
			return name
		}
		return b.Runtime
	case Flow:
		var g struct {
			Nodes []json.RawMessage
			Value struct{ Modules []json.RawMessage }
		}
		raw := b.Graph
		if len(raw) == 0 {
			raw = b.Definition
		}
		_ = json.Unmarshal(raw, &g)
		if n := len(g.Nodes) + len(g.Value.Modules); n != 1 {
			return fmt.Sprintf("%d steps", n)
		}
		return "1 step"
	case App:
		return map[string]string{"visual": "Drag and drop", "react": "React", "svelte": "Svelte", "vanilla": "Plain JavaScript"}[b.Framework]
	}
	if n := len(b.Schema.Properties); n != 1 {
		return fmt.Sprintf("%d fields", n)
	}
	return "1 field"
}

var runtimeNames = map[string]string{"deno": "TypeScript", "bun": "TypeScript (Bun)", "node": "TypeScript (Node.js)", "python": "Python", "browser": "Browser script", "sql": "SQL", "duckdb": "DuckDB SQL",
	"bash": "Bash", "sh": "POSIX Shell", "powershell": "PowerShell", "go": "Go", "php": "PHP", "rust": "Rust", "csharp": "C#", "java": "Java", "ruby": "Ruby", "perl": "Perl", "lua": "Lua", "r": "R", "ansible": "Ansible"}
