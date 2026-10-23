package search

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"wemanageit/internal/search/query"
)

// sqlBuilder collects a statement's arguments.
type sqlBuilder struct {
	args []any
}

func (b *sqlBuilder) arg(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// docText is a document's words (name, keywords and body, joined when it
// is written: array_to_string is not immutable, so it cannot be indexed).
const docText = `to_tsvector('simple',d.words)`

// entityQuery is a compiled entity search.
type entityQuery struct {
	where string
	// words are the positive free-text words, for ranking and highlights.
	words []string
	// types restricts the search when type: terms (or kinds) name them.
	types []string
}

// compileEntities turns a query tree into a WHERE clause over search_docs
// (alias d). Field values that name other resources (server:web-01) are
// resolved only among documents the caller can see.
func (m *Module) compileEntities(b *sqlBuilder, n query.Node, s *Scope, now time.Time) (entityQuery, error) {
	var q entityQuery
	query.Walk(n, func(t *query.Term, neg bool) {
		if neg {
			return
		}
		switch t.Field {
		case "":
			q.words = append(q.words, strings.ToLower(t.Value))
		case "type":
			q.types = append(q.types, strings.ToLower(t.Value))
		}
	})
	var walk func(query.Node) (string, error)
	walk = func(n query.Node) (string, error) {
		switch n := n.(type) {
		case *query.Term:
			return m.entityTerm(b, n, s, now)
		case *query.Not:
			inner, err := walk(n.Node)
			return "NOT (" + inner + ")", err
		case *query.And:
			parts := make([]string, len(n.Nodes))
			for i, x := range n.Nodes {
				p, err := walk(x)
				if err != nil {
					return "", err
				}
				parts[i] = p
			}
			return "(" + strings.Join(parts, " AND ") + ")", nil
		case *query.Or:
			parts := make([]string, len(n.Nodes))
			for i, x := range n.Nodes {
				p, err := walk(x)
				if err != nil {
					return "", err
				}
				parts[i] = p
			}
			return "(" + strings.Join(parts, " OR ") + ")", nil
		}
		return "true", nil
	}
	if n == nil {
		q.where = "true"
		return q, nil
	}
	w, err := walk(n)
	q.where = w
	return q, err
}

// textMatch matches a word or phrase in a document's name, keywords and
// words.
func (m *Module) textMatch(b *sqlBuilder, t *query.Term, nameOnly bool) string {
	v := strings.ToLower(t.Value)
	switch t.Op {
	case query.Prefix:
		if nameOnly {
			return "lower(d.name) LIKE " + b.arg(likeEscape(v)+"%")
		}
		// A word of the name, keywords or body that starts with v (words
		// starts with a space; the trigram index serves the LIKE).
		return "d.words LIKE " + b.arg("% "+likeEscape(v)+"%")
	case query.Phrase:
		p := b.arg("%" + likeEscape(v) + "%")
		if nameOnly {
			return "lower(d.name) LIKE " + p
		}
		return "d.words LIKE " + p
	}
	infix := b.arg("%" + likeEscape(v) + "%")
	if nameOnly {
		return "lower(d.name) LIKE " + infix
	}
	// Every branch is indexed (trigram on words and name, the tsvector
	// index), so PostgreSQL combines them with a bitmap OR.
	parts := []string{"d.words LIKE " + infix, docText + " @@ plainto_tsquery('simple'," + b.arg(v) + ")"}
	if m.trgm != "" && len([]rune(v)) >= 4 {
		// Close names despite a typo (pg_trgm's similarity threshold).
		parts = append(parts, "lower(d.name) OPERATOR(\""+m.trgm+"\".%) "+b.arg(v))
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

func (m *Module) trgmFunc(name string) string {
	return `"` + m.trgm + `".` + name
}

func (m *Module) entityTerm(b *sqlBuilder, t *query.Term, s *Scope, now time.Time) (string, error) {
	if t.Op == query.Regex {
		return "", query.Errorf(t.At, "Regular expressions work in logs (in:logs); use a word or a prefix here")
	}
	switch t.Field {
	case "":
		return m.textMatch(b, t, false), nil
	case "name":
		return m.textMatch(b, t, true), nil
	case "in":
		return "true", nil
	case "type":
		if m.types.get(strings.ToLower(t.Value)) == nil {
			return "", query.Errorf(t.At, "Unknown type %q%s", t.Value, suggest(t.Value, m.typeNames()))
		}
		return "d.type=" + b.arg(strings.ToLower(t.Value)), nil
	case "tag":
		return m.facetMatch(b, "tag", t), nil
	case "is":
		switch strings.ToLower(t.Value) {
		case "recent":
			return "EXISTS(SELECT 1 FROM search_recent r WHERE r.user_id=" + b.arg(s.User.ID) + " AND r.type=d.type AND r.id=d.id)", nil
		case "plugin":
			return "d.source LIKE 'plugin:%'", nil
		}
		if m.flag(t.Value) {
			return "d.facets->>" + b.arg(strings.ToLower(t.Value)) + "='yes'", nil
		}
		return "", query.Errorf(t.At, "is: takes %s", strings.Join(append([]string{"recent", "plugin"}, m.flagNames()...), ", "))
	case "has":
		switch strings.ToLower(t.Value) {
		case "description":
			return "d.body<>''", nil
		case "tag":
			return "jsonb_array_length(COALESCE(CASE WHEN jsonb_typeof(d.facets->'tag')='array' THEN d.facets->'tag' END,'[]'))>0", nil
		}
		if m.flag(t.Value) {
			return "d.facets->>" + b.arg(strings.ToLower(t.Value)) + "='yes'", nil
		}
		return "", query.Errorf(t.At, "has: takes %s", strings.Join(append([]string{"description", "tag"}, m.flagNames()...), ", "))
	}
	f, ok := m.types.field(m.types.all(), t.Field)
	if !ok {
		return "", query.Errorf(t.At, "Unknown field %s:%s", t.Field, suggest(t.Field, m.types.fieldNames(m.types.all())))
	}
	switch f.Kind {
	case "ref":
		// Resolve the name among the documents the caller can see, so a
		// hidden resource's name finds nothing, as an unknown one does.
		cond, args := s.predicate("x", len(b.args)+1)
		b.args = append(b.args, args...)
		name := strings.ToLower(t.Value)
		var match string
		switch t.Op {
		case query.Prefix:
			match = "lower(x.name) LIKE " + b.arg(likeEscape(name)+"%")
		case query.Match, query.Phrase:
			match = "(lower(x.name)=" + b.arg(name) + " OR x.id=" + b.arg(t.Value) + ")"
		default:
			return "", query.Errorf(t.At, "%s: takes a name, a prefix (web*) or an ID", t.Field)
		}
		return "d.facets->>" + b.arg(f.Name) + " IN (SELECT x.id FROM search_docs x WHERE x.type=" + b.arg(f.Ref) + " AND " + match + " AND " + cond + ")", nil
	case "time", "number":
		return m.rangeMatch(b, f, t, now)
	}
	return m.facetMatch(b, f.Name, t), nil
}

// facetMatch compares a facet that holds a value or a list of values.
func (m *Module) facetMatch(b *sqlBuilder, name string, t *query.Term) string {
	key := b.arg(name)
	values := "jsonb_array_elements_text(CASE WHEN jsonb_typeof(d.facets->" + key + ")='array' THEN d.facets->" + key + " WHEN d.facets ? " + key + " THEN jsonb_build_array(d.facets->" + key + ") ELSE '[]'::jsonb END)"
	v := strings.ToLower(t.Value)
	if t.Op == query.Prefix {
		return "EXISTS(SELECT 1 FROM " + values + " f WHERE lower(f) LIKE " + b.arg(likeEscape(v)+"%") + ")"
	}
	return "EXISTS(SELECT 1 FROM " + values + " f WHERE lower(f)=" + b.arg(v) + ")"
}

func (m *Module) rangeMatch(b *sqlBuilder, f Field, t *query.Term, now time.Time) (string, error) {
	col := "(d.facets->>" + b.arg(f.Name) + ")"
	if f.Kind == "time" {
		from, to, err := query.Bounds(t, now)
		if err != nil {
			return "", err
		}
		var parts []string
		cast := "CASE WHEN " + col + " ~ '^\\d{4}-' THEN " + col + "::timestamptz END"
		if !from.IsZero() {
			parts = append(parts, cast+">="+b.arg(from))
		}
		if !to.IsZero() {
			parts = append(parts, cast+"<="+b.arg(to))
		}
		if len(parts) == 0 {
			return col + " IS NOT NULL", nil
		}
		return "(" + strings.Join(parts, " AND ") + ")", nil
	}
	num := "CASE WHEN " + col + " ~ '^-?[0-9.]+$' THEN " + col + "::numeric END"
	parse := func(s string) (any, error) {
		var v float64
		if _, err := fmt.Sscanf(s, "%g", &v); err != nil {
			return nil, query.Errorf(t.At, "%s: takes a number", f.Name)
		}
		return v, nil
	}
	op := map[query.Op]string{query.Greater: ">", query.GreaterEqual: ">=", query.Less: "<", query.LessEqual: "<=", query.Match: "="}[t.Op]
	if t.Op == query.Range {
		var parts []string
		if t.Value != "*" {
			v, err := parse(t.Value)
			if err != nil {
				return "", err
			}
			parts = append(parts, num+">="+b.arg(v))
		}
		if t.To != "*" {
			v, err := parse(t.To)
			if err != nil {
				return "", err
			}
			parts = append(parts, num+"<="+b.arg(v))
		}
		if len(parts) == 0 {
			return "true", nil
		}
		return "(" + strings.Join(parts, " AND ") + ")", nil
	}
	if op == "" {
		return "", query.Errorf(t.At, "%s: takes a number, a comparison or a range", f.Name)
	}
	v, err := parse(t.Value)
	if err != nil {
		return "", err
	}
	return num + op + b.arg(v), nil
}

func (m *Module) typeNames() []string {
	var out []string
	for _, t := range m.types.all() {
		out = append(out, t.Name)
	}
	return out
}

// suggest returns ". Did you mean x?" for the closest name, if close.
func suggest(s string, names []string) string {
	best, dist := "", 3
	for _, n := range names {
		if d := levenshtein(strings.ToLower(s), n); d < dist {
			best, dist = n, d
		}
	}
	if best == "" {
		return ""
	}
	return ". Did you mean " + best + "?"
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// Highlight finds words in s, case-insensitively, as [start,end) offsets
// in UTF-16 code units (what JavaScript strings index by), merged and in
// order.
func Highlight(s string, words []string) [][2]int {
	lower := []rune(strings.ToLower(s))
	orig := []rune(s)
	if len(lower) != len(orig) {
		return nil
	}
	var spans [][2]int
	for _, w := range words {
		rw := []rune(strings.ToLower(w))
		if len(rw) == 0 {
			continue
		}
		for i := 0; i+len(rw) <= len(lower); i++ {
			if string(lower[i:i+len(rw)]) == string(rw) {
				spans = append(spans, [2]int{i, i + len(rw)})
				i += len(rw) - 1
			}
		}
	}
	if len(spans) == 0 {
		return nil
	}
	// Sort and merge, then convert rune offsets to UTF-16.
	for i := 1; i < len(spans); i++ {
		for j := i; j > 0 && spans[j][0] < spans[j-1][0]; j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	merged := [][2]int{spans[0]}
	for _, sp := range spans[1:] {
		last := &merged[len(merged)-1]
		if sp[0] <= last[1] {
			last[1] = max(last[1], sp[1])
		} else {
			merged = append(merged, sp)
		}
	}
	units := make([]int, len(orig)+1)
	for i, r := range orig {
		n := 1
		if utf16.RuneLen(r) == 2 {
			n = 2
		}
		units[i+1] = units[i] + n
	}
	for i := range merged {
		merged[i] = [2]int{units[merged[i][0]], units[merged[i][1]]}
	}
	return merged
}

// tsWord reports whether a word is safe in a to_tsquery prefix query.
func tsWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
