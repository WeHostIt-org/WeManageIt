package pipelines

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// A model is a SQL Action in the pipeline's folder whose header declares
// what it builds. Annotations are comment lines at the top:
//
//	-- @model analytics.daily_orders
//	-- @materialize merge key=id          (table, view, append, merge, scd2)
//	-- @partition day created_at          (day, month or key, and the column)
//	-- @test unique id
//	-- @test not_null id, total
//	-- @test accepted_values status: open, closed
//	-- @test relationship customer_id -> analytics.customers.id
//	-- @contract id bigint, total numeric
//	-- @requires analytics.customers(id, name)
//	-- @freshness 1h
//	-- @engine duckdb                     (for DuckDB scripts)
//	-- @use time_helpers                  (DuckDB macro libraries)
//
// The rest is one SELECT. Partitioned models use {{partition_start}} and
// {{partition_end}} (or {{partition}} for key partitions), which become
// parameters.

// Model is a parsed model.
type Model struct {
	ActionID string `json:"actionId"`
	Action   string `json:"action"`
	Version  int    `json:"version"`
	// Name is the table or view it builds, schema.table.
	Name string `json:"name"`
	// Engine runs the SQL: postgresql in the data tables, or duckdb in a
	// container. Lake says that it builds a DuckLake table.
	Engine string `json:"engine"`
	Lake   bool   `json:"lake"`
	// Uses are the macro libraries its SQL uses.
	Uses        []string      `json:"uses"`
	Materialize string        `json:"materialize"`
	Key         []string      `json:"key"`
	Partition   *Partition    `json:"partition"`
	Tests       []Test        `json:"tests"`
	Contract    []Column      `json:"contract"`
	Requires    []Requirement `json:"requires"`
	// Freshness is how old the model may get before it is stale; 0 never.
	Freshness time.Duration `json:"-"`
	FreshFor  string        `json:"freshness"`
	SQL       string        `json:"sql"`
	// Reads are the tables its SQL reads; Upstream those built by other
	// models, the rest are sources.
	Reads    []string `json:"reads"`
	Upstream []string `json:"upstream"`
	// Lineage maps each output column to the source columns it is computed
	// from, schema.table.column, as far as the SQL shows.
	Lineage map[string][]string `json:"lineage"`
	Error   string              `json:"error,omitempty"`
}

// Partition splits a model by time (day, month) or by a key's values.
type Partition struct {
	Grain  string `json:"grain"`
	Column string `json:"column"`
}

// Test is a data test run before a model is published.
type Test struct {
	Kind    string   `json:"kind"`
	Columns []string `json:"columns"`
	Values  []string `json:"values,omitempty"`
	// Ref is a relationship's schema.table.column.
	Ref string `json:"ref,omitempty"`
}

// Column is a contract column.
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Requirement is a model's expectation of an upstream table's columns.
type Requirement struct {
	Table   string   `json:"table"`
	Columns []string `json:"columns"`
}

var (
	ident      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	qualified  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}\.[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	annotation = regexp.MustCompile(`^\s*--\s*@([a-z_]+)\s*(.*)$`)
	// Types a contract may name.
	contractTypes = []string{"text", "varchar", "integer", "bigint", "smallint", "numeric", "real", "double precision", "boolean",
		"date", "timestamp", "timestamptz", "timestamp with time zone", "timestamp without time zone", "time", "interval", "uuid", "jsonb", "json", "bytea"}
	Materializations = []string{"table", "view", "append", "merge", "scd2"}
)

