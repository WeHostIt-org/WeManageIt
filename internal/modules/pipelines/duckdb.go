package pipelines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DuckDB models run in a container, connected to the workspace's data
// tables (data), its DuckLake (lake), its storage and the macro libraries
// they use. One that builds a data table stages its rows there, and Core
// tests and publishes them like any other model's. One that builds a
// DuckLake table is tested and published by its own script, in one
// transaction of the lake.

var readsLake = regexp.MustCompile(`(?i)\blake\s*\.`)

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func name3(catalog, model string) string {
	schema, table, _ := strings.Cut(model, ".")
	if catalog == lakeSchema {
		return pgx.Identifier{lakeSchema, table}.Sanitize()
	}
	return pgx.Identifier{catalog, schema, table}.Sanitize()
}

// duckdbHead is what every DuckDB model starts with: what it is connected
// to, and where bare table names are looked up.
func (m *Module) duckdbHead(ctx context.Context, p Pipeline, md Model) string {
	var b strings.Builder
	b.WriteString("-- @attach data\n")
	if md.Lake || readsLake.MatchString(clean(md.SQL)) {
		b.WriteString("-- @attach lake\n")
	}
	if len(md.Uses) > 0 {
		b.WriteString("-- @use " + strings.Join(md.Uses, ", ") + "\n")
	}
	var path []string
	_ = m.DB.QueryRow(ctx, `SELECT search_path FROM workspace_datatables WHERE workspace_id::text=$1`, p.WorkspaceID).Scan(&path)
	if len(path) == 0 {
		path = []string{"public"}
	}
	parts := []string{}
	for _, s := range path {
		parts = append(parts, "data."+pgx.Identifier{s}.Sanitize())
	}
	b.WriteString("SET search_path=" + literal(strings.Join(append(parts, "memory.main"), ",")) + ";\n")
	for _, req := range md.Requires {
		if strings.HasPrefix(req.Table, lakeSchema+".") {
			b.WriteString("SELECT " + quoteAll(req.Columns) + " FROM " + name3(lakeSchema, req.Table) + " LIMIT 0;\n")
		}
	}
	return b.String()
}

// bound puts a partition's bounds into a model's SQL, as texts.
func bound(sql string, params []any) string {
	if len(params) == 0 {
		return sql
	}
	start, end := literal(fmt.Sprint(params[0])), literal(fmt.Sprint(params[len(params)-1]))
	return strings.NewReplacer("{{partition_start}}", start, "{{partition_end}}", end, "{{partition}}", start).Replace(sql)
}

// failure keeps the last error a DuckDB run printed.
type failure struct {
	out  io.Writer
	line []byte
	last string
}

var duckdbError = regexp.MustCompile(`^[A-Z][A-Za-z ]*Error: (.+)$`)

func (f *failure) Write(p []byte) (int, error) {
	f.line = append(f.line, p...)
	for {
		i := bytes.IndexByte(f.line, '\n')
		if i < 0 {
			break
		}
		if x := duckdbError.FindSubmatch(bytes.TrimSpace(f.line[:i])); x != nil {
			f.last = string(x[1])
		}
		f.line = f.line[i+1:]
	}
	return f.out.Write(p)
}

// runDuckDB runs a model's script and reads the row it wrote as result.
func (m *Module) runDuckDB(ctx context.Context, md Model, script string, result any, out io.Writer) error {
	if m.DuckDB == nil {
		return errors.New("DuckDB scripts are not available")
	}
	f := &failure{out: out}
	raw, err := m.DuckDB(ctx, md.ActionID, script, f)
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) == nil && len(rows) > 0 {
		_ = json.Unmarshal(rows[len(rows)-1], result)
	} else if err == nil {
		err = errors.New("the DuckDB run returned nothing")
	}
	_, _ = f.Write([]byte("\n"))
	if err != nil && f.last != "" {
		err = errors.New(f.last)
	}
	return err
}

