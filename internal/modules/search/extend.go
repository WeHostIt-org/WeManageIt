package search

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"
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

// Seed writes documents straight into the index, for benchmarks and
// tests.
func (m *Module) Seed(ctx context.Context, docs []Doc) error {
	byType := map[string][]Doc{}
	for _, d := range docs {
		byType[d.Type] = append(byType[d.Type], d)
	}
	for typ, list := range byType {
		if err := m.write(ctx, typ, list, false, nil, time.Time{}); err != nil {
			return err
		}
	}
	return nil
}

// BuildIndexes creates the indexes the active Core builds after start
// (trigram and the text indexes on other modules' tables), now.
func (m *Module) BuildIndexes(ctx context.Context) {
	m.trigramIndexes(ctx)
	m.foreignIndexes(ctx)
}

// explain logs a query's plan (Module.Explain, for benchmarks).
func (m *Module) explain(ctx context.Context, sql string, args []any) {
	rows, err := m.DB.Query(context.WithoutCancel(ctx), "EXPLAIN (ANALYZE, BUFFERS) "+sql, args...)
	if err != nil {
		slog.ErrorContext(ctx, "Search: explain failed", "error", err)
		return
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if rows.Scan(&line) == nil {
			plan = append(plan, line)
		}
	}
	slog.InfoContext(ctx, "Search: query plan", "plan", strings.Join(plan, "\n"))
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
