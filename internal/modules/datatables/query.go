package datatables

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// QueryInput is one SQL statement with its parameters ($1, $2 …).
type QueryInput struct {
	SQL    string `json:"sql"`
	Params []any  `json:"params"`
	// ReadOnly runs the statement in a read-only transaction.
	ReadOnly bool `json:"readOnly"`
}

// Result is what a statement returned.
type Result struct {
	Columns []Column `json:"columns"`
	Rows    [][]any  `json:"rows"`
	// Affected counts the rows a statement without results changed.
	Affected int64 `json:"affected"`
	// Truncated reports that more than maxRows rows were returned.
	Truncated    bool  `json:"truncated"`
	Milliseconds int64 `json:"milliseconds"`
	// Tables are the tables the statement read and wrote, as recorded.
	Reads  []string `json:"reads"`
	Writes []string `json:"writes"`
}

// Column names a result column with its PostgreSQL type.
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// runJob is the run a request comes from, when made with a run token of a
// run in the path's workspace. A run of another workspace's code is
// treated as its person (M-1): it does not lower what a query needs.
func (m *Module) runJob(r *http.Request) *string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "wmia_") {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	var job string
	if m.DB.QueryRow(r.Context(), `SELECT job_id::text FROM action_tokens WHERE digest=$1`, hex.EncodeToString(sum[:])).Scan(&job) != nil {
		return nil
	}
	if m.Resources == nil || !strings.EqualFold(m.Resources.JobWorkspace(r.Context(), job), r.PathValue("id")) {
		return nil
	}
	return &job
}

func jobID(j *string) string {
	if j == nil {
		return ""
	}
	return *j
}

// query runs one statement for Database Studio or a run (wmi.datatable).
// Runs may query as operators; people need to be developers.
func (m *Module) query(w http.ResponseWriter, r *http.Request) {
	job := m.runJob(r)
	need := "developer"
	if job != nil {
		need = "operator"
	}
	if _, ok := m.caller(w, r, need); !ok {
		return
	}
	var in QueryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.SQL) == "" || len(in.SQL) > maxSQL {
		platform.Error(w, 400, "Give one SQL statement of up to 256 KiB")
		return
	}
	if len(in.Params) > 100 {
		platform.Error(w, 400, "Use at most 100 parameters")
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	conn, c, err := m.connect(ctx, ws, jobID(job))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	out, err := run(ctx, conn, in.SQL, in.Params, in.ReadOnly)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out.Reads, out.Writes = tables(in.SQL, firstSchema(c.SearchPath))
	m.record(ctx, ws, out.Reads, out.Writes, job, workspaces.Caller(ctx).Username)
	platform.JSON(w, 200, out)
}

func firstSchema(path []string) string {
	if len(path) == 0 {
		return "public"
	}
	return path[0]
}

// Run executes a statement on a data tables connection, in a read-only
// transaction when asked, with the row limit.
func Run(ctx context.Context, conn *pgx.Conn, sql string, params []any, readOnly bool) (Result, error) {
	return run(ctx, conn, sql, params, readOnly)
}

// run executes a statement, in a read-only transaction when asked.
func run(ctx context.Context, conn *pgx.Conn, sql string, params []any, readOnly bool) (Result, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, queryTimeout+5*time.Second)
	defer cancel()
	mode := pgx.ReadWrite
	if readOnly {
		mode = pgx.ReadOnly
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: mode})
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback(context.Background())
	rows, err := tx.Query(ctx, sql, params...)
	if err != nil {
		return Result{}, err
	}
	out := Result{Columns: []Column{}, Rows: [][]any{}}
	types := conn.TypeMap()
	for _, f := range rows.FieldDescriptions() {
		name := fmt.Sprint(f.DataTypeOID)
		if t, ok := types.TypeForOID(f.DataTypeOID); ok {
			name = t.Name
		}
		out.Columns = append(out.Columns, Column{Name: f.Name, Type: name})
	}
	for rows.Next() {
		if len(out.Rows) == maxRows {
			out.Truncated = true
			break
		}
		values, err := rows.Values()
		if err != nil {
			rows.Close()
			return Result{}, err
		}
		for i, v := range values {
			values[i] = normalize(v)
		}
		out.Rows = append(out.Rows, values)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return Result{}, err
	}
	out.Affected = rows.CommandTag().RowsAffected()
	if err = tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	out.Milliseconds = time.Since(start).Milliseconds()
	return out, nil
}

// normalize turns driver values into JSON-friendly ones.
func normalize(v any) any {
	switch t := v.(type) {
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", t[0:4], t[4:6], t[6:8], t[8:10], t[10:16])
	case pgtype.Numeric:
		if f, err := t.Float64Value(); err == nil && f.Valid {
			return f.Float64
		}
		return nil
	case time.Duration:
		return t.String()
	case pgtype.Interval:
		return fmt.Sprintf("%d months %d days %d µs", t.Months, t.Days, t.Microseconds)
	case []byte:
		return t
	case nil, string, bool, int16, int32, int64, float32, float64, time.Time, map[string]any, []any:
		return t
	}
	return fmt.Sprint(v)
}

