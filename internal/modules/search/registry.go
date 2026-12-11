package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"

	"wemanageit/internal/sections"
)

// Doc is one searchable entity. It holds only what matches and displays a
// result: never a secret, a sealed value or a setting's value (§9.5 of
// docs/design/search.md).
type Doc struct {
	Type     string
	ID       string
	Name     string
	Keywords []string
	// Body is short prose such as a description, at most 2 KiB.
	Body   string
	Facets map[string]any
	// ACLAny: the caller must reach at least one key; ACLAll: every key.
	ACLAny, ACLAll []string
	// MinRole is the least instance role that sees the type (viewer,
	// operator or admin). Grantable lets resource-mode grants stand in for
	// the role, as they do on the type's list endpoint.
	MinRole   string
	Grantable bool
	// Refs name other resources ("server/<id>"); they are shown as context
	// only when the caller can see them.
	Refs []string
	Link string
	// Source is "core" or "plugin:<id>".
	Source string
	// Tenant owns the document. The indexer sets it from the row the
	// document is read from (its tenant_id) or, for containers, from the
	// container's tenant label and name together (workload.OwnerOf); never
	// from a request. 0 is the platform. A search inside a tenant finds
	// only that tenant's documents (Scope.predicate).
	Tenant int64
}

// Field is a field the query language accepts for a type.
type Field struct {
	Name string `json:"name"`
	// Kind is keyword, enum, text, time, number or ref.
	Kind string `json:"kind"`
	// Ref is the type a ref field names (server, workspace…).
	Ref   string `json:"ref,omitempty"`
	Facet bool   `json:"facet,omitempty"`
	Label string `json:"label,omitempty"`
	// Key marks a field results show as a key field at Full detail and in
	// a custom choice (set when the type is registered; see keyField).
	Key bool `json:"key,omitempty"`
}

// Type is a searchable entity type.
type Type struct {
	Name   string  `json:"name"`
	Label  string  `json:"label"`
	Icon   string  `json:"icon"`
	Fields []Field `json:"fields"`
	// Weight nudges the type in mixed results (servers before containers).
	Weight float64 `json:"-"`
	// Paths are API path prefixes whose writes change the type's documents.
	Paths []string `json:"-"`
	// Load returns the documents for ids, or every document when ids is
	// nil. A missing id is simply absent.
	Load func(ctx context.Context, ids []string) ([]Doc, error) `json:"-"`
	// Visible re-checks hits after the query (defence in depth); nil
	// relies on the ACL keys alone.
	Visible func(ctx context.Context, s *Scope, ids []string) map[string]bool `json:"-"`
	// Source is "core" or "plugin:<id>".
	Source string `json:"source"`
	// Section is the sidebar section the type's results belong to
	// (sections.ForSearchType): a person who hides it gets none of them.
	Section string `json:"section"`
}

// common are the fields every entity type has.
var common = []Field{
	{Name: "type", Kind: "enum", Facet: true, Label: "Type"},
	{Name: "name", Kind: "text", Label: "Name"},
	{Name: "tag", Kind: "keyword", Facet: true, Label: "Tag"},
	{Name: "is", Kind: "enum"},
	{Name: "has", Kind: "enum"},
}

type registry struct {
	mu    sync.RWMutex
	types map[string]*Type
}

func (g *registry) add(t *Type) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.types == nil {
		g.types = map[string]*Type{}
	}
	if t.Source == "" {
		t.Source = "core"
	}
	// A type with no fields of its own still sends "fields": [], which
	// the query bar's autocomplete iterates.
	fields := make([]Field, len(t.Fields))
	for i, f := range t.Fields {
		f.Key = keyField(f)
		fields[i] = f
	}
	t.Fields = fields
	t.Section = sections.ForSearchType(t.Name)
	g.types[t.Name] = t
}

func (g *registry) remove(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.types, name)
}

func (g *registry) get(name string) *Type {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.types[name]
}

func (g *registry) all() []*Type {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]*Type, 0, len(g.types))
	for _, t := range g.types {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// field finds a field of any of the types (or a common one).
func (g *registry) field(types []*Type, name string) (Field, bool) {
	for _, f := range common {
		if f.Name == name {
			return f, true
		}
	}
	for _, t := range types {
		for _, f := range t.Fields {
			if f.Name == name {
				return f, true
			}
		}
	}
	return Field{}, false
}

// fieldNames lists every field, for "did you mean".
func (g *registry) fieldNames(types []*Type) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range common {
		if !seen[f.Name] {
			seen[f.Name], out = true, append(out, f.Name)
		}
	}
	for _, t := range types {
		for _, f := range t.Fields {
			if !seen[f.Name] {
				seen[f.Name], out = true, append(out, f.Name)
			}
		}
	}
	slices.Sort(out)
	return out
}

const maxBody = 2048

// normalize trims a document to its limits and fills defaults.
func normalize(d Doc) Doc {
	if len(d.Body) > maxBody {
		cut := maxBody
		for cut > 0 && d.Body[cut]&0xC0 == 0x80 {
			cut--
		}
		d.Body = d.Body[:cut]
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	if d.MinRole == "" {
		d.MinRole = "viewer"
	}
	if d.Source == "" {
		d.Source = "core"
	}
	if d.Tenant <= 0 {
		d.Tenant = 1
	}
	if d.Facets == nil {
		d.Facets = map[string]any{}
	}
	if d.Keywords == nil {
		d.Keywords = []string{}
	}
	var kw []string
	for _, k := range d.Keywords {
		if k = strings.TrimSpace(k); k != "" && !slices.Contains(kw, strings.ToLower(k)) {
			kw = append(kw, strings.ToLower(k))
		}
	}
	d.Keywords = kw
	if d.Keywords == nil {
		d.Keywords = []string{}
	}
	for _, f := range []*[]string{&d.ACLAny, &d.ACLAll, &d.Refs} {
		if *f == nil {
			*f = []string{}
		}
	}
	return d
}

// hash identifies a document's content, so unchanged rows are not
// rewritten.
func (d Doc) hash() string {
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}
