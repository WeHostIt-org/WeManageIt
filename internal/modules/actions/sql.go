package actions

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	mssql "github.com/microsoft/go-mssqldb"
	_ "github.com/sijms/go-ora/v2"
	"golang.org/x/oauth2/google"

	"wemanageit/internal/netguard"
)

const maxRows = 1000

// resultSet is one statement's result, printed as a table.
type resultSet struct {
	columns []string
	rows    [][]string
	more    int
	// affected is set for statements without rows.
	affected int64
}

func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
		return "0x" + fmt.Sprintf("%x", x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	}
	return fmt.Sprint(v)
}

// print writes a result as an aligned text table.
func (r resultSet) print(out io.Writer) {
	if len(r.columns) == 0 {
		fmt.Fprintf(out, "OK, %d rows affected\n", r.affected)
		return
	}
	widths := make([]int, len(r.columns))
	for i, c := range r.columns {
		widths[i] = utf8.RuneCountInString(c)
	}
	clip := func(s string) string {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "⏎")
		if utf8.RuneCountInString(s) > 80 {
			return string([]rune(s)[:79]) + "…"
		}
		return s
	}
	for _, row := range r.rows {
		for i, v := range row {
			if n := utf8.RuneCountInString(clip(v)); n > widths[i] {
				widths[i] = n
			}
		}
	}
	line := func(values []string) {
		var b strings.Builder
		for i, v := range values {
			if i > 0 {
				b.WriteString(" | ")
			}
			v = clip(v)
			b.WriteString(v + strings.Repeat(" ", widths[i]-utf8.RuneCountInString(v)))
		}
		fmt.Fprintln(out, strings.TrimRight(b.String(), " "))
	}
	line(r.columns)
	sep := make([]string, len(widths))
	for i, w := range widths {
		sep[i] = strings.Repeat("-", w)
	}
	fmt.Fprintln(out, strings.Join(sep, "-+-"))
	for _, row := range r.rows {
		line(row)
	}
	total := len(r.rows) + r.more
	if r.more > 0 {
		fmt.Fprintf(out, "… %d more rows not shown\n", r.more)
	}
	plural := "s"
	if total == 1 {
		plural = ""
	}
	fmt.Fprintf(out, "(%d row%s)\n", total, plural)
}

// params are the positional parameters in the arguments' params array.
func params(arguments map[string]any) ([]any, error) {
	raw, ok := arguments["params"]
	if !ok {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, errors.New("params must be an array")
	}
	return list, nil
}

// connection is a SQL Action's connection: a Shared configuration value,
// or a connection resource ($res:name) of the Action's workspace, used as
// the run's user. token is an access token for SQL Server signed in with
// Entra ID; empty otherwise.
func (m *Module) connection(ctx context.Context, p payload) (dsn, token string, err error) {
	if name, ok := strings.CutPrefix(p.Settings.Connection, ResourcePrefix); ok {
		if m.Connection == nil {
			return "", "", errors.New("Connection resources are not available")
		}
		return m.Connection(ctx, m.runWorkspace(ctx, p), p.UserID, p.Job, name, p.Settings.Dialect)
	}
	values, err := m.shared(ctx, p.Job, map[string]string{"CONNECTION": p.Settings.Connection})
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(values["CONNECTION"]), "", nil
}

