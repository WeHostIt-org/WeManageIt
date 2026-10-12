package websites

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// Field describes one value of a content file for the editor: its type,
// label and, for objects and lists, the fields inside.
type Field struct {
	// Key is the member name; list items use "*".
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is text, longtext, number, boolean, url, image, enum, object,
	// list or json (edited as code).
	Type    string   `json:"type"`
	Help    string   `json:"help,omitempty"`
	Options []string `json:"options,omitempty"`
	// Title names the member that labels each record of a list.
	Title    string  `json:"title,omitempty"`
	Fields   []Field `json:"fields,omitempty"`
	Item     *Field  `json:"item,omitempty"`
	ReadOnly bool    `json:"readOnly,omitempty"`
}

// File is one content file at a commit.
type File struct {
	Path   string          `json:"path"`
	Label  string          `json:"label"`
	Schema Field           `json:"schema"`
	Value  json.RawMessage `json:"value"`
	// Source is the file's exact text.
	Source string `json:"source"`
	Error  string          `json:"error,omitempty"`
}

// Content is a site's content files at the head of its branch.
type Content struct {
	Commit string `json:"commit"`
	Branch string `json:"branch"`
	Files  []File `json:"files"`
	// Schema is true when the site provides wmi.content.json.
	Schema bool `json:"schema"`
}

// SchemaFile holds optional editing hints, in the content directory.
const SchemaFile = "wmi.content.json"

// schemaHints is wmi.content.json: labels per file and field overrides
// keyed by pointer patterns where * matches any list item.
type schemaHints struct {
	Files map[string]struct {
		Label  string                `json:"label"`
		Fields map[string]fieldHints `json:"fields"`
	} `json:"files"`
}

type fieldHints struct {
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Help     string   `json:"help"`
	Options  []string `json:"options"`
	Title    string   `json:"title"`
	ReadOnly *bool    `json:"readOnly"`
}

const (
	maxContentFiles = 200
	maxContentBytes = 1 << 20
)

