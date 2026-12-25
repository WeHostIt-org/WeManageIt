package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// maxTableRows bounds one select.
const maxTableRows = 1000

// TableInput is one table operation from an app.
type TableInput struct {
	// Action is select, insert, update or delete.
	Action string `json:"action"`
	Query  Query  `json:"query"`
}

// Query is an operation's details. where matches columns by equality.
type Query struct {
	Columns    []string       `json:"columns"`
	Where      map[string]any `json:"where"`
	OrderBy    string         `json:"orderBy"`
	Descending bool           `json:"descending"`
	Limit      int            `json:"limit"`
	Offset     int            `json:"offset"`
	// Values are one row, or several for insert.
	Values json.RawMessage `json:"values"`
}

// callTable runs a table operation the app is allowed, against its
// connection, as parameterized SQL.
func (m *Module) callTable(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.access(w, r)
	if !ok {
		return
	}
	var in TableInput
	if !platform.Decode(w, r, &in) {
		return
	}
	i := slices.IndexFunc(a.Tables, func(t Table) bool { return t.Name == r.PathValue("table") })
	if i < 0 {
		platform.JSON(w, 404, CallResult{Error: "This app has no table named " + r.PathValue("table")})
		return
	}
	t := a.Tables[i]
	if !slices.Contains(t.Operations, in.Action) {
		platform.JSON(w, 403, CallResult{Error: fmt.Sprintf("This app may not %s %s", in.Action, t.Name)})
		return
	}
	statement, args, err := compile(t, in)
	if err != nil {
		platform.JSON(w, 400, CallResult{Error: err.Error()})
		return
	}
	values, err := sharedvalues.Resolve(sharedvalues.WithConsumer(r.Context(), tableConsumer(a, t)), m.DB, m.Vault, map[string]string{"CONNECTION": t.Connection})
	if sharedvalues.Waiting(err) {
		// Which secret it is concerns administrators, who find it under
		// Approvals.
		platform.JSON(w, 503, CallResult{Error: "The table's connection waits for the approval of a second administrator"})
		return
	}
	if err != nil {
		platform.JSON(w, 503, CallResult{Error: "The table's connection is unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var out any
	if t.Dialect == "mysql" {
		out, err = mysqlRun(ctx, strings.TrimSpace(values["CONNECTION"]), in.Action, statement, args)
	} else {
		out, err = postgresRun(ctx, strings.TrimSpace(values["CONNECTION"]), in.Action, statement, args)
	}
	if err != nil {
		platform.JSON(w, 400, CallResult{Error: databaseError(err)})
		return
	}
	raw, _ := json.Marshal(out)
	platform.JSON(w, 200, CallResult{Result: raw})
}

func sorted(list []string) []string { return slices.Sorted(slices.Values(list)) }

// tableConsumer is a table of an app as what gets its connection. The
// connection, what may be done with the table and who may open the app
// decide where the values go, so they are its print.
// Whoever deployed the app asks for an agreement and does not count for
// one, and neither does who wrote it.
func tableConsumer(a App, t Table) sharedvalues.Consumer {
	c := sharedvalues.Consumer{Kind: "app", ID: a.ID + "/" + t.Name, Name: a.Name + " (table " + t.Name + ")", Print: sharedvalues.Print(a.ID, t.Table, t.Dialect, t.Connection, sorted(t.Operations), sorted(t.Columns), a.Access, sorted(a.Settings.GuestProviders), sorted(a.Settings.GuestGroups))}
	if a.publisher != nil {
		c.User.ID = *a.publisher
	}
	for _, name := range []string{a.Publisher, a.UpdatedBy} {
		if name != "" {
			c.Editors = append(c.Editors, name)
		}
	}
	return c
}

// databaseError says what went wrong without the driver's words: they can
// repeat the connection string, or a value of a row.
func databaseError(err error) string {
	var pg *pgconn.PgError
	var my *mysql.MySQLError
	switch {
	case errors.As(err, &pg) && sqlState.MatchString(pg.Code):
		return "The database refused this (SQLSTATE " + pg.Code + ")"
	case errors.As(err, &my):
		return fmt.Sprintf("The database refused this (error %d)", my.Number)
	case errors.Is(err, context.DeadlineExceeded):
		return "The database did not answer in time"
	}
	return "The database could not be reached with the table's connection"
}

var sqlState = regexp.MustCompile(`^[0-9A-Z]{5}$`)

// quote quotes an identifier (or schema.name) for the dialect.
func quote(dialect, name string) string {
	q := `"`
	if dialect == "mysql" {
		q = "`"
	}
	parts := strings.Split(name, ".")
	for i, p := range parts {
		parts[i] = q + p + q
	}
	return strings.Join(parts, ".")
}

// compile turns an operation into a statement with placeholders.
func compile(t Table, in TableInput) (string, []any, error) {
	allowed := func(c string) error {
		if !identifier.MatchString(c) {
			return fmt.Errorf("%q is not a column name", c)
		}
		if len(t.Columns) > 0 && !slices.Contains(t.Columns, c) {
			return fmt.Errorf("this app may not use column %s", c)
		}
		return nil
	}
	var args []any
	param := func(v any) string {
		if b, ok := v.(map[string]any); ok {
			raw, _ := json.Marshal(b)
			v = string(raw)
		}
		args = append(args, v)
		if t.Dialect == "mysql" {
			return "?"
		}
		return fmt.Sprintf("$%d", len(args))
	}
	where := func() (string, error) {
		if len(in.Query.Where) == 0 {
			return "", nil
		}
		keys := make([]string, 0, len(in.Query.Where))
		for k := range in.Query.Where {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var parts []string
		for _, k := range keys {
			if err := allowed(k); err != nil {
				return "", err
			}
			if in.Query.Where[k] == nil {
				parts = append(parts, quote(t.Dialect, k)+" IS NULL")
			} else {
				parts = append(parts, quote(t.Dialect, k)+"="+param(in.Query.Where[k]))
			}
		}
		return " WHERE " + strings.Join(parts, " AND "), nil
	}
	table := quote(t.Dialect, t.Table)
	switch in.Action {
	case "select":
		cols := "*"
		if len(in.Query.Columns) == 0 && len(t.Columns) > 0 {
			in.Query.Columns = t.Columns
		}
		if len(in.Query.Columns) > 0 {
			var q []string
			for _, c := range in.Query.Columns {
				if err := allowed(c); err != nil {
					return "", nil, err
				}
				q = append(q, quote(t.Dialect, c))
			}
			cols = strings.Join(q, ",")
		}
		w, err := where()
		if err != nil {
			return "", nil, err
		}
		s := "SELECT " + cols + " FROM " + table + w
		if in.Query.OrderBy != "" {
			if err := allowed(in.Query.OrderBy); err != nil {
				return "", nil, err
			}
			s += " ORDER BY " + quote(t.Dialect, in.Query.OrderBy)
			if in.Query.Descending {
				s += " DESC"
			}
		}
		limit := in.Query.Limit
		if limit <= 0 || limit > maxTableRows {
			limit = maxTableRows
		}
		if in.Query.Offset < 0 {
			return "", nil, errors.New("offset is 0 or more")
		}
		s += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, in.Query.Offset)
		return s, args, nil
	case "insert":
		var rows []map[string]any
		if err := json.Unmarshal(in.Query.Values, &rows); err != nil {
			var one map[string]any
			if err := json.Unmarshal(in.Query.Values, &one); err != nil || len(one) == 0 {
				return "", nil, errors.New("insert takes a row or a list of rows")
			}
			rows = []map[string]any{one}
		}
		if len(rows) == 0 || len(rows) > maxTableRows {
			return "", nil, errors.New("insert 1 to 1000 rows")
		}
		var cols []string
		for k := range rows[0] {
			if err := allowed(k); err != nil {
				return "", nil, err
			}
			cols = append(cols, k)
		}
		slices.Sort(cols)
		var tuples []string
		for _, row := range rows {
			var ps []string
			for _, c := range cols {
				ps = append(ps, param(row[c]))
			}
			tuples = append(tuples, "("+strings.Join(ps, ",")+")")
		}
		q := make([]string, len(cols))
		for i, c := range cols {
			q[i] = quote(t.Dialect, c)
		}
		return "INSERT INTO " + table + " (" + strings.Join(q, ",") + ") VALUES " + strings.Join(tuples, ","), args, nil
	case "update":
		var values map[string]any
		if err := json.Unmarshal(in.Query.Values, &values); err != nil || len(values) == 0 {
			return "", nil, errors.New("update takes the values to set")
		}
		if len(in.Query.Where) == 0 {
			return "", nil, errors.New("update needs where, so it cannot change every row")
		}
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var sets []string
		for _, k := range keys {
			if err := allowed(k); err != nil {
				return "", nil, err
			}
			sets = append(sets, quote(t.Dialect, k)+"="+param(values[k]))
		}
		w, err := where()
		if err != nil {
			return "", nil, err
		}
		return "UPDATE " + table + " SET " + strings.Join(sets, ",") + w, args, nil
	case "delete":
		if len(in.Query.Where) == 0 {
			return "", nil, errors.New("delete needs where, so it cannot remove every row")
		}
		w, err := where()
		if err != nil {
			return "", nil, err
		}
		return "DELETE FROM " + table + w, args, nil
	}
	return "", nil, errors.New("the action is select, insert, update or delete")
}

func postgresRun(ctx context.Context, dsn, action, statement string, args []any) (any, error) {
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	if action != "select" {
		tag, err := conn.Exec(ctx, statement, args...)
		if err != nil {
			return nil, err
		}
		return map[string]int64{"affected": tag.RowsAffected()}, nil
	}
	rows, err := conn.Query(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	fields := rows.FieldDescriptions()
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, f := range fields {
			row[f.Name] = jsonValue(values[i])
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func mysqlRun(ctx context.Context, dsn, action, statement string, args []any) (any, error) {
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if action != "select" {
		res, err := db.ExecContext(ctx, statement, args...)
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		return map[string]int64{"affected": n}, nil
	}
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(cols))
		pointers := make([]any, len(cols))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, c := range cols {
			row[c] = jsonValue(values[i])
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// jsonValue makes a database value JSON-friendly.
func jsonValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:])
	}
	return v
}