// runSQL runs the script against the database in the connection's shared
// secret, on Core. The last result with columns becomes the run's result,
// as a table.
func (m *Module) runSQL(ctx context.Context, p payload, out io.Writer) ([]byte, error) {
	if p.Settings.Connection == "" {
		return nil, errors.New("Choose the shared secret with the database connection")
	}
	connection, token, err := m.connection(ctx, p)
	if err != nil {
		return nil, err
	}
	var args []any
	if p.Schema != nil && p.Schema.Main {
		// Inputs declared in -- $1 name comments bind in that order.
		for _, name := range p.Schema.Order {
			args = append(args, p.Arguments[name])
		}
	} else if args, err = params(p.Arguments); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "Running SQL on %s with the connection in %s\n", p.Settings.Dialect, p.Settings.Connection)
	if err = m.fileArguments(ctx, p, args, out); err != nil {
		return nil, err
	}
	key, format, toFile, err := resultFile(p.Script, p.Job, time.Now())
	if err != nil {
		return nil, err
	}
	var files ObjectFiles
	var file *rowFile
	if toFile {
		if files, err = m.files(ctx, p, true); err != nil {
			return nil, err
		}
		if file, err = newRowFile(format); err != nil {
			return nil, err
		}
		defer file.Close()
	}
	var results []resultSet
	switch p.Settings.Dialect {
	case "postgresql":
		results, err = postgres(ctx, connection, p.Script, args, file)
	case "mysql", "mssql", "oracle":
		results, err = database(ctx, p.Settings.Dialect, connection, token, p.Script, args, file)
	case "bigquery":
		results, err = bigquery(ctx, connection, p.Script, args, file)
	case "snowflake":
		results, err = snowflake(ctx, connection, p.Script, args, file)
	default:
		return nil, errors.New("Unsupported SQL database")
	}
	var table []byte
	for i, r := range results {
		if len(results) > 1 {
			fmt.Fprintf(out, "\nResult %d\n", i+1)
		}
		r.print(out)
		if len(r.columns) > 0 {
			rows := [][]string{r.columns}
			rows = append(rows, r.rows...)
			table, _ = json.Marshal(map[string]any{"table-row": rows})
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return table, errors.New("Action stopped")
		}
		return table, fmt.Errorf("SQL failed: %w", err)
	}
	if !toFile {
		return table, nil
	}
	if err = file.finish(); err != nil {
		return table, err
	}
	if err = files.Put(ctx, key, file.file, file.bytes, fileFormats[format]); err != nil {
		return table, fmt.Errorf("The result could not be written to the workspace's storage: %w", err)
	}
	fmt.Fprintf(out, "\nWrote %d rows to %s in the workspace's storage\n", file.rows, key)
	return json.Marshal(map[string]any{"s3": key, "size": file.bytes, "contentType": fileFormats[format], "rows": file.rows})
}

// postgres runs a script of several statements with the simple protocol,
// or a single statement with parameters.
func postgres(ctx context.Context, dsn, script string, args []any, file *rowFile) ([]resultSet, error) {
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	if len(args) > 0 {
		if file != nil {
			// Texts, as statements without parameters return them.
			args = append([]any{pgx.QueryResultFormats{pgx.TextFormatCode}}, args...)
		}
		rows, err := conn.Query(ctx, script, args...)
		if err != nil {
			return nil, err
		}
		r, err := pgRows(rows, file)
		return []resultSet{r}, err
	}
	var out []resultSet
	reader := conn.PgConn().Exec(ctx, script)
	for reader.NextResult() {
		rr := reader.ResultReader()
		r := resultSet{}
		kinds := []columnKind{}
		for _, f := range rr.FieldDescriptions() {
			r.columns = append(r.columns, f.Name)
			kinds = append(kinds, pgKind(f.DataTypeOID))
		}
		failed := file.start(r.columns, kinds)
		for failed == nil && rr.NextRow() {
			if file == nil && len(r.rows) >= maxRows {
				r.more++
				continue
			}
			row, null := pgCells(rr.Values())
			failed = file.row(row, null)
			if len(r.rows) >= file.keep() {
				r.more++
				continue
			}
			r.rows = append(r.rows, row)
		}
		if failed != nil {
			// Closing the connection stops the statement.
			return out, failed
		}
		tag, err := rr.Close()
		if err != nil {
			reader.Close()
			return out, err
		}
		r.affected = tag.RowsAffected()
		out = append(out, r)
	}
	return out, reader.Close()
}

// pgCells are a row's values as texts, and which of them are NULL.
func pgCells(values [][]byte) ([]string, []bool) {
	row, null := make([]string, len(values)), make([]bool, len(values))
	for i, v := range values {
		if v == nil {
			row[i], null[i] = "NULL", true
		} else {
			row[i] = string(v)
		}
	}
	return row, null
}

func pgKind(oid uint32) columnKind {
	switch oid {
	case pgtype.BoolOID:
		return boolColumn
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.OIDOID, pgtype.Float4OID, pgtype.Float8OID, pgtype.NumericOID:
		return numberColumn
	case pgtype.JSONOID, pgtype.JSONBOID:
		return jsonColumn
	}
	return textColumn
}