// stageDuckDB runs a model that builds a data table, into a table of its
// own beside it. The caller drops that table.
func (m *Module) stageDuckDB(ctx context.Context, conn *pgx.Conn, p Pipeline, md Model, params []any, runID string, out io.Writer) (string, error) {
	schema, _, _ := strings.Cut(md.Name, ".")
	table := "wmi_stage_" + strings.ReplaceAll(runID, "-", "")[:16]
	staging := pgx.Identifier{schema, table}.Sanitize()
	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS `+staging); err != nil {
		return "", err
	}
	target := pgx.Identifier{"data", schema, table}.Sanitize()
	script := m.duckdbHead(ctx, p, md) +
		"CREATE TABLE " + target + " AS\n" + bound(md.SQL, params) + "\n;\n" +
		"COPY (SELECT count(*) AS rows FROM " + target + ") TO '/work/result.json' (FORMAT json, ARRAY true);\n"
	var result struct{ Rows int64 }
	if err := m.runDuckDB(ctx, md, script, &result, out); err != nil {
		return staging, fmt.Errorf("the model's SQL failed: %w", err)
	}
	return staging, nil
}

// duckdbTypes are DuckDB's names for the types a contract may name.
var duckdbTypes = map[string]string{"text": "VARCHAR", "varchar": "VARCHAR", "numeric": "DECIMAL", "real": "FLOAT", "double precision": "DOUBLE",
	"timestamptz": "TIMESTAMP WITH TIME ZONE", "timestamp without time zone": "TIMESTAMP", "json": "JSON", "jsonb": "JSON", "bytea": "BLOB"}

// lakeTest counts the staged rows that break a data test, in DuckDB.
func lakeTest(t Test) string {
	cols := quoteAll(t.Columns)
	switch t.Kind {
	case "unique":
		return `SELECT count(*) FROM (SELECT ` + cols + ` FROM wmi_stage GROUP BY ` + cols + ` HAVING count(*) > 1)`
	case "not_null":
		parts := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			parts[i] = pgx.Identifier{c}.Sanitize() + " IS NULL"
		}
		return `SELECT count(*) FROM wmi_stage WHERE ` + strings.Join(parts, " OR ")
	case "accepted_values":
		values := make([]string, len(t.Values))
		for i, v := range t.Values {
			values[i] = literal(v)
		}
		return `SELECT count(*) FROM wmi_stage WHERE ` + cols + ` IS NOT NULL AND CAST(` + cols + ` AS VARCHAR) NOT IN (` + strings.Join(values, ", ") + `)`
	}
	parts := strings.Split(t.Ref, ".")
	catalog := "data"
	if parts[0] == lakeSchema {
		catalog = lakeSchema
	}
	return `SELECT count(*) FROM wmi_stage s WHERE s.` + cols + ` IS NOT NULL AND NOT EXISTS (SELECT 1 FROM ` + name3(catalog, parts[0]+"."+parts[1]) + ` r WHERE r.` + pgx.Identifier{parts[2]}.Sanitize() + ` = s.` + cols + `)`
}

// lakeScript stages, checks, tests and publishes a DuckLake model.
func lakeScript(head string, md Model, params []any) string {
	var b strings.Builder
	b.WriteString(head)
	b.WriteString("CREATE TEMP TABLE wmi_stage AS\n" + bound(md.SQL, params) + "\n;\n")
	check := func(when, message string) {
		b.WriteString("SELECT CASE WHEN " + when + " THEN error(" + literal(message) + ") END AS \"check\";\n")
	}
	column := func(name string) string {
		return `(SELECT data_type FROM duckdb_columns() WHERE database_name='temp' AND table_name='wmi_stage' AND column_name=` + literal(name) + `)`
	}
	for _, c := range md.Contract {
		typ := strings.ToUpper(c.Type)
		if t := duckdbTypes[c.Type]; t != "" {
			typ = t
		}
		check(column(c.Name)+" IS NULL", "the contract names "+c.Name+", which the SQL does not return")
		check(column(c.Name)+" <> "+literal(typ)+" AND NOT starts_with("+column(c.Name)+", "+literal(typ+"(")+")", "the contract says "+c.Name+" is "+c.Type+", the SQL returns another type")
	}
	for _, k := range append(append([]string{}, md.Key...), partitionColumn(md)...) {
		check(column(k)+" IS NULL", "the SQL returns no column "+k)
	}
	tests := make([]string, len(md.Tests))
	for i, t := range md.Tests {
		tests[i] = "(" + lakeTest(t) + ")"
	}
	const columns = `(SELECT list({name: column_name, type: lower(data_type)} ORDER BY column_index) FROM duckdb_columns() WHERE database_name='temp' AND table_name='wmi_stage')`
	b.WriteString("CREATE TEMP TABLE wmi_tests AS SELECT CAST([" + strings.Join(tests, ", ") + "] AS BIGINT[]) AS failing;\n")
	result := func(rows string, published bool) {
		fmt.Fprintf(&b, "COPY (SELECT %s AS columns, (SELECT failing FROM wmi_tests) AS failing, %s AS rows, %t AS published) TO '/work/result.json' (FORMAT json, ARRAY true);\n", columns, rows, published)
	}
	result("0", false)
	check("(SELECT list_sum(failing) FROM wmi_tests) > 0", "data tests failed")
	if md.Materialize == "merge" {
		check("("+lakeTest(Test{Kind: "unique", Columns: md.Key})+") > 0", "the SQL returns more than one row for a key")
	}
	target := name3(lakeSchema, md.Name)
	b.WriteString("BEGIN;\n")
	where := ""
	if md.Partition != nil && md.Materialize == "table" {
		col := pgx.Identifier{md.Partition.Column}.Sanitize()
		where = " WHERE CAST(" + col + " AS VARCHAR) = " + literal(fmt.Sprint(params[0]))
		if md.Partition.Grain != "key" {
			where = " WHERE " + col + " >= CAST(" + literal(fmt.Sprint(params[0])) + " AS DATE) AND " + col + " < CAST(" + literal(fmt.Sprint(params[1])) + " AS DATE)"
		}
	}
	switch {
	case md.Materialize == "table" && md.Partition == nil:
		b.WriteString("DROP TABLE IF EXISTS " + target + ";\nCREATE TABLE " + target + " AS SELECT * FROM wmi_stage;\n")
	case md.Materialize == "merge":
		match := []string{}
		for _, k := range md.Key {
			q := pgx.Identifier{k}.Sanitize()
			match = append(match, "t."+q+" = s."+q)
		}
		b.WriteString("CREATE TABLE IF NOT EXISTS " + target + " AS SELECT * FROM wmi_stage LIMIT 0;\n" +
			"MERGE INTO " + target + " AS t USING wmi_stage AS s ON (" + strings.Join(match, " AND ") + ") WHEN MATCHED THEN UPDATE BY NAME WHEN NOT MATCHED THEN INSERT BY NAME;\n")
	default:
		b.WriteString("CREATE TABLE IF NOT EXISTS " + target + " AS SELECT * FROM wmi_stage LIMIT 0;\n")
		if where != "" {
			b.WriteString("DELETE FROM " + target + where + ";\n")
		}
		b.WriteString("INSERT INTO " + target + " BY NAME SELECT * FROM wmi_stage;\n")
	}
	b.WriteString("COMMIT;\n")
	result("(SELECT count(*) FROM "+target+where+")", true)
	return b.String()
}

func (m *Module) materializeLake(ctx context.Context, p Pipeline, md Model, part string, params []any, step ModelRun, label string, out io.Writer) ModelRun {
	var result struct {
		Columns   []Column
		Failing   []int64
		Rows      int64
		Published bool
	}
	err := m.runDuckDB(ctx, md, lakeScript(m.duckdbHead(ctx, p, md), md, params), &result, out)
	if result.Columns != nil {
		step.Columns = result.Columns
	}
	for i, n := range result.Failing {
		if i < len(md.Tests) {
			step.Tests = append(step.Tests, TestResult{Test: md.Tests[i], Passed: n == 0, Failing: n})
			if n > 0 {
				fmt.Fprintf(out, "%s: test %s(%s) failed for %d row(s)\n", label, md.Tests[i].Kind, strings.Join(md.Tests[i].Columns, ","), n)
			}
		}
	}
	switch {
	case !result.Published && slices.ContainsFunc(result.Failing, func(n int64) bool { return n > 0 }):
		step.Error = "data tests failed; the previous version is kept"
		fmt.Fprintf(out, "%s: not published, the previous version is kept\n", label)
		return step
	case err != nil:
		step.Error = err.Error()
		fmt.Fprintf(out, "%s: failed: %s\n", label, err)
		return step
	}
	m.built(ctx, p, md, part, result.Rows, &step)
	fmt.Fprintf(out, "%s: %s in DuckLake, %d row(s)\n", label, md.Materialize, result.Rows)
	return step
}