func list(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func columns(s string) ([]string, error) {
	out := list(s)
	if len(out) == 0 {
		return nil, errors.New("name at least one column")
	}
	for _, c := range out {
		if !ident.MatchString(c) {
			return nil, fmt.Errorf("%q is not a column name", c)
		}
	}
	return out, nil
}

// lakeSchema is the schema of DuckLake tables in models.
const lakeSchema = "lake"

// Parse reads a model's annotations and SQL. engine is the one its script
// runs on, and schema qualifies bare names.
func Parse(script, engine, schema string) (Model, error) {
	m := Model{Engine: engine, Uses: []string{}, Materialize: "table", Key: []string{}, Tests: []Test{}, Contract: []Column{}, Requires: []Requirement{}, Lineage: map[string][]string{}}
	var body []string
	header := true
	for _, line := range strings.Split(strings.ReplaceAll(script, "\r\n", "\n"), "\n") {
		a := annotation.FindStringSubmatch(line)
		if header && a == nil && strings.TrimSpace(line) != "" && !strings.HasPrefix(strings.TrimSpace(line), "--") {
			header = false
		}
		if a == nil || !header {
			body = append(body, line)
			continue
		}
		key, value := a[1], strings.TrimSpace(a[2])
		switch key {
		case "model":
			name := qualify(value, schema)
			if !qualified.MatchString(name) {
				return m, fmt.Errorf("@model names a table: schema.table")
			}
			m.Name = strings.ToLower(name)
		case "materialize":
			fields := strings.Fields(value)
			if len(fields) == 0 || !slices.Contains(Materializations, fields[0]) {
				return m, errors.New("@materialize is table, view, append, merge or scd2")
			}
			m.Materialize = fields[0]
			for _, f := range fields[1:] {
				if k, ok := strings.CutPrefix(f, "key="); ok {
					cols, err := columns(k)
					if err != nil {
						return m, fmt.Errorf("@materialize key: %w", err)
					}
					m.Key = cols
				}
			}
		case "partition":
			fields := strings.Fields(value)
			if len(fields) != 2 || !slices.Contains([]string{"day", "month", "key"}, fields[0]) || !ident.MatchString(fields[1]) {
				return m, errors.New("@partition is day, month or key, then a column")
			}
			m.Partition = &Partition{Grain: fields[0], Column: fields[1]}
		case "test":
			t, err := parseTest(value, schema)
			if err != nil {
				return m, fmt.Errorf("@test: %w", err)
			}
			m.Tests = append(m.Tests, t)
		case "contract":
			for _, c := range list(value) {
				name, typ, _ := strings.Cut(c, " ")
				typ = strings.ToLower(strings.TrimSpace(typ))
				if !ident.MatchString(name) || !slices.Contains(contractTypes, typ) {
					return m, fmt.Errorf("@contract: %q is not a column and a type", c)
				}
				m.Contract = append(m.Contract, Column{Name: name, Type: typ})
			}
		case "requires":
			table, cols, ok := strings.Cut(value, "(")
			if !ok || !strings.HasSuffix(cols, ")") {
				return m, errors.New("@requires is a table and its columns: schema.table(a, b)")
			}
			name := strings.ToLower(qualify(strings.TrimSpace(table), schema))
			list, err := columns(strings.TrimSuffix(cols, ")"))
			if err != nil || !qualified.MatchString(name) {
				return m, errors.New("@requires is a table and its columns: schema.table(a, b)")
			}
			m.Requires = append(m.Requires, Requirement{Table: name, Columns: list})
		case "engine":
			if value != engine {
				return m, fmt.Errorf("this script runs on %s; choose the language of the script to change that", engine)
			}
		case "use":
			if engine != "duckdb" {
				return m, errors.New("@use names DuckDB macro libraries, which DuckDB SQL scripts use")
			}
			m.Uses = append(m.Uses, list(strings.ReplaceAll(value, " ", ","))...)
		case "attach":
			// A DuckDB model has the workspace's data attached.
		case "freshness":
			d, err := time.ParseDuration(value)
			if err != nil || d < time.Minute {
				return m, errors.New("@freshness is a duration of at least a minute, such as 30m or 6h")
			}
			m.Freshness, m.FreshFor = d, value
		default:
			return m, fmt.Errorf("unknown annotation @%s", key)
		}
	}
	if m.Name == "" {
		return m, errors.New("not a model: add -- @model schema.table at the top")
	}
	m.SQL = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.Join(body, "\n")), ";"))
	if m.SQL == "" || !regexp.MustCompile(`(?is)^(with|select)\b`).MatchString(strings.TrimSpace(clean(m.SQL))) {
		return m, errors.New("a model's SQL is one SELECT (or WITH … SELECT)")
	}
	if (m.Materialize == "merge" || m.Materialize == "scd2") && len(m.Key) == 0 {
		return m, fmt.Errorf("@materialize %s needs key=…", m.Materialize)
	}
	if engine == "duckdb" {
		m.Lake = strings.HasPrefix(m.Name, lakeSchema+".")
		if m.Materialize == "view" || m.Lake && m.Materialize == "scd2" {
			return m, errors.New("DuckDB models are tables: @materialize table, append or merge (and scd2 in the data tables)")
		}
	}
	if m.Partition != nil && m.Materialize != "table" && m.Materialize != "append" {
		return m, errors.New("partitioned models materialize as table (a partition is replaced) or append")
	}
	if m.Partition != nil && !strings.Contains(m.SQL, "{{partition") {
		return m, errors.New("a partitioned model's SQL filters by {{partition_start}} and {{partition_end}}, or {{partition}}")
	}
	m.Reads = reads(m.SQL, schema)
	if engine == "duckdb" {
		// DuckDB reads files by their path: FROM 'storage://…'.
		m.Reads = append(files(m.SQL), reads(filePath.ReplaceAllString(m.SQL, "$1 ()"), schema)...)
	}
	m.Lineage = lineage(m.SQL, schema)
	return m, nil
}

