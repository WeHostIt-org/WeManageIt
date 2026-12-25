package flows

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	mssql "github.com/microsoft/go-mssqldb"

	"wemanageit/internal/netguard"
)

// The Database node runs SQL on a PostgreSQL, MySQL, MariaDB or SQL
// Server Connection Resource. Values are always bound as parameters, never
// written into the SQL; table and column names are checked and quoted for
// the database's dialect. Rows become items.

func init() { registerNode(databaseNode{}) }

type databaseNode struct{}

var (
	dbKinds      = []string{"postgresql", "mysql", "mssql"}
	dbOperations = []string{"executeQuery", "select", "insert", "update", "upsert", "delete"}
	dbOperators  = []string{"equals", "notEquals", "gt", "gte", "lt", "lte", "like", "notLike", "isNull", "isNotNull"}
	dbDataModes  = []string{"autoMap", "columns", "mapping"}
	// sqlName is a table, schema or column name the node accepts.
	sqlName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]{0,127}$`)
)

const (
	maxDBRows        = 10000
	maxDBBytes       = 16 << 20
	defaultDBTimeout = 30
	maxDBTimeout     = 300
	defaultDBLimit   = 100
	dbBatchRows      = 100
)

func (databaseNode) Spec() NodeSpec {
	tables := show("operation", []string{"select", "insert", "update", "upsert", "delete"})
	writes := show("operation", []string{"insert", "update", "upsert"})
	return NodeSpec{Type: "core.database", Version: 1, Title: "Database", Group: "core", Mode: "once", Icon: "database", Docs: "flow-nodes/database.md",
		Description: "Runs SQL on a PostgreSQL, MySQL, MariaDB or SQL Server Connection Resource: a query with bound parameters, or a select, insert, update, upsert or delete on a table. Rows become items.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Database", Types: dbKinds, Required: true}},
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: dbOperations, Default: "executeQuery", Required: true, Choices: []Choice{
				{Value: "executeQuery", Label: "Execute Query"}, {Value: "select", Label: "Select"}, {Value: "insert", Label: "Insert"},
				{Value: "update", Label: "Update"}, {Value: "upsert", Label: "Upsert"}, {Value: "delete", Label: "Delete"}}},
			{Name: "query", Label: "Query", Type: "code", ShowWhen: show("operation", "executeQuery"),
				Description: "SQL text, never an expression. Mark values with $1, $2 … on PostgreSQL, ? on MySQL and MariaDB, or @p1, @p2 … on SQL Server, and give them under Query parameters."},
			{Name: "queryParameters", Label: "Query parameters", Type: "list", ShowWhen: show("operation", "executeQuery"),
				Description: "Bound to the query's placeholders in order. Each can be an expression, such as {{ $json.id }}.",
				Fields:      []ParamSpec{{Name: "value", Label: "Value", Type: "string"}}},
			{Name: "queryMode", Label: "Run the query", Type: "options", Options: []string{"once", "perItem"}, Default: "once", ShowWhen: show("operation", "executeQuery"),
				Choices: []Choice{{Value: "once", Label: "Once, with the first item"}, {Value: "perItem", Label: "Once for each item"}}},
			{Name: "schema", Label: "Schema", Type: "string", ShowWhen: tables, Description: "Empty uses the connection's default schema."},
			{Name: "table", Label: "Table", Type: "string", ShowWhen: tables},
			{Name: "columns", Label: "Columns", Type: "fieldList", ShowWhen: show("operation", "select"), Description: "Empty selects every column."},
			{Name: "where", Label: "Conditions", Type: "list", ShowWhen: show("operation", []string{"select", "delete"}),
				Description: "All must hold. Delete needs at least one.",
				Fields: []ParamSpec{{Name: "column", Label: "Column", Type: "string", Required: true},
					{Name: "operator", Label: "Operator", Type: "options", Options: dbOperators, Default: "equals"},
					{Name: "value", Label: "Value", Type: "string"}}},
			{Name: "sort", Label: "Sort", Type: "sortFields", ShowWhen: show("operation", "select")},
			{Name: "limit", Label: "Limit", Type: "number", Default: defaultDBLimit, ShowWhen: show("operation", "select"), Description: "Up to 10,000 rows for each item."},
			{Name: "dataMode", Label: "Values", Type: "options", Options: dbDataModes, Default: "autoMap", ShowWhen: writes, Choices: []Choice{
				{Value: "autoMap", Label: "Every field of the item"}, {Value: "columns", Label: "Chosen fields of the item"}, {Value: "mapping", Label: "A value for each column"}}},
			{Name: "dataColumns", Label: "Fields", Type: "fieldList", ShowWhen: show("dataMode", "columns"), Description: "Item fields named like the columns they go into."},
			keyValueSpec("mapping", "Column values", show("dataMode", "mapping")),
			{Name: "matchColumns", Label: "Match on", Type: "fieldList", ShowWhen: show("operation", []string{"update", "upsert"}),
				Description: "The columns that find the row. Upsert on PostgreSQL and SQL Server matches on them; MySQL and MariaDB match on the table's primary or unique keys."},
			{Name: "insertMode", Label: "Insert", Type: "options", Options: []string{"perItem", "batch"}, Default: "perItem", ShowWhen: show("operation", "insert"),
				Choices: []Choice{{Value: "perItem", Label: "One statement for each item"}, {Value: "batch", Label: "Up to 100 rows for each statement"}}},
			{Name: "transaction", Label: "One transaction", Type: "boolean", Default: true,
				Description: "Run all of this node run's statements in one transaction, rolled back if one fails."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultDBTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (databaseNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (databaseNode) Check(n *Node, problem func(string, ...any)) {
	op := optionOr(n, "operation", "executeQuery")
	checkOption(n, "operation", dbOperations, problem)
	checkOption(n, "queryMode", []string{"once", "perItem"}, problem)
	checkOption(n, "dataMode", dbDataModes, problem)
	checkOption(n, "insertMode", []string{"perItem", "batch"}, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the database")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxDBTimeout) {
		problem("a timeout is 1 to %d seconds", maxDBTimeout)
	}
	if op == "executeQuery" {
		q := paramString(n, "query")
		switch {
		case strings.TrimSpace(q) == "":
			problem("write the query")
		case strings.Contains(q, "{{"):
			problem("the query is SQL, not an expression: give values under Query parameters")
		}
		return
	}
	for _, k := range []string{"schema", "table"} {
		if v := paramString(n, k); v != "" && !strings.Contains(v, "{{") && !validTableName(v, k == "table") {
			problem("%s: use letters, digits, _ and $, starting with a letter or _", k)
		}
	}
	if paramString(n, "table") == "" {
		problem("name the table")
	}
	if l, ok := n.Parameters["limit"].(float64); ok && (l < 1 || l > maxDBRows) {
		problem("a limit is 1 to %d", maxDBRows)
	}
	rows := listRows(n.Parameters["where"])
	for i, r := range rows {
		c := str(r["column"])
		if !strings.Contains(c, "{{") && !sqlName.MatchString(c) {
			problem("condition %d: name a column", i+1)
		}
		if o := str(r["operator"]); o != "" && !slices.Contains(dbOperators, o) {
			problem("condition %d: unknown operator %q", i+1, o)
		}
	}
	if op == "delete" && len(rows) == 0 {
		problem("Delete needs at least one condition")
	}
	if (op == "update" || op == "upsert") && len(stringList(n.Parameters["matchColumns"])) == 0 {
		problem("choose the columns to match on")
	}
}

// validTableName accepts a name, or for a table schema.table.
func validTableName(s string, dotted bool) bool {
	parts := []string{s}
	if dotted {
		parts = strings.Split(s, ".")
	}
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !sqlName.MatchString(p) {
			return false
		}
	}
	return true
}

// stringList reads a fieldList value.
func stringList(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s := strings.TrimSpace(str(e)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(x, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// sqlDialect writes SQL for one kind of database.
type sqlDialect string

func (d sqlDialect) quote(name string) string {
	switch d {
	case "mysql":
		return "`" + name + "`"
	case "mssql":
		return "[" + name + "]"
	}
	return `"` + name + `"`
}

// ident checks and quotes a column name.
func (d sqlDialect) ident(name string) (string, error) {
	if !sqlName.MatchString(name) {
		return "", fmt.Errorf("%q is not a column name the node accepts: use letters, digits, _ and $, starting with a letter or _", name)
	}
	return d.quote(name), nil
}

// placeholder is the nth (from 1) bound value's marker.
func (d sqlDialect) placeholder(n int) string {
	switch d {
	case "mysql":
		return "?"
	case "mssql":
		return "@p" + strconv.Itoa(n)
	}
	return "$" + strconv.Itoa(n)
}

// table is the quoted table name, with its schema.
func (d sqlDialect) table(schema, table string) (string, error) {
	if schema == "" && strings.Contains(table, ".") {
		schema, table, _ = strings.Cut(table, ".")
	}
	if !sqlName.MatchString(table) {
		return "", fmt.Errorf("%q is not a table name the node accepts: use letters, digits, _ and $, starting with a letter or _", table)
	}
	if schema == "" {
		return d.quote(table), nil
	}
	if !sqlName.MatchString(schema) {
		return "", fmt.Errorf("%q is not a schema name the node accepts", schema)
	}
	return d.quote(schema) + "." + d.quote(table), nil
}

// statement is SQL with its bound values.
type statement struct {
	sql  string
	args []any
}

func (s *statement) bind(d sqlDialect, v any) string {
	s.args = append(s.args, bindValue(v))
	return d.placeholder(len(s.args))
}

// bindValue turns an item's JSON value into a value drivers bind: whole
// numbers as integers, objects and lists as JSON text.
func bindValue(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int64:
		return x
	case int:
		return int64(x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
		return x
	}
	b, _ := json.Marshal(v)
	return string(b)
}

var sqlOperators = map[string]string{"equals": "=", "notEquals": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<=", "like": "LIKE", "notLike": "NOT LIKE"}

// where writes conditions: rows of {column, operator, value}, all of which
// must hold.
func (d sqlDialect) where(s *statement, rows []map[string]any) (string, error) {
	var parts []string
	for i, r := range rows {
		col, err := d.ident(strings.TrimSpace(str(r["column"])))
		if err != nil {
			return "", fmt.Errorf("condition %d: %w", i+1, err)
		}
		switch op := cmpOr(str(r["operator"]), "equals"); op {
		case "isNull":
			parts = append(parts, col+" IS NULL")
		case "isNotNull":
			parts = append(parts, col+" IS NOT NULL")
		default:
			sym, ok := sqlOperators[op]
			if !ok {
				return "", fmt.Errorf("condition %d: unknown operator %q", i+1, op)
			}
			parts = append(parts, col+" "+sym+" "+s.bind(d, r["value"]))
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(parts, " AND "), nil
}

// selectSQL writes a Select.
func (d sqlDialect) selectSQL(table string, columns []string, where []map[string]any, sorts []map[string]any, limit int) (statement, error) {
	var s statement
	cols := "*"
	if len(columns) > 0 {
		quoted := make([]string, len(columns))
		for i, c := range columns {
			q, err := d.ident(c)
			if err != nil {
				return s, err
			}
			quoted[i] = q
		}
		cols = strings.Join(quoted, ", ")
	}
	w, err := d.where(&s, where)
	if err != nil {
		return s, err
	}
	var order []string
	for _, r := range sorts {
		q, err := d.ident(strings.TrimSpace(str(r["field"])))
		if err != nil {
			return s, fmt.Errorf("sort: %w", err)
		}
		if str(r["order"]) == "descending" {
			q += " DESC"
		}
		order = append(order, q)
	}
	b := strings.Builder{}
	b.WriteString("SELECT ")
	if d == "mssql" {
		b.WriteString("TOP (" + strconv.Itoa(limit) + ") ")
	}
	b.WriteString(cols + " FROM " + table + w)
	if len(order) > 0 {
		b.WriteString(" ORDER BY " + strings.Join(order, ", "))
	}
	if d != "mssql" {
		b.WriteString(" LIMIT " + strconv.Itoa(limit))
	}
	s.sql = b.String()
	return s, nil
}

// dbRow is the columns and values of one row to write, in order.
type dbRow struct {
	cols []string
	vals []any
}

func (r dbRow) value(col string) (any, bool) {
	for i, c := range r.cols {
		if c == col {
			return r.vals[i], true
		}
	}
	return nil, false
}

func (r dbRow) object() map[string]any {
	out := make(map[string]any, len(r.cols))
	for i, c := range r.cols {
		out[c] = r.vals[i]
	}
	return out
}

func (d sqlDialect) quoteAll(cols []string) (string, error) {
	out := make([]string, len(cols))
	for i, c := range cols {
		q, err := d.ident(c)
		if err != nil {
			return "", err
		}
		out[i] = q
	}
	return strings.Join(out, ", "), nil
}

// insertSQL writes an Insert of rows that have the same columns.
func (d sqlDialect) insertSQL(table string, rows []dbRow) (statement, error) {
	var s statement
	cols, err := d.quoteAll(rows[0].cols)
	if err != nil {
		return s, err
	}
	var values []string
	for _, r := range rows {
		marks := make([]string, len(r.vals))
		for i, v := range r.vals {
			marks[i] = s.bind(d, v)
		}
		values = append(values, "("+strings.Join(marks, ", ")+")")
	}
	s.sql = "INSERT INTO " + table + " (" + cols + ") VALUES " + strings.Join(values, ", ")
	return s, nil
}

// updateSQL writes an Update of the row matched by match.
func (d sqlDialect) updateSQL(table string, row dbRow, match []string) (statement, error) {
	var s statement
	var sets, conds []string
	for i, c := range row.cols {
		if slices.Contains(match, c) {
			continue
		}
		q, err := d.ident(c)
		if err != nil {
			return s, err
		}
		sets = append(sets, q+" = "+s.bind(d, row.vals[i]))
	}
	if len(sets) == 0 {
		return s, errors.New("the item has no values to update besides the match columns")
	}
	for _, m := range match {
		v, ok := row.value(m)
		if !ok {
			return s, fmt.Errorf("the item has no value for the match column %s", m)
		}
		q, err := d.ident(m)
		if err != nil {
			return s, err
		}
		if v == nil {
			conds = append(conds, q+" IS NULL")
		} else {
			conds = append(conds, q+" = "+s.bind(d, v))
		}
	}
	s.sql = "UPDATE " + table + " SET " + strings.Join(sets, ", ") + " WHERE " + strings.Join(conds, " AND ")
	return s, nil
}

// upsertSQL inserts a row, or updates the row its match columns find:
// ON CONFLICT on PostgreSQL, ON DUPLICATE KEY on MySQL and MariaDB, and
// MERGE on SQL Server.
func (d sqlDialect) upsertSQL(table string, row dbRow, match []string) (statement, error) {
	for _, m := range match {
		if _, ok := row.value(m); !ok {
			return statement{}, fmt.Errorf("the item has no value for the match column %s", m)
		}
	}
	var update []string
	for _, c := range row.cols {
		if !slices.Contains(match, c) {
			update = append(update, c)
		}
	}
	if d == "mssql" {
		var s statement
		var src, ons, sets, cols, vals []string
		for i, c := range row.cols {
			q, err := d.ident(c)
			if err != nil {
				return s, err
			}
			src = append(src, s.bind(d, row.vals[i])+" AS "+q)
			cols = append(cols, q)
			vals = append(vals, "source."+q)
		}
		for _, m := range match {
			q, _ := d.ident(m)
			ons = append(ons, "target."+q+" = source."+q)
		}
		for _, c := range update {
			q, _ := d.ident(c)
			sets = append(sets, "target."+q+" = source."+q)
		}
		s.sql = "MERGE INTO " + table + " WITH (HOLDLOCK) AS target USING (SELECT " + strings.Join(src, ", ") + ") AS source ON " + strings.Join(ons, " AND ")
		if len(sets) > 0 {
			s.sql += " WHEN MATCHED THEN UPDATE SET " + strings.Join(sets, ", ")
		}
		s.sql += " WHEN NOT MATCHED THEN INSERT (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(vals, ", ") + ");"
		return s, nil
	}
	s, err := d.insertSQL(table, []dbRow{row})
	if err != nil {
		return s, err
	}
	var sets []string
	for _, c := range update {
		q, _ := d.ident(c)
		if d == "mysql" {
			sets = append(sets, q+" = VALUES("+q+")")
		} else {
			sets = append(sets, q+" = EXCLUDED."+q)
		}
	}
	if d == "mysql" {
		if len(sets) == 0 {
			q, _ := d.ident(match[0])
			sets = []string{q + " = " + q}
		}
		s.sql += " ON DUPLICATE KEY UPDATE " + strings.Join(sets, ", ")
		return s, nil
	}
	conflict, err := d.quoteAll(match)
	if err != nil {
		return s, err
	}
	s.sql += " ON CONFLICT (" + conflict + ")"
	if len(sets) == 0 {
		s.sql += " DO NOTHING"
	} else {
		s.sql += " DO UPDATE SET " + strings.Join(sets, ", ")
	}
	return s, nil
}

// deleteSQL writes a Delete; it needs at least one condition.
func (d sqlDialect) deleteSQL(table string, where []map[string]any) (statement, error) {
	var s statement
	if len(where) == 0 {
		return s, errors.New("Delete needs at least one condition")
	}
	w, err := d.where(&s, where)
	if err != nil {
		return s, err
	}
	s.sql = "DELETE FROM " + table + w
	return s, nil
}

// readStatement reports whether SQL only reads, by its first word. Any
// other statement counts as a change.
func readStatement(q string) bool {
	q = strings.TrimRight(strings.TrimSpace(stripSQLComments(q)), "; \t\r\n")
	words := strings.FieldsFunc(q, func(r rune) bool { return unicode.IsSpace(r) || r == '(' })
	if len(words) == 0 {
		return true
	}
	// A second statement may change something.
	return slices.Contains([]string{"SELECT", "SHOW", "EXPLAIN", "DESCRIBE", "DESC", "VALUES", "TABLE"}, strings.ToUpper(words[0])) && !strings.Contains(q, ";")
}

func stripSQLComments(q string) string {
	for {
		q = strings.TrimSpace(q)
		switch {
		case strings.HasPrefix(q, "--"):
			_, rest, ok := strings.Cut(q, "\n")
			if !ok {
				return ""
			}
			q = rest
		case strings.HasPrefix(q, "/*"):
			_, rest, ok := strings.Cut(q, "*/")
			if !ok {
				return ""
			}
			q = rest
		default:
			return q
		}
	}
}

var returnsRows = regexp.MustCompile(`(?i)\b(RETURNING|OUTPUT)\b`)

// sqlRunner runs statements on one connection, or in its transaction, and
// counts what they did.
type sqlRunner struct {
	q interface {
		QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
		ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	}
	statements int
	affected   int64
	rows       int
	bytes      int
	// prepare, when set, rewrites Execute Query's SQL for the database,
	// such as Oracle's final semicolon.
	prepare func(string) string
}

func (x *sqlRunner) exec(ctx context.Context, s statement) (int64, error) {
	x.statements++
	res, err := x.q.ExecContext(ctx, s.sql, s.args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	x.affected += n
	return n, nil
}

// query runs a statement and turns every result set's rows into items.
func (x *sqlRunner) query(ctx context.Context, s statement) ([]map[string]any, error) {
	x.statements++
	rows, err := x.q.QueryContext(ctx, s.sql, s.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for {
		cols, err := rows.ColumnTypes()
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			if x.rows >= maxDBRows {
				return nil, fmt.Errorf("the query gave more than %d rows; add a limit or conditions", maxDBRows)
			}
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return nil, err
			}
			row := make(map[string]any, len(cols))
			for i, c := range cols {
				row[c.Name()] = sqlValue(vals[i], c.DatabaseTypeName())
			}
			b, _ := json.Marshal(row)
			x.rows++
			x.bytes += len(b)
			if x.bytes > maxDBBytes {
				return nil, fmt.Errorf("the rows passed %d MiB; select fewer columns or rows", maxDBBytes>>20)
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if !rows.NextResultSet() {
			break
		}
	}
	return out, rows.Err()
}

// sqlValue turns a driver's value into JSON: numbers and text as they
// are, dates in ISO form, JSON columns parsed, and binary data as base64.
func sqlValue(v any, dbType string) any {
	t := strings.ToUpper(dbType)
	switch x := v.(type) {
	case nil, bool, int64, float64, int32, int16, int8, int, float32, uint64, uint32:
		return x
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case string:
		if t == "JSON" || t == "JSONB" {
			var j any
			if json.Unmarshal([]byte(x), &j) == nil {
				return j
			}
		}
		return x
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:16])
	case []byte:
		switch {
		case t == "JSON" || t == "JSONB":
			var j any
			if json.Unmarshal(x, &j) == nil {
				return j
			}
		case t == "UNIQUEIDENTIFIER" && len(x) == 16:
			var u mssql.UniqueIdentifier
			if u.Scan(x) == nil {
				return u.String()
			}
		case slices.Contains([]string{"TINYINT", "SMALLINT", "MEDIUMINT", "INT", "INTEGER", "BIGINT", "YEAR", "UNSIGNED TINYINT", "UNSIGNED SMALLINT", "UNSIGNED MEDIUMINT", "UNSIGNED INT", "UNSIGNED BIGINT"}, t):
			if n, err := strconv.ParseInt(string(x), 10, 64); err == nil {
				return n
			}
		case t == "FLOAT" || t == "DOUBLE" || t == "REAL":
			if f, err := strconv.ParseFloat(string(x), 64); err == nil {
				return f
			}
		case strings.Contains(t, "BLOB") || strings.Contains(t, "BINARY") || t == "BYTEA" || t == "IMAGE" || t == "BIT":
			return base64.StdEncoding.EncodeToString(x)
		}
		if utf8.Valid(x) {
			return string(x)
		}
		return base64.StdEncoding.EncodeToString(x)
	}
	if val, ok := v.(sqldriver.Valuer); ok {
		if dv, err := val.Value(); err == nil {
			return sqlValue(dv, dbType)
		}
	}
	return fmt.Sprint(v)
}

// openSQL opens a database for one node run, on one connection. dialer,
// when set, makes every connection (audit 2026-11 M-4): the probe guard,
// so a resource saved by someone who is not an administrator never
// reaches Core's private networks or loopback.
func openSQL(kind, dsn, token string, dialer *net.Dialer) (*sql.DB, error) {
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	var db *sql.DB
	var err error
	switch kind {
	case "postgresql":
		var cfg *pgx.ConnConfig
		if cfg, err = pgx.ParseConfig(dsn); err == nil {
			if dialer != nil {
				cfg.DialFunc = dialer.DialContext
			}
			db = stdlib.OpenDB(*cfg)
		}
	case "mysql":
		var cfg *mysql.Config
		if cfg, err = mysql.ParseDSN(dsn); err == nil {
			if dialer != nil {
				cfg.DialFunc = dialer.DialContext
			}
			var c sqldriver.Connector
			if c, err = mysql.NewConnector(cfg); err == nil {
				db = sql.OpenDB(c)
			}
		}
	case "mssql":
		var c *mssql.Connector
		if token != "" {
			var tc sqldriver.Connector
			if tc, err = mssql.NewAccessTokenConnector(dsn, func() (string, error) { return token, nil }); err == nil {
				c, _ = tc.(*mssql.Connector)
				if c == nil {
					err = errors.New("unexpected SQL Server connector")
				}
			}
		} else {
			c, err = mssql.NewConnector(dsn)
		}
		if err == nil {
			if dialer != nil {
				c.Dialer = dialer
			}
			db = sql.OpenDB(c)
		}
	default:
		return nil, fmt.Errorf("%s resources are not databases", kind)
	}
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (databaseNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	n := c.Node
	op := optionOr(n, "operation", "executeQuery")
	if !slices.Contains(dbOperations, op) {
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	timeout := timeoutParam(n, defaultDBTimeout, maxDBTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, use, err := c.Resource(ctx, "credential", dbKinds...)
	if err != nil {
		return nil, err
	}
	dsn, token, err := c.r.m.Resources.Connect(ctx, use, res)
	if err != nil {
		return nil, err
	}
	c.r.addSecret(dsn, token)
	secrets := append(resourceSecrets(res.Values), dsn, token)
	db, err := openSQL(res.Type, dsn, token, c.r.egressDialer(ctx, str(res.Values["host"]), res.AdminSaved, 15*time.Second))
	if err != nil {
		return nil, scrubSecrets(err, secrets...)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, scrubSecrets(fmt.Errorf("could not connect to %s: %w", res.Name, err), secrets...)
	}
	defer conn.Close()
	d := sqlDialect(res.Type)
	if d == "postgresql" {
		// The server stops a statement that runs past the node's timeout.
		if _, err := conn.ExecContext(ctx, "SET statement_timeout = "+strconv.FormatInt(timeout.Milliseconds(), 10)); err != nil {
			return nil, scrubSecrets(err, secrets...)
		}
	}
	x := &sqlRunner{q: conn}
	var tx *sql.Tx
	if boolParam(n, "transaction", true) {
		if tx, err = conn.BeginTx(ctx, nil); err != nil {
			return nil, scrubSecrets(err, secrets...)
		}
		x.q = tx
	}
	out, write, err := c.databaseOperation(ctx, d, op, x)
	if tx != nil {
		if err != nil {
			_ = tx.Rollback()
		} else if err = tx.Commit(); err != nil {
			err = fmt.Errorf("could not commit: %w", err)
		}
	}
	err = scrubSecrets(err, secrets...)
	if write {
		table := paramString(n, "table")
		if op == "executeQuery" {
			table = ""
		}
		c.r.changed(ctx, c, "database."+op, res.ID, err, map[string]any{"resource": res.Name, "dialect": res.Type, "table": table,
			"statements": x.statements, "affectedRows": x.affected, "transaction": tx != nil})
	}
	if err != nil {
		return nil, err
	}
	c.Logf("%d statement(s) on %s: %d row(s) read, %d changed", x.statements, res.Name, x.rows, x.affected)
	return one(out), nil
}

// databaseOperation runs the node's operation for its items; write says
// whether it may have changed the database.
func (c *NodeCall) databaseOperation(ctx context.Context, d sqlDialect, op string, x *sqlRunner) ([]Item, bool, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	out := []Item{}
	add := func(i int, objs ...map[string]any) error {
		for _, o := range objs {
			out = append(out, Item{JSON: o, PairedItem: []Pair{{Item: i}}})
		}
		if len(out) > maxNodeItems {
			return fmt.Errorf("the node would output more than %d items", maxNodeItems)
		}
		return nil
	}
	if op == "executeQuery" {
		q := str(c.Node.Parameters["query"])
		if strings.TrimSpace(q) == "" {
			return nil, false, errors.New("write the query")
		}
		if strings.Contains(q, "{{") {
			return nil, false, errors.New("the query is SQL, not an expression: give values under Query parameters")
		}
		if x.prepare != nil {
			q = x.prepare(q)
		}
		write := !readStatement(q)
		if optionOr(c.Node, "queryMode", "once") == "once" {
			in = in[:1]
		}
		for i := range in {
			p, err := c.ParamsExcept(i, "query")
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			s := statement{sql: q, args: queryArgs(p["queryParameters"])}
			if write && !returnsRows.MatchString(q) {
				n, err := x.exec(ctx, s)
				if err != nil {
					return nil, write, itemError(len(in), i, err)
				}
				err = add(i, map[string]any{"affectedRows": n})
				if err != nil {
					return nil, write, err
				}
				continue
			}
			rows, err := x.query(ctx, s)
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			if err := add(i, rows...); err != nil {
				return nil, write, err
			}
		}
		return out, write, nil
	}
	write := op != "select"
	var batch []dbRow
	var batchFrom []int
	flush := func(table string) error {
		if len(batch) == 0 {
			return nil
		}
		s, err := d.insertSQL(table, batch)
		if err != nil {
			return err
		}
		n, err := x.exec(ctx, s)
		if err != nil {
			return err
		}
		err = add(batchFrom[0], map[string]any{"affectedRows": n, "rows": len(batch)})
		batch, batchFrom = nil, nil
		return err
	}
	var table string
	for i := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, write, itemError(len(in), i, err)
		}
		t, err := d.table(strings.TrimSpace(str(p["schema"])), strings.TrimSpace(str(p["table"])))
		if err != nil {
			return nil, write, itemError(len(in), i, err)
		}
		if table != "" && t != table && len(batch) > 0 {
			if err := flush(table); err != nil {
				return nil, write, err
			}
		}
		table = t
		switch op {
		case "select":
			limit := defaultDBLimit
			if l, ok := num(p["limit"]); ok {
				limit = min(max(int(l), 1), maxDBRows)
			}
			s, err := d.selectSQL(t, stringList(p["columns"]), listRows(p["where"]), listRows(p["sort"]), limit)
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			rows, err := x.query(ctx, s)
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			if err := add(i, rows...); err != nil {
				return nil, write, err
			}
		case "delete":
			s, err := d.deleteSQL(t, listRows(p["where"]))
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			n, err := x.exec(ctx, s)
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			if err := add(i, map[string]any{"affectedRows": n}); err != nil {
				return nil, write, err
			}
		default:
			row, err := c.dbRow(p, in[i])
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			if op == "insert" && str(p["insertMode"]) == "batch" {
				if len(batch) > 0 && !slices.Equal(batch[0].cols, row.cols) {
					if err := flush(table); err != nil {
						return nil, write, err
					}
				}
				batch, batchFrom = append(batch, row), append(batchFrom, i)
				if len(batch) == dbBatchRows {
					if err := flush(table); err != nil {
						return nil, write, err
					}
				}
				continue
			}
			var s statement
			match := stringList(p["matchColumns"])
			switch op {
			case "insert":
				s, err = d.insertSQL(t, []dbRow{row})
			case "update":
				if len(match) == 0 {
					return nil, write, errors.New("choose the columns to match on")
				}
				s, err = d.updateSQL(t, row, match)
			case "upsert":
				if len(match) == 0 {
					return nil, write, errors.New("choose the columns to match on")
				}
				s, err = d.upsertSQL(t, row, match)
			}
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			n, err := x.exec(ctx, s)
			if err != nil {
				return nil, write, itemError(len(in), i, err)
			}
			if err := add(i, map[string]any{"affectedRows": n, "row": row.object()}); err != nil {
				return nil, write, err
			}
		}
	}
	if err := flush(table); err != nil {
		return nil, write, err
	}
	return out, write, nil
}

// queryArgs reads Query parameters: rows of {value}, or a list of values
// an expression gave.
func queryArgs(v any) []any {
	var out []any
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				if val, has := m["value"]; has && len(m) == 1 {
					out = append(out, bindValue(val))
					continue
				}
			}
			out = append(out, bindValue(e))
		}
	case nil:
	default:
		out = append(out, bindValue(x))
	}
	return out
}

// dbRow is the row an item writes: its fields, chosen fields, or mapped
// values.
func (c *NodeCall) dbRow(p map[string]any, it Item) (dbRow, error) {
	var r dbRow
	switch cmpOr(str(p["dataMode"]), "autoMap") {
	case "autoMap":
		keys := make([]string, 0, len(it.JSON))
		for k := range it.JSON {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			r.cols, r.vals = append(r.cols, k), append(r.vals, it.JSON[k])
		}
	case "columns":
		for _, k := range stringList(p["dataColumns"]) {
			r.cols, r.vals = append(r.cols, k), append(r.vals, it.JSON[k])
		}
	case "mapping":
		for _, m := range listRows(p["mapping"]) {
			r.cols, r.vals = append(r.cols, strings.TrimSpace(str(m["name"]))), append(r.vals, m["value"])
		}
	default:
		return r, fmt.Errorf("unknown values mode %q", str(p["dataMode"]))
	}
	if len(r.cols) == 0 {
		return r, errors.New("the item gives no values to write")
	}
	for _, col := range r.cols {
		if !sqlName.MatchString(col) {
			return r, fmt.Errorf("%q is not a column name the node accepts: use letters, digits, _ and $, starting with a letter or _", col)
		}
	}
	return r, nil
}