func pgRows(rows pgx.Rows, file *rowFile) (resultSet, error) {
	defer rows.Close()
	r := resultSet{}
	kinds := []columnKind{}
	for _, f := range rows.FieldDescriptions() {
		r.columns = append(r.columns, f.Name)
		kinds = append(kinds, pgKind(f.DataTypeOID))
	}
	if err := file.start(r.columns, kinds); err != nil {
		return r, err
	}
	if file != nil {
		for rows.Next() {
			row, null := pgCells(rows.RawValues())
			if err := file.row(row, null); err != nil {
				return r, err
			}
			if len(r.rows) >= file.keep() {
				r.more++
				continue
			}
			r.rows = append(r.rows, row)
		}
		r.affected = rows.CommandTag().RowsAffected()
		return r, rows.Err()
	}
	for rows.Next() {
		if len(r.rows) >= maxRows {
			r.more++
			continue
		}
		values, err := rows.Values()
		if err != nil {
			return r, err
		}
		row := make([]string, len(values))
		for i, v := range values {
			row[i] = cell(v)
		}
		r.rows = append(r.rows, row)
	}
	r.affected = rows.CommandTag().RowsAffected()
	return r, rows.Err()
}

// database runs MySQL, SQL Server and Oracle through database/sql. MySQL
// runs several statements when the connection allows them
// (multiStatements=true); SQL Server runs batches; Oracle one statement.
func database(ctx context.Context, dialect, dsn, token, script string, args []any, file *rowFile) ([]resultSet, error) {
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	driver := map[string]string{"mysql": "mysql", "mssql": "sqlserver", "oracle": "oracle"}[dialect]
	if dialect == "oracle" {
		script = strings.TrimSuffix(strings.TrimSpace(script), ";")
	}
	db, err := sql.Open(driver, dsn)
	if token != "" && dialect == "mssql" {
		// Signed in with Entra ID: the access token, not a password.
		var connector sqldriver.Connector
		if connector, err = mssql.NewAccessTokenConnector(dsn, func() (string, error) { return token, nil }); err == nil {
			db = sql.OpenDB(connector)
		}
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.QueryContext(ctx, script, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []resultSet
	for {
		r := resultSet{}
		r.columns, _ = rows.Columns()
		kinds := make([]columnKind, len(r.columns))
		if types, err := rows.ColumnTypes(); err == nil {
			for i, t := range types {
				kinds[i] = kindOf(t.DatabaseTypeName())
			}
		}
		if err = file.start(r.columns, kinds); err != nil {
			return out, err
		}
		for rows.Next() {
			if file == nil && len(r.rows) >= maxRows {
				r.more++
				continue
			}
			values := make([]any, len(r.columns))
			pointers := make([]any, len(values))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err = rows.Scan(pointers...); err != nil {
				return out, err
			}
			row, null := make([]string, len(values)), make([]bool, len(values))
			for i, v := range values {
				row[i], null[i] = cell(v), v == nil
			}
			if err = file.row(row, null); err != nil {
				return out, err
			}
			if len(r.rows) >= file.keep() {
				r.more++
				continue
			}
			r.rows = append(r.rows, row)
		}
		if err = rows.Err(); err != nil {
			return out, err
		}
		if len(r.columns) > 0 || len(out) == 0 {
			out = append(out, r)
		}
		if !rows.NextResultSet() {
			break
		}
	}
	return out, rows.Err()
}

// BigQuery: the secret is a service account key, optionally with
// "location" and "endpoint" (for testing) next to its fields.
func bigquery(ctx context.Context, secret, script string, args []any, file *rowFile) ([]resultSet, error) {
	var key struct {
		ProjectID string `json:"project_id"`
		Location  string `json:"location"`
		Endpoint  string `json:"endpoint"`
	}
	if err := json.Unmarshal([]byte(secret), &key); err != nil || key.ProjectID == "" {
		return nil, errors.New("The BigQuery connection is a service account key with project_id")
	}
	credentials, err := google.CredentialsFromJSON(ctx, []byte(secret), "https://www.googleapis.com/auth/bigquery")
	if err != nil {
		return nil, err
	}
	token, err := credentials.TokenSource.Token()
	if err != nil {
		return nil, fmt.Errorf("BigQuery sign-in: %w", err)
	}
	endpoint := strings.TrimRight(key.Endpoint, "/")
	if endpoint == "" {
		endpoint = "https://bigquery.googleapis.com"
	}
	body := map[string]any{"query": script, "useLegacySql": false, "timeoutMs": 60000, "maxResults": maxRows}
	if key.Location != "" {
		body["location"] = key.Location
	}
	if len(args) > 0 {
		parameters := []map[string]any{}
		for _, a := range args {
			kind, value := "STRING", fmt.Sprint(a)
			switch a.(type) {
			case float64:
				kind = "FLOAT64"
			case bool:
				kind = "BOOL"
			}
			parameters = append(parameters, map[string]any{"parameterType": map[string]string{"type": kind}, "parameterValue": map[string]string{"value": value}})
		}
		body["parameterMode"], body["queryParameters"] = "POSITIONAL", parameters
	}
	type response struct {
		JobComplete  bool                             `json:"jobComplete"`
		JobReference struct{ JobID, Location string } `json:"jobReference"`
		PageToken    string                           `json:"pageToken"`
		Schema       struct {
			Fields []struct{ Name, Type, Mode string }
		} `json:"schema"`
		Rows      []struct{ F []struct{ V any } } `json:"rows"`
		TotalRows string                          `json:"totalRows"`
		NumDML    string                          `json:"numDmlAffectedRows"`
		Error     *struct{ Message string }       `json:"error"`
	}
	call := func(method, url string, in any) (response, error) {
		var r response
		var reader io.Reader
		if in != nil {
			b, _ := json.Marshal(in)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, url, reader)
		req.Header.Set("Authorization", "Bearer "+token.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return r, err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		_ = json.Unmarshal(b, &r)
		if res.StatusCode != 200 {
			if r.Error != nil {
				return r, errors.New(r.Error.Message)
			}
			return r, fmt.Errorf("BigQuery returned %d", res.StatusCode)
		}
		return r, nil
	}
	r, err := call("POST", endpoint+"/bigquery/v2/projects/"+key.ProjectID+"/queries", body)
	for err == nil && !r.JobComplete {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		r, err = call("GET", endpoint+"/bigquery/v2/projects/"+key.ProjectID+"/queries/"+r.JobReference.JobID+"?location="+r.JobReference.Location+"&maxResults=1000&timeoutMs=10000", nil)
	}
	if err != nil {
		return nil, err
	}
	out := resultSet{}
	kinds := []columnKind{}
	for _, f := range r.Schema.Fields {
		out.columns = append(out.columns, f.Name)
		kind := kindOf(f.Type)
		if f.Mode == "REPEATED" {
			kind = jsonColumn
		}
		kinds = append(kinds, kind)
	}
	if err = file.start(out.columns, kinds); err != nil {
		return nil, err
	}
	for page := r; ; {
		for _, row := range page.Rows {
			values, null := make([]string, len(row.F)), make([]bool, len(row.F))
			for i, f := range row.F {
				values[i], null[i] = cell(f.V), f.V == nil
				if _, text := f.V.(string); file != nil && !text && f.V != nil {
					raw, _ := json.Marshal(f.V)
					values[i] = string(raw)
				}
			}
			if err = file.row(values, null); err != nil {
				return nil, err
			}
			if len(out.rows) < file.keep() {
				out.rows = append(out.rows, values)
			}
		}
		if file == nil || page.PageToken == "" {
			break
		}
		// A file takes every page of the result.
		if page, err = call("GET", endpoint+"/bigquery/v2/projects/"+key.ProjectID+"/queries/"+r.JobReference.JobID+"?location="+r.JobReference.Location+"&maxResults=10000&pageToken="+url.QueryEscape(page.PageToken), nil); err != nil {
			return nil, err
		}
	}
	var total, dml int
	fmt.Sscan(r.TotalRows, &total)
	fmt.Sscan(r.NumDML, &dml)
	if total > len(out.rows) {
		out.more = total - len(out.rows)
	}
	out.affected = int64(dml)
	return []resultSet{out}, nil
}

// Snowflake: the secret is JSON with account, user, privateKey (PKCS#8
// PEM for key-pair authentication) and optionally warehouse, database,
// schema, role and endpoint. One statement per run.
func snowflake(ctx context.Context, secret, script string, args []any, file *rowFile) ([]resultSet, error) {
	var c struct {
		Account, User, PrivateKey, Warehouse, Database, Schema, Role, Endpoint string
	}
	if err := json.Unmarshal([]byte(secret), &c); err != nil || c.Account == "" || c.User == "" || c.PrivateKey == "" {
		return nil, errors.New("The Snowflake connection is JSON with account, user and privateKey")
	}
	block, _ := pem.Decode([]byte(c.PrivateKey))
	if block == nil {
		return nil, errors.New("The Snowflake privateKey is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("The Snowflake privateKey must be an unencrypted PKCS#8 RSA key")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("The Snowflake privateKey must be RSA")
	}
	public, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	fingerprint := sha256.Sum256(public)
	account := strings.ToUpper(strings.Split(c.Account, ".")[0])
	user := strings.ToUpper(c.User)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	token, err := jwt.Signed(signer).Claims(jwt.Claims{
		Issuer: account + "." + user + ".SHA256:" + base64.StdEncoding.EncodeToString(fingerprint[:]), Subject: account + "." + user,
		IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Hour)),
	}).Serialize()
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(c.Endpoint, "/")
	if endpoint == "" {
		endpoint = "https://" + strings.ToLower(c.Account) + ".snowflakecomputing.com"
	}
	body := map[string]any{"statement": script, "timeout": 3600}
	for k, v := range map[string]string{"warehouse": c.Warehouse, "database": c.Database, "schema": c.Schema, "role": c.Role} {
		if v != "" {
			body[k] = v
		}
	}
	if len(args) > 0 {
		bindings := map[string]any{}
		for i, a := range args {
			kind := "TEXT"
			switch a.(type) {
			case float64:
				kind = "REAL"
			case bool:
				kind = "BOOLEAN"
			}
			bindings[fmt.Sprint(i+1)] = map[string]string{"type": kind, "value": fmt.Sprint(a)}
		}
		body["bindings"] = bindings
	}
	type response struct {
		Message           string `json:"message"`
		StatementHandle   string `json:"statementHandle"`
		ResultSetMetaData *struct {
			NumRows       int                           `json:"numRows"`
			RowType       []struct{ Name, Type string } `json:"rowType"`
			PartitionInfo []json.RawMessage             `json:"partitionInfo"`
		} `json:"resultSetMetaData"`
		Data  [][]*string `json:"data"`
		Stats *struct {
			NumRowsInserted, NumRowsUpdated, NumRowsDeleted int64
		} `json:"stats"`
	}
	call := func(method, url string, in any) (response, int, error) {
		var r response
		var reader io.Reader
		if in != nil {
			b, _ := json.Marshal(in)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, url, reader)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Snowflake-Authorization-Token-Type", "KEYPAIR_JWT")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return r, 0, err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		_ = json.Unmarshal(b, &r)
		if res.StatusCode != 200 && res.StatusCode != 202 {
			if r.Message != "" {
				return r, res.StatusCode, errors.New(r.Message)
			}
			return r, res.StatusCode, fmt.Errorf("Snowflake returned %d", res.StatusCode)
		}
		return r, res.StatusCode, nil
	}
	r, status, err := call("POST", endpoint+"/api/v2/statements", body)
	for err == nil && status == 202 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		r, status, err = call("GET", endpoint+"/api/v2/statements/"+r.StatementHandle, nil)
	}
	if err != nil {
		return nil, err
	}
	out := resultSet{}
	if r.ResultSetMetaData != nil {
		kinds := []columnKind{}
		for _, t := range r.ResultSetMetaData.RowType {
			out.columns = append(out.columns, t.Name)
			kinds = append(kinds, kindOf(t.Type))
		}
		if err = file.start(out.columns, kinds); err != nil {
			return nil, err
		}
		data := r.Data
		for part := 1; ; part++ {
			for _, row := range data {
				if file == nil && len(out.rows) >= maxRows {
					break
				}
				values, null := make([]string, len(row)), make([]bool, len(row))
				for i, v := range row {
					if null[i] = v == nil; null[i] {
						values[i] = "NULL"
					} else {
						values[i] = *v
					}
				}
				if err = file.row(values, null); err != nil {
					return nil, err
				}
				if len(out.rows) < file.keep() {
					out.rows = append(out.rows, values)
				}
			}
			if file == nil || part >= len(r.ResultSetMetaData.PartitionInfo) {
				break
			}
			// A file takes every partition of the result.
			next, _, err := call("GET", endpoint+"/api/v2/statements/"+r.StatementHandle+"?partition="+strconv.Itoa(part), nil)
			if err != nil {
				return nil, err
			}
			data = next.Data
		}
		out.more = r.ResultSetMetaData.NumRows - len(out.rows)
	}
	if r.Stats != nil {
		out.affected = r.Stats.NumRowsInserted + r.Stats.NumRowsUpdated + r.Stats.NumRowsDeleted
		if len(out.columns) == 1 && strings.HasPrefix(out.columns[0], "number of rows") {
			out.columns = nil
		}
	}
	return []resultSet{out}, nil
}