func qualify(name, schema string) string {
	if strings.Contains(name, ".") {
		return name
	}
	return schema + "." + name
}

func parseTest(value, schema string) (Test, error) {
	kind, rest, _ := strings.Cut(value, " ")
	rest = strings.TrimSpace(rest)
	switch kind {
	case "unique", "not_null":
		cols, err := columns(rest)
		return Test{Kind: kind, Columns: cols}, err
	case "accepted_values":
		col, values, ok := strings.Cut(rest, ":")
		col = strings.TrimSpace(col)
		if !ok || !ident.MatchString(col) || len(list(values)) == 0 {
			return Test{}, errors.New("accepted_values is a column, a colon and the values")
		}
		return Test{Kind: kind, Columns: []string{col}, Values: list(values)}, nil
	case "relationship":
		col, ref, ok := strings.Cut(rest, "->")
		col, ref = strings.TrimSpace(col), strings.ToLower(strings.TrimSpace(ref))
		parts := strings.Split(ref, ".")
		if len(parts) == 2 {
			ref = schema + "." + ref
			parts = strings.Split(ref, ".")
		}
		if !ok || !ident.MatchString(col) || len(parts) != 3 || !ident.MatchString(parts[0]) || !ident.MatchString(parts[1]) || !ident.MatchString(parts[2]) {
			return Test{}, errors.New("relationship is a column -> schema.table.column")
		}
		return Test{Kind: kind, Columns: []string{col}, Ref: ref}, nil
	}
	return Test{}, errors.New("tests are unique, not_null, accepted_values and relationship")
}