var (
	imageExtension = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|avif|svg|ico)$`)
	longKeys       = map[string]bool{"description": true, "desc": true, "answer": true, "story": true, "blurb": true, "body": true, "text": true, "summary": true, "content": true, "bio": true}
	titleKeys      = []string{"name", "title", "question", "label", "heading", "id", "slug"}
	fieldTypes     = map[string]bool{"text": true, "longtext": true, "number": true, "boolean": true, "url": true, "image": true, "enum": true, "object": true, "list": true, "json": true}
)

// labelFor turns a key such as homePriceOverride or hero_image into
// "Home price override" or "Hero image".
func labelFor(key string) string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	runes := []rune(key)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == ' ' || r == '.':
			flush()
		case unicode.IsUpper(r) && i > 0 && (unicode.IsLower(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]))):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	if len(words) == 0 {
		return key
	}
	s := strings.Join(words, " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// infer derives a field from a value.
func infer(key string, v any) Field {
	f := Field{Key: key, Label: labelFor(key)}
	lower := strings.ToLower(key)
	// Identifiers are referenced by links and other files; renaming one
	// is a code change unless the schema allows it.
	if lower == "id" || lower == "slug" {
		f.ReadOnly, f.Help = true, "Identifies this record in links and other files."
	}
	switch x := v.(type) {
	case string:
		switch {
		case imageExtension.MatchString(x) || strings.Contains(lower, "image") || strings.Contains(lower, "logo") || strings.Contains(lower, "icon") || strings.HasSuffix(lower, "img"):
			f.Type = "image"
		case strings.HasPrefix(x, "http://") || strings.HasPrefix(x, "https://") || strings.HasPrefix(x, "mailto:") || strings.Contains(lower, "url") || strings.Contains(lower, "link") || strings.Contains(lower, "href"):
			f.Type = "url"
		case len(x) > 120 || strings.Contains(x, "\n") || longKeys[lower]:
			f.Type = "longtext"
		default:
			f.Type = "text"
		}
	case float64:
		f.Type = "number"
	case bool:
		f.Type = "boolean"
	case map[string]any:
		f.Type = "object"
		f.Fields = objectFields(x, nil)
	case []any:
		f.Type = "list"
		item := listItem(x)
		f.Item = &item
		if item.Type == "object" {
			f.Title = titleOf(item.Fields)
		}
	default:
		f.Type = "json"
	}
	return f
}

// objectFields infers fields in the order keys first appear; order lists
// keys in document order when known.
func objectFields(m map[string]any, order []string) []Field {
	keys := order
	if keys == nil {
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
	}
	out := make([]Field, 0, len(keys))
	for _, k := range keys {
		out = append(out, infer(k, m[k]))
	}
	return out
}

// listItem merges the fields of every record so optional members appear.
func listItem(items []any) Field {
	if len(items) == 0 {
		return Field{Key: "*", Label: "Item", Type: "json"}
	}
	objects := true
	for _, it := range items {
		if _, ok := it.(map[string]any); !ok {
			objects = false
		}
	}
	if !objects {
		f := infer("*", items[0])
		f.Label = "Item"
		for _, it := range items[1:] {
			if infer("*", it).Type != f.Type && !(f.Type == "text" || f.Type == "longtext") {
				return Field{Key: "*", Label: "Item", Type: "json"}
			}
		}
		return f
	}
	merged := Field{Key: "*", Label: "Item", Type: "object"}
	index := map[string]int{}
	for _, it := range items {
		for _, k := range sortedKeys(it.(map[string]any)) {
			v := it.(map[string]any)[k]
			if i, ok := index[k]; ok {
				if merged.Fields[i].Type == "json" && v != nil {
					merged.Fields[i] = infer(k, v)
				}
				continue
			}
			index[k] = len(merged.Fields)
			merged.Fields = append(merged.Fields, infer(k, v))
		}
	}
	return merged
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func titleOf(fields []Field) string {
	for _, want := range titleKeys {
		for _, f := range fields {
			if strings.EqualFold(f.Key, want) && (f.Type == "text" || f.Type == "longtext") {
				return f.Key
			}
		}
	}
	return ""
}

// ordered re-infers an object's fields in document order using the
// parsed spans.
func ordered(src []byte, n *node, f *Field) {
	switch n.kind {
	case 'o':
		if f.Type != "object" {
			return
		}
		byKey := map[string]Field{}
		for _, field := range f.Fields {
			byKey[field.Key] = field
		}
		f.Fields = f.Fields[:0]
		for i, k := range n.keys {
			field := byKey[k]
			ordered(src, n.children[i], &field)
			f.Fields = append(f.Fields, field)
		}
	case 'a':
		if f.Item == nil || f.Item.Type != "object" {
			return
		}
		// Members in the order they first appear across records.
		byKey := map[string]Field{}
		for _, field := range f.Item.Fields {
			byKey[field.Key] = field
		}
		seen := map[string]bool{}
		fields := []Field{}
		for _, child := range n.children {
			if child.kind != 'o' {
				continue
			}
			for i, k := range child.keys {
				if seen[k] {
					continue
				}
				seen[k] = true
				field := byKey[k]
				ordered(src, child.children[i], &field)
				fields = append(fields, field)
			}
		}
		f.Item.Fields = fields
		f.Title = titleOf(fields)
	}
}

// applyHints overrides inferred fields from wmi.content.json.
func applyHints(f *Field, pointer string, hints map[string]fieldHints) {
	if h, ok := hints[pointer]; ok {
		if h.Label != "" {
			f.Label = h.Label
		}
		if fieldTypes[h.Type] {
			f.Type = h.Type
		}
		if h.Help != "" {
			f.Help = h.Help
		}
		if h.ReadOnly != nil {
			f.ReadOnly = *h.ReadOnly
		}
		if len(h.Options) > 0 {
			f.Options = h.Options
		}
		if h.Title != "" {
			f.Title = h.Title
		}
	}
	for i := range f.Fields {
		applyHints(&f.Fields[i], pointer+"/"+escapeToken(f.Fields[i].Key), hints)
	}
	if f.Item != nil {
		applyHints(f.Item, pointer+"/*", hints)
	}
}

func escapeToken(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}

// describe parses a content file into its editor schema.
func describe(name string, body []byte, hints *schemaHints) File {
	f := File{Path: name, Label: labelFor(strings.TrimSuffix(path.Base(name), path.Ext(name)))}
	root, err := parse(body)
	if err != nil {
		f.Error = err.Error()
		f.Schema = Field{Key: "", Label: f.Label, Type: "json"}
		return f
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		f.Error = "Invalid JSON"
		return f
	}
	f.Value, f.Source = json.RawMessage(body), string(body)
	f.Schema = infer("", v)
	f.Schema.Label = f.Label
	ordered(body, root, &f.Schema)
	if hints != nil {
		if h, ok := hints.Files[name]; ok {
			if h.Label != "" {
				f.Label, f.Schema.Label = h.Label, h.Label
			}
			applyHints(&f.Schema, "", h.Fields)
		}
	}
	return f
}

// source is the site's repository with its publishing branch and
// credential.
func (m *Module) source(ctx context.Context, s Site) (git.Repo, git.Credential, error) {
	r, c, err := m.Git.Credentials(ctx, s.RepositoryID)
	if err != nil {
		return r, c, err
	}
	if s.Branch != "" {
		r.Branch = s.Branch
	}
	r.Commit = ""
	return r, c, nil
}

// readContent loads the content files at a commit (the branch head when
// empty).
func (m *Module) readContent(ctx context.Context, s Site, commit string) (Content, error) {
	r, _, err := m.source(ctx, s)
	if err != nil {
		return Content{}, err
	}
	head, files, err := m.files(ctx, s, commit)
	if err != nil {
		return Content{}, err
	}
	out := Content{Commit: head, Branch: r.Branch, Files: []File{}}
	var hints *schemaHints
	if raw, ok := files[SchemaFile]; ok {
		hints = &schemaHints{}
		if err := json.Unmarshal(raw, hints); err != nil {
			return Content{}, errors.New(SchemaFile + " is not valid: " + err.Error())
		}
		out.Schema = true
	}
	names := []string{}
	for name := range files {
		if strings.EqualFold(path.Ext(name), ".json") && name != SchemaFile {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) > maxContentFiles {
		return Content{}, errors.New("The content directory has more than 200 JSON files")
	}
	for _, name := range names {
		body := files[name]
		if len(body) > maxContentBytes {
			out.Files = append(out.Files, File{Path: name, Label: labelFor(name), Error: "Larger than 1 MiB; edit it as code"})
			continue
		}
		out.Files = append(out.Files, describe(name, body, hints))
	}
	return out, nil
}

func (m *Module) content(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	c, err := m.readContent(r.Context(), s, "")
	if err != nil {
		platform.Error(w, 502, "Could not read the site's content: "+err.Error())
		return
	}
	platform.JSON(w, 200, c)
}