var (
	deleteFrom = regexp.MustCompile(`(?i)\bdelete\s+from\s+`)
	readRefs   = regexp.MustCompile(`(?i)\b(?:from|join)\s+((?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*)(?:\.(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*))?)`)
	writeRefs  = regexp.MustCompile(`(?i)\b(?:insert\s+into|update|delete\s+from|merge\s+into|truncate(?:\s+table)?|create\s+(?:unlogged\s+)?table(?:\s+if\s+not\s+exists)?|alter\s+table(?:\s+if\s+exists)?|drop\s+table(?:\s+if\s+exists)?|copy)\s+(?:only\s+)?((?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*)(?:\.(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*))?)`)
)

// tables finds the tables a statement reads and writes, by name, as
// schema.table. It reads the SQL's text, so names reached through views,
// functions or dynamic SQL are not seen.
func tables(sql, schema string) (reads, writes []string) {
	text := clean(sql)
	name := func(ref string) string {
		parts := strings.Split(ref, ".")
		for i, p := range parts {
			if strings.HasPrefix(p, `"`) {
				parts[i] = strings.Trim(p, `"`)
			} else {
				parts[i] = strings.ToLower(p)
			}
		}
		if len(parts) == 1 {
			parts = append([]string{schema}, parts...)
		}
		return strings.Join(parts, ".")
	}
	seen := map[string]bool{}
	for _, m := range writeRefs.FindAllStringSubmatch(text, -1) {
		if n := name(m[1]); !seen["w"+n] {
			seen["w"+n] = true
			writes = append(writes, n)
		}
	}
	// A DELETE's target is written, not read.
	for _, m := range readRefs.FindAllStringSubmatch(deleteFrom.ReplaceAllString(text, "DELETE "), -1) {
		n := name(m[1])
		// Functions in FROM (generate_series(…)) and keywords are not tables.
		if strings.HasSuffix(n, ".lateral") || strings.HasSuffix(n, ".unnest") || seen["r"+n] {
			continue
		}
		seen["r"+n] = true
		reads = append(reads, n)
	}
	return reads, writes
}

// record counts reads and writes of tables, with the run or person.
func (m *Module) record(ctx context.Context, workspace string, reads, writes []string, job *string, by string) {
	ctx = context.WithoutCancel(ctx)
	for _, t := range reads {
		_, _ = m.DB.Exec(ctx, `INSERT INTO datatable_assets(workspace_id,name,reads,last_read_at,last_read_job,last_read_by) VALUES($1,$2,1,now(),$3,$4)
 ON CONFLICT(workspace_id,name) DO UPDATE SET reads=datatable_assets.reads+1,last_read_at=now(),last_read_job=$3,last_read_by=$4`, workspace, t, job, by)
	}
	if len(writes) > 0 && m.Written != nil {
		go m.Written(ctx, workspace, writes)
	}
	for _, t := range writes {
		_, _ = m.DB.Exec(ctx, `INSERT INTO datatable_assets(workspace_id,name,writes,last_write_at,last_write_job,last_write_by) VALUES($1,$2,1,now(),$3,$4)
 ON CONFLICT(workspace_id,name) DO UPDATE SET writes=datatable_assets.writes+1,last_write_at=now(),last_write_job=$3,last_write_by=$4`, workspace, t, job, by)
	}
}

// Asset is a table's recorded use.
type Asset struct {
	Name         string     `json:"name"`
	Reads        int        `json:"reads"`
	Writes       int        `json:"writes"`
	LastReadAt   *time.Time `json:"lastReadAt"`
	LastReadJob  *string    `json:"lastReadJob"`
	LastReadBy   string     `json:"lastReadBy"`
	LastWriteAt  *time.Time `json:"lastWriteAt"`
	LastWriteJob *string    `json:"lastWriteJob"`
	LastWriteBy  string     `json:"lastWriteBy"`
}

func (m *Module) assets(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "viewer"); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT name,reads,writes,last_read_at,last_read_job::text,last_read_by,last_write_at,last_write_job::text,last_write_by
 FROM datatable_assets WHERE workspace_id::text=$1 ORDER BY name`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the tables' history")
		return
	}
	defer rows.Close()
	out := []Asset{}
	for rows.Next() {
		var a Asset
		if rows.Scan(&a.Name, &a.Reads, &a.Writes, &a.LastReadAt, &a.LastReadJob, &a.LastReadBy, &a.LastWriteAt, &a.LastWriteJob, &a.LastWriteBy) == nil {
			out = append(out, a)
		}
	}
	platform.JSON(w, 200, out)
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