var (
	tokens   = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?|[(),;]`)
	keywords = map[string]bool{"where": true, "join": true, "left": true, "right": true, "inner": true, "outer": true, "full": true, "cross": true, "on": true,
		"group": true, "order": true, "limit": true, "union": true, "natural": true, "using": true, "having": true, "window": true, "lateral": true, "offset": true}
)

type source struct{ table, alias string }

// sources finds the tables after FROM and JOIN, with their aliases.
func sources(text string) []source {
	words := tokens.FindAllString(text, -1)
	var out []source
	for i := 0; i < len(words)-1; i++ {
		w := strings.ToLower(words[i])
		if w != "from" && w != "join" {
			continue
		}
		t := words[i+1]
		if t == "(" || keywords[strings.ToLower(t)] {
			continue
		}
		s := source{table: t}
		j := i + 2
		if j < len(words) && words[j] == "(" {
			// A function, such as read_csv(…).
			continue
		}
		if j < len(words) && strings.ToLower(words[j]) == "as" {
			j++
		}
		if j < len(words) && !keywords[strings.ToLower(words[j])] && !strings.ContainsAny(words[j], "(),;") && strings.ToLower(words[j]) != "as" {
			s.alias = words[j]
		}
		out = append(out, s)
	}
	return out
}

// clean blanks out string literals and comments, keeping the SQL's shape:
// each literal becomes ” and each comment a space.
func clean(sql string) string {
	var b strings.Builder
	for i := 0; i < len(sql); i++ {
		switch {
		case sql[i] == '\'':
			j := i + 1
			for j < len(sql) {
				if sql[j] == '\'' {
					if j+1 < len(sql) && sql[j+1] == '\'' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			b.WriteString("''")
			i = j
		case sql[i] == '-' && i+1 < len(sql) && sql[i+1] == '-':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
			if i < len(sql) {
				b.WriteByte('\n')
			}
		case sql[i] == '/' && i+1 < len(sql) && sql[i+1] == '*':
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				i = len(sql)
			} else {
				i += end + 3
			}
			b.WriteByte(' ')
		default:
			b.WriteByte(sql[i])
		}
	}
	return b.String()
}

// reads lists the tables a model's SQL reads, without CTE names.
func reads(sql, schema string) []string {
	text := clean(sql)
	ctes := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?i)(?:\bwith\s+|,\s*)([A-Za-z_][A-Za-z0-9_]*)\s+as\s*\(`).FindAllStringSubmatch(text, -1) {
		ctes[strings.ToLower(m[1])] = true
	}
	out := []string{}
	for _, ref := range sources(text) {
		ref := strings.ToLower(ref.table)
		if ctes[ref] || keywords[ref] {
			continue
		}
		if name := qualify(ref, schema); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

var filePath = regexp.MustCompile(`(?i)\b(from|join)\s+'[^']*'`)

var storedFile = regexp.MustCompile(`'(?:storage://|s3:///)([^']+)'`)

// files are the storage files a DuckDB model reads, storage://path.
func files(sql string) []string {
	out := []string{}
	for _, x := range storedFile.FindAllStringSubmatch(sql, -1) {
		if f := "storage://" + x[1]; !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// lineage maps a model's output columns to the source columns they use,
// from its outermost SELECT list. Columns reached through * or functions
// of whole rows are not resolved.
func lineage(sql, schema string) map[string][]string {
	out := map[string][]string{}
	text := clean(sql)
	// The outermost SELECT: after any CTEs, the last SELECT at depth 0.
	depth, start, end := 0, -1, -1
	lower := strings.ToLower(text)
	for i := 0; i < len(lower); i++ {
		switch lower[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 && strings.HasPrefix(lower[i:], "select") && (i == 0 || !isWord(lower[i-1])) {
			start = i + len("select")
		}
		if depth == 0 && start >= 0 && i > start && strings.HasPrefix(lower[i:], "from") && !isWord(lower[i-1]) && (i+4 >= len(lower) || !isWord(lower[i+4])) {
			end = i
			break
		}
	}
	if start < 0 || end < 0 {
		return out
	}
	// Aliases of the tables in the outer FROM.
	aliases := map[string]string{}
	var tables []string
	for _, ref := range sources(text[end:]) {
		name := qualify(strings.ToLower(ref.table), schema)
		tables = append(tables, name)
		aliases[strings.ToLower(ref.table)] = name
		if a := strings.ToLower(ref.alias); a != "" {
			aliases[a] = name
		}
		if parts := strings.Split(name, "."); len(parts) == 2 {
			aliases[parts[1]] = name
		}
	}
	for _, item := range splitTop(text[start:end]) {
		item = strings.TrimSpace(item)
		if item == "" || item == "*" || strings.HasSuffix(item, ".*") {
			continue
		}
		name := ""
		if m := regexp.MustCompile(`(?i)\s+as\s+"?([A-Za-z_][A-Za-z0-9_]*)"?\s*$`).FindStringSubmatchIndex(item); m != nil {
			name = item[m[2]:m[3]]
			item = item[:m[0]]
		} else if m := regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*$`).FindStringSubmatch(item); m != nil {
			name = m[1]
		}
		if name == "" {
			continue
		}
		name = strings.ToLower(name)
		refs := []string{}
		for _, r := range regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\.([A-Za-z_][A-Za-z0-9_]*)\b`).FindAllStringSubmatch(item, -1) {
			if t, ok := aliases[strings.ToLower(r[1])]; ok {
				if c := t + "." + strings.ToLower(r[2]); !slices.Contains(refs, c) {
					refs = append(refs, c)
				}
			}
		}
		if len(refs) == 0 && len(tables) == 1 {
			for _, w := range regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\b`).FindAllString(item, -1) {
				lw := strings.ToLower(w)
				if !sqlWords[lw] && !regexp.MustCompile(`^\d`).MatchString(lw) {
					if c := tables[0] + "." + lw; !slices.Contains(refs, c) {
						refs = append(refs, c)
					}
				}
			}
		}
		sort.Strings(refs)
		out[name] = refs
	}
	return out
}

// sqlWords are function names and keywords that are not columns.
var sqlWords = map[string]bool{"sum": true, "count": true, "avg": true, "min": true, "max": true, "coalesce": true, "case": true, "when": true, "then": true,
	"else": true, "end": true, "and": true, "or": true, "not": true, "null": true, "is": true, "distinct": true, "date_trunc": true, "cast": true, "as": true,
	"round": true, "lower": true, "upper": true, "now": true, "current_date": true, "interval": true, "in": true, "true": true, "false": true, "extract": true,
	"day": true, "month": true, "year": true, "hour": true, "text": true, "numeric": true, "integer": true, "bigint": true, "date": true, "timestamptz": true,
	"filter": true, "where": true, "over": true, "partition": true, "by": true, "nullif": true, "abs": true, "length": true, "concat": true, "string_agg": true}

func isWord(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// splitTop splits by commas outside parentheses.
func splitTop(s string) []string {
	var out []string
	depth, last := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[last:i])
				last = i + 1
			}
		}
	}
	return append(out, s[last:])
}

// Graph orders models so each runs after those it reads, and links them.
func Graph(models []Model) ([]Model, error) {
	byName := map[string]int{}
	for i, m := range models {
		if j, dup := byName[m.Name]; dup {
			return nil, fmt.Errorf("%s and %s both build %s", models[j].Action, m.Action, m.Name)
		}
		byName[m.Name] = i
	}
	for i := range models {
		models[i].Upstream = []string{}
		for _, r := range models[i].Reads {
			if _, ok := byName[r]; ok && r != models[i].Name {
				if models[byName[r]].Lake && models[i].Engine != "duckdb" {
					return nil, fmt.Errorf("%s reads %s, a DuckLake table; only DuckDB models read those", models[i].Action, r)
				}
				models[i].Upstream = append(models[i].Upstream, r)
			}
		}
	}
	var ordered []Model
	state := map[string]int{}
	var visit func(name string, path []string) error
	visit = func(name string, path []string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("models depend on each other in a cycle: %s", strings.Join(append(path, name), " → "))
		case 2:
			return nil
		}
		state[name] = 1
		m := models[byName[name]]
		for _, u := range m.Upstream {
			if err := visit(u, append(path, name)); err != nil {
				return err
			}
		}
		state[name] = 2
		ordered = append(ordered, m)
		return nil
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := visit(n, nil); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

// Downstream lists models that depend, directly or not, on any of names.
func Downstream(models []Model, names []string) []string {
	out := append([]string{}, names...)
	for changed := true; changed; {
		changed = false
		for _, m := range models {
			if slices.Contains(out, m.Name) {
				continue
			}
			for _, u := range m.Upstream {
				if slices.Contains(out, u) {
					out = append(out, m.Name)
					changed = true
					break
				}
			}
		}
	}
	return out
}
