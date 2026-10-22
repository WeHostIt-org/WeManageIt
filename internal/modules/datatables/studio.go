package datatables

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Database Studio: schemas, tables and columns, browsing and editing rows
// by primary key, and schema changes built from a form. Every name is
// checked and quoted, and values are parameters: the studio never sends
// SQL a person typed except through the query console.

// Schema is a schema with its tables.
type Schema struct {
	Name   string  `json:"name"`
	Tables []Table `json:"tables"`
}

// Table is a table or view.
type Table struct {
	Name string `json:"name"`
	// Kind is table, view or materialized view.
	Kind string `json:"kind"`
	// Rows is PostgreSQL's estimate; -1 when it has none yet.
	Rows    int64    `json:"rows"`
	Columns []Field  `json:"columns"`
	Key     []string `json:"key"`
}

// Field is a column.
type Field struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Nullable bool    `json:"nullable"`
	Default  *string `json:"default"`
}

// introspect lists the schemas of the search path with their tables and
// columns. Database Studio stays within them; the SQL console reaches what
// the database user may.
func (m *Module) introspect(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "developer"); !ok {
		return
	}
	ctx := r.Context()
	conn, c, err := m.connect(ctx, r.PathValue("id"), "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(ctx, `SELECT n.nspname,c.relname,CASE c.relkind WHEN 'r' THEN 'table' WHEN 'p' THEN 'table' WHEN 'v' THEN 'view' ELSE 'materialized view' END,
 c.reltuples::bigint,a.attname,format_type(a.atttypid,a.atttypmod),NOT a.attnotnull,pg_get_expr(d.adbin,d.adrelid),
 COALESCE(a.attnum=ANY(i.indkey),false)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 LEFT JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 LEFT JOIN pg_attrdef d ON d.adrelid=c.oid AND d.adnum=a.attnum
 LEFT JOIN pg_index i ON i.indrelid=c.oid AND i.indisprimary
 WHERE c.relkind IN ('r','p','v','m') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%'
 AND n.nspname=ANY($1)
 ORDER BY n.nspname,c.relname,a.attnum`, c.SearchPath)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	defer rows.Close()
	out := []Schema{}
	for _, s := range c.SearchPath {
		out = append(out, Schema{Name: s, Tables: []Table{}})
	}
	for rows.Next() {
		var schema, table, kind string
		var estimate int64
		var column, typ *string
		var nullable *bool
		var def *string
		var key bool
		if err := rows.Scan(&schema, &table, &kind, &estimate, &column, &typ, &nullable, &def, &key); err != nil {
			platform.Error(w, 500, "Could not read the schema")
			return
		}
		i := slices.IndexFunc(out, func(s Schema) bool { return s.Name == schema })
		if i < 0 {
			out = append(out, Schema{Name: schema, Tables: []Table{}})
			i = len(out) - 1
		}
		tables := out[i].Tables
		if len(tables) == 0 || tables[len(tables)-1].Name != table {
			tables = append(tables, Table{Name: table, Kind: kind, Rows: estimate, Columns: []Field{}, Key: []string{}})
		}
		t := &tables[len(tables)-1]
		if column != nil {
			t.Columns = append(t.Columns, Field{Name: *column, Type: *typ, Nullable: *nullable, Default: def})
			if key {
				t.Key = append(t.Key, *column)
			}
		}
		out[i].Tables = tables
	}
	platform.JSON(w, 200, out)
}

// target is a checked schema.table of the search path.
func target(path []string, schema, table string) (string, error) {
	if !identifier.MatchString(schema) || !identifier.MatchString(table) {
		return "", errors.New("Name a schema and a table: letters, digits and underscores")
	}
	if !slices.Contains(path, schema) {
		return "", errors.New("Database Studio works in the workspace's schemas: " + strings.Join(path, ", "))
	}
	return pgx.Identifier{schema, table}.Sanitize(), nil
}

// rows browses a table, newest key last, with an optional equality filter.
func (m *Module) rows(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "developer"); !ok {
		return
	}
	q := r.URL.Query()
	cfg, _, _ := m.load(r.Context(), r.PathValue("id"))
	name, err := target(cfg.SearchPath, q.Get("schema"), q.Get("table"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > maxRows {
		limit = 100
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	sql := "SELECT * FROM " + name
	var params []any
	if col := q.Get("where"); col != "" {
		if !identifier.MatchString(col) {
			platform.Error(w, 400, "Filter by a column name")
			return
		}
		sql += " WHERE " + pgx.Identifier{col}.Sanitize() + "::text=$1"
		params = append(params, q.Get("equals"))
	}
	if order := q.Get("order"); order != "" {
		if !identifier.MatchString(order) {
			platform.Error(w, 400, "Order by a column name")
			return
		}
		sql += " ORDER BY " + pgx.Identifier{order}.Sanitize()
		if q.Get("descending") == "1" {
			sql += " DESC"
		}
	}
	sql += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)
	ctx := r.Context()
	conn, _, err := m.connect(ctx, r.PathValue("id"), "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	out, err := run(ctx, conn, sql, params, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	full := q.Get("schema") + "." + q.Get("table")
	out.Reads = []string{full}
	m.record(ctx, r.PathValue("id"), out.Reads, nil, nil, workspaces.Caller(ctx).Username)
	platform.JSON(w, 200, out)
}

// RowInput inserts (POST), updates (PUT) or deletes (DELETE) one row. Key
// names the row by its primary key's columns.
type RowInput struct {
	Schema string         `json:"schema"`
	Table  string         `json:"table"`
	Key    map[string]any `json:"key"`
	Values map[string]any `json:"values"`
}

func columns(values map[string]any) ([]string, error) {
	names := make([]string, 0, len(values))
	for k := range values {
		if !identifier.MatchString(k) {
			return nil, errors.New("Column names are letters, digits and underscores")
		}
		names = append(names, k)
	}
	slices.Sort(names)
	return names, nil
}

func (m *Module) editRow(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "developer"); !ok {
		return
	}
	var in RowInput
	if !platform.Decode(w, r, &in) {
		return
	}
	cfg, _, _ := m.load(r.Context(), r.PathValue("id"))
	name, err := target(cfg.SearchPath, in.Schema, in.Table)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var sql string
	var params []any
	where := func() (string, error) {
		keys, err := columns(in.Key)
		if err != nil || len(keys) == 0 {
			return "", errors.New("Name the row by its primary key")
		}
		parts := []string{}
		for _, k := range keys {
			params = append(params, in.Key[k])
			parts = append(parts, fmt.Sprintf("%s=$%d", pgx.Identifier{k}.Sanitize(), len(params)))
		}
		return " WHERE " + strings.Join(parts, " AND "), nil
	}
	values, err := columns(in.Values)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	switch r.Method {
	case "POST":
		if len(values) == 0 {
			sql = "INSERT INTO " + name + " DEFAULT VALUES RETURNING *"
			break
		}
		cols, marks := []string{}, []string{}
		for _, v := range values {
			params = append(params, in.Values[v])
			cols = append(cols, pgx.Identifier{v}.Sanitize())
			marks = append(marks, fmt.Sprintf("$%d", len(params)))
		}
		sql = "INSERT INTO " + name + " (" + strings.Join(cols, ",") + ") VALUES (" + strings.Join(marks, ",") + ") RETURNING *"
	case "PUT":
		if len(values) == 0 {
			platform.Error(w, 400, "Give the values to change")
			return
		}
		sets := []string{}
		for _, v := range values {
			params = append(params, in.Values[v])
			sets = append(sets, fmt.Sprintf("%s=$%d", pgx.Identifier{v}.Sanitize(), len(params)))
		}
		clause, err := where()
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		sql = "UPDATE " + name + " SET " + strings.Join(sets, ",") + clause + " RETURNING *"
	case "DELETE":
		clause, err := where()
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		sql = "DELETE FROM " + name + clause + " RETURNING *"
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	conn, _, err := m.connect(ctx, ws, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	out, err := run(ctx, conn, sql, params, false)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if r.Method != "POST" && len(out.Rows) != 1 {
		platform.Error(w, 409, fmt.Sprintf("The key matched %d rows; nothing was changed", len(out.Rows)))
		return
	}
	out.Writes = []string{in.Schema + "." + in.Table}
	m.record(ctx, ws, nil, out.Writes, nil, workspaces.Caller(ctx).Username)
	platform.Audit(m.DB, r, "workspace.datatables.row", ws+"/"+in.Schema+"."+in.Table, strings.ToLower(r.Method))
	platform.JSON(w, 200, out)
}

// ChangeInput is a schema change, built into DDL by Core. Preview returns
// the statement without running it.
type ChangeInput struct {
	// Action is create_schema, create_table, add_column, drop_column,
	// rename_column, drop_table or rename_table.
	Action  string `json:"action"`
	Schema  string `json:"schema"`
	Table   string `json:"table"`
	Columns []struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Nullable bool   `json:"nullable"`
		Default  string `json:"default"`
		Key      bool   `json:"key"`
	} `json:"columns"`
	Column  string `json:"column"`
	NewName string `json:"newName"`
	Preview bool   `json:"preview"`
}

// ChangeResult is the statement, and whether it ran.
type ChangeResult struct {
	SQL     string `json:"sql"`
	Applied bool   `json:"applied"`
}

// Types are the column types the form offers; others go through the
// query console.
var Types = []string{"text", "varchar(255)", "integer", "bigint", "smallint", "numeric", "real", "double precision", "boolean",
	"date", "timestamp", "timestamptz", "time", "interval", "uuid", "jsonb", "json", "bytea", "inet", "serial", "bigserial", "text[]", "integer[]"}

// defaults are the column defaults the form offers.
var defaults = map[string]string{"": "", "now()": "now()", "gen_random_uuid()": "gen_random_uuid()", "true": "true", "false": "false", "0": "0", "''": "''", "'{}'::jsonb": "'{}'::jsonb"}

func (in ChangeInput) statement(path []string) (string, error) {
	column := func(c struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Nullable bool   `json:"nullable"`
		Default  string `json:"default"`
		Key      bool   `json:"key"`
	}) (string, error) {
		if !identifier.MatchString(c.Name) {
			return "", errors.New("Column names are letters, digits and underscores")
		}
		if !slices.Contains(Types, c.Type) {
			return "", fmt.Errorf("Column %s: choose one of the offered types", c.Name)
		}
		def, ok := defaults[c.Default]
		if !ok {
			return "", fmt.Errorf("Column %s: choose one of the offered defaults", c.Name)
		}
		s := pgx.Identifier{c.Name}.Sanitize() + " " + c.Type
		if !c.Nullable {
			s += " NOT NULL"
		}
		if def != "" {
			s += " DEFAULT " + def
		}
		return s, nil
	}
	switch in.Action {
	case "create_schema":
		if !identifier.MatchString(in.Schema) {
			return "", errors.New("Schema names are letters, digits and underscores")
		}
		return "CREATE SCHEMA " + pgx.Identifier{in.Schema}.Sanitize(), nil
	}
	name, err := target(path, in.Schema, in.Table)
	if err != nil {
		return "", err
	}
	switch in.Action {
	case "create_table":
		if len(in.Columns) == 0 || len(in.Columns) > 100 {
			return "", errors.New("Give the table 1 to 100 columns")
		}
		parts, keys := []string{}, []string{}
		for _, c := range in.Columns {
			s, err := column(c)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
			if c.Key {
				keys = append(keys, pgx.Identifier{c.Name}.Sanitize())
			}
		}
		if len(keys) > 0 {
			parts = append(parts, "PRIMARY KEY ("+strings.Join(keys, ", ")+")")
		}
		return "CREATE TABLE " + name + " (\n  " + strings.Join(parts, ",\n  ") + "\n)", nil
	case "add_column":
		if len(in.Columns) != 1 {
			return "", errors.New("Add one column at a time")
		}
		s, err := column(in.Columns[0])
		if err != nil {
			return "", err
		}
		return "ALTER TABLE " + name + " ADD COLUMN " + s, nil
	case "drop_column":
		if !identifier.MatchString(in.Column) {
			return "", errors.New("Name the column to drop")
		}
		return "ALTER TABLE " + name + " DROP COLUMN " + pgx.Identifier{in.Column}.Sanitize(), nil
	case "rename_column":
		if !identifier.MatchString(in.Column) || !identifier.MatchString(in.NewName) {
			return "", errors.New("Name the column and its new name")
		}
		return "ALTER TABLE " + name + " RENAME COLUMN " + pgx.Identifier{in.Column}.Sanitize() + " TO " + pgx.Identifier{in.NewName}.Sanitize(), nil
	case "rename_table":
		if !identifier.MatchString(in.NewName) {
			return "", errors.New("Give the table's new name")
		}
		return "ALTER TABLE " + name + " RENAME TO " + pgx.Identifier{in.NewName}.Sanitize(), nil
	case "drop_table":
		return "DROP TABLE " + name, nil
	}
	return "", errors.New("Choose a schema change")
}

func (m *Module) change(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "developer"); !ok {
		return
	}
	var in ChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	cfg, _, _ := m.load(r.Context(), r.PathValue("id"))
	sql, err := in.statement(cfg.SearchPath)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Preview {
		platform.JSON(w, 200, ChangeResult{SQL: sql})
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	conn, _, err := m.connect(ctx, ws, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	if _, err = conn.Exec(ctx, sql); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Table != "" {
		m.record(ctx, ws, nil, []string{in.Schema + "." + in.Table}, nil, workspaces.Caller(ctx).Username)
	}
	platform.Audit(m.DB, r, "workspace.datatables.change", ws+"/"+in.Action, "success")
	platform.JSON(w, 200, ChangeResult{SQL: sql, Applied: true})
}
