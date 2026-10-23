package search

import (
	"context"
	"sort"
	"strings"
)

// Other modules extend search in three ways:
//
//   - Register adds an entity type (Load returns its documents with ACL
//     keys; Visible, optional, re-checks hits). Call Touch (or Sync, for
//     changes to who may see a document) when a document changes.
//   - RegisterTextSource adds an in:<name> source of records (Search
//     applies the Scope in its own SQL: Scope.Allows, Scope.Keyed, or the
//     module's own check through Scope.Request).
//   - Annotate adds flag facets to other types' documents, which is:<flag>
//     and has:<flag> query (compliance's is:drifted, has:finding).

// Annotator adds facets to documents as they are indexed. It must be
// fast and must not add names: a flag's value is "yes".
type Annotator func(ctx context.Context, docs []Doc)

// Annotate adds an annotator and the flags it sets; is:<flag> and
// has:<flag> then match documents whose facet <flag> is "yes".
func (m *Module) Annotate(a Annotator, flags ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.annotators = append(m.annotators, a)
	if m.flags == nil {
		m.flags = map[string]bool{}
	}
	for _, f := range flags {
		m.flags[strings.ToLower(f)] = true
	}
}

func (m *Module) annotate(ctx context.Context, docs []Doc) {
	m.mu.Lock()
	list := append([]Annotator{}, m.annotators...)
	m.mu.Unlock()
	for i := range docs {
		if docs[i].Facets == nil {
			docs[i].Facets = map[string]any{}
		}
	}
	for _, a := range list {
		a(ctx, docs)
	}
}

// flag reports a registered flag.
func (m *Module) flag(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.flags[strings.ToLower(name)]
}

func (m *Module) flagNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.flags))
	for f := range m.flags {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}
