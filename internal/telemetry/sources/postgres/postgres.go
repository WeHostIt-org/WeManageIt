// Package postgres is the PostgreSQL data source: text SQL with Grafana's
// time macros, run read-only. Sessions start with
// default_transaction_read_only, a statement timeout and an idle
// transaction timeout; each query runs alone in a READ ONLY transaction that
// is rolled back, through the extended protocol (which refuses several
// statements), and reads at most 50 000 rows. Connections dial through the
// outbound guard.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

// DefaultPort is PostgreSQL's port.
const DefaultPort = 5432

// SSLModes are the accepted sslmode values.
var SSLModes = []string{"disable", "require", "verify-ca", "verify-full"}

func init() {
	sources.Register(sources.Kind{
		ID:            "postgres",
		Name:          "PostgreSQL",
		Description:   "Chart and tabulate data from a PostgreSQL database with SQL. Queries only read: each one runs in a read-only transaction that is rolled back, one statement at a time, with a 30 second limit.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "sql",
		SecretFields:  []string{"password"},
		SettingFields: sqlsource.Settings(strconv.Itoa(DefaultPort), sources.SettingField{
			Name: "sslmode", Label: "TLS mode", Type: "select", Options: SSLModes,
			Help: "require encrypts the connection; verify-ca and verify-full also check the server's certificate (verify-full checks its name too). Default require.",
		}),
		URLRequired: false,
		New: func(cfg sources.Config, _ sources.Deps) (sources.Source, error) {
			return New(cfg)
		},
	})
}

// Source is a PostgreSQL data source.
type Source struct {
	cfg  sources.Config
	mu   sync.Mutex
	pool *pgxpool.Pool
}

// New checks the configuration and returns a source; the connection pool
// opens on first use.
func New(cfg sources.Config) (*Source, error) {
	if _, err := connConfig(cfg); err != nil {
		return nil, scrub(cfg, err)
	}
	return &Source{cfg: cfg}, nil
}

func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// connConfig builds the connection configuration. Every libpq setting that
// could otherwise come from the server's environment (PGPASSWORD, a
// password file, client certificates) is set explicitly.
func connConfig(cfg sources.Config) (*pgx.ConnConfig, error) {
	host := strings.TrimSpace(cfg.Setting("host"))
	if host == "" {
		return nil, errors.New("the host is required")
	}
	if strings.ContainsAny(host, ",/") {
		return nil, errors.New("the host must be one name or address")
	}
	mode := cfg.Setting("sslmode")
	if mode == "" {
		mode = "require"
	}
	ok := false
	for _, m := range SSLModes {
		ok = ok || m == mode
	}
	if !ok {
		return nil, fmt.Errorf("sslmode must be one of %s", strings.Join(SSLModes, ", "))
	}
	user := cfg.Setting("user")
	if user == "" {
		user = "postgres"
	}
	db := cfg.Setting("database")
	if db == "" {
		db = user
	}
	conn := strings.Join([]string{
		"host=" + quote(host),
		"port=" + strconv.Itoa(sqlsource.Port(cfg, DefaultPort)),
		"dbname=" + quote(db),
		"user=" + quote(user),
		"sslmode=" + mode,
		"sslcert=''", "sslkey=''", "sslrootcert=''", "sslpassword=''", "sslsni=1",
		"passfile=''", "target_session_attrs=any", "connect_timeout=10",
	}, " ")
	pc, err := pgx.ParseConfig(conn)
	if err != nil {
		// Parse errors quote the connection string: keep them out.
		return nil, errors.New("the connection settings are not valid")
	}
	pc.Password = cfg.Secrets["password"]
	pc.Fallbacks = nil
	pc.DialFunc = guard.DialContext(guard.Options{AllowPrivate: cfg.AllowPrivate})
	pc.RuntimeParams = map[string]string{
		"application_name":                    "WeManageIt",
		"default_transaction_read_only":       "on",
		"statement_timeout":                   "30000",
		"idle_in_transaction_session_timeout": "60000",
	}
	pc.DefaultQueryExecMode = pgx.QueryExecModeExec
	pc.StatementCacheCapacity = 0
	pc.DescriptionCacheCapacity = 0
	return pc, nil
}

func scrub(cfg sources.Config, err error) error {
	if err == nil {
		return nil
	}
	return sources.Error(errors.New(sourceutil.Redact(cfg, err.Error())))
}

func (s *Source) getPool(ctx context.Context) (*pgxpool.Pool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil {
		return s.pool, nil
	}
	cc, err := connConfig(s.cfg)
	if err != nil {
		return nil, err
	}
	pc, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, err
	}
	pc.ConnConfig = cc
	pc.MaxConns = 4
	pc.MinConns = 0
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	s.pool = pool
	return pool, nil
}

// Close closes the connection pool.
func (s *Source) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil {
		s.pool.Close()
		s.pool = nil
	}
}

// readOnly runs fn in a READ ONLY transaction that is always rolled back.
func (s *Source) readOnly(ctx context.Context, fn func(tx pgx.Tx) error) error {
	pool, err := s.getPool(ctx)
	if err != nil {
		return err
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck
	return fn(tx)
}

// fetch runs a statement and reads at most MaxRows rows.
func fetch(ctx context.Context, tx pgx.Tx, sql string, args ...any) (*sqlsource.Result, error) {
	// Cancelling stops the server sending the rows past the limit (the
	// connection is then discarded) instead of reading them all.
	qctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rows, err := tx.Query(qctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fds := rows.FieldDescriptions()
	res := &sqlsource.Result{Columns: make([]sqlsource.Column, len(fds))}
	for i, fd := range fds {
		res.Columns[i] = sqlsource.Column{Name: fd.Name, Type: fieldType(fd.DataTypeOID)}
	}
	for rows.Next() {
		if len(res.Rows) >= sqlsource.MaxRows {
			res.Truncated = true
			break
		}
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		res.Rows = append(res.Rows, vals)
	}
	if res.Truncated {
		cancel()
		rows.Close()
		return res, nil
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// fieldType maps a PostgreSQL type to a frame field type.
func fieldType(oid uint32) model.FieldType {
	switch oid {
	case pgtype.TimestampOID, pgtype.TimestamptzOID, pgtype.DateOID:
		return model.FieldTime
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.Float4OID, pgtype.Float8OID, pgtype.NumericOID, pgtype.OIDOID, pgtype.XIDOID, pgtype.CIDOID:
		return model.FieldNumber
	case pgtype.BoolOID:
		return model.FieldBoolean
	case pgtype.TextOID, pgtype.VarcharOID, pgtype.BPCharOID, pgtype.NameOID, pgtype.QCharOID, pgtype.UUIDOID,
		pgtype.InetOID, pgtype.CIDROID, pgtype.MacaddrOID, pgtype.TimeOID, pgtype.IntervalOID, pgtype.ByteaOID, pgtype.XMLOID, pgtype.TimetzOID:
		return model.FieldString
	}
	return model.FieldOther
}

// Query runs the targets of req.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	frames, err := sqlsource.Run(ctx, sqlsource.Postgres, req, func(ctx context.Context, sql string) (*sqlsource.Result, error) {
		var res *sqlsource.Result
		err := s.readOnly(ctx, func(tx pgx.Tx) error {
			var err error
			res, err = fetch(ctx, tx, sql)
			return err
		})
		return res, err
	})
	if err != nil {
		return nil, scrub(s.cfg, err)
	}
	return frames, nil
}

const systemSchemas = `NOT IN ('pg_catalog', 'information_schema') AND %[1]s NOT LIKE 'pg\_%%'`

// Metadata lists schemas, tables (outside the current schema as
// schema.table) or the columns of Params["table"].
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var sql string
	var args []any
	switch req.What {
	case "schemas":
		sql = "SELECT schema_name::text FROM information_schema.schemata WHERE schema_name " + fmt.Sprintf(systemSchemas, "schema_name") + " ORDER BY 1"
	case "tables":
		sql = "SELECT CASE WHEN table_schema = current_schema() THEN table_name::text ELSE table_schema || '.' || table_name END FROM information_schema.tables WHERE table_schema " +
			fmt.Sprintf(systemSchemas, "table_schema")
		if sc := req.Params["schema"]; sc != "" {
			sql += " AND table_schema = $1"
			args = append(args, sc)
		}
		sql += " ORDER BY 1"
	case "columns":
		table := strings.TrimSpace(req.Params["table"])
		if table == "" {
			return nil, errors.New("the table parameter is required")
		}
		schema := req.Params["schema"]
		if schema == "" {
			if i := strings.IndexByte(table, '.'); i > 0 {
				schema, table = table[:i], table[i+1:]
			}
		}
		schema, table = strings.Trim(schema, `"`), strings.Trim(table, `"`)
		sql = "SELECT column_name::text FROM information_schema.columns WHERE table_schema = coalesce(nullif($1, ''), current_schema()) AND table_name = $2 ORDER BY ordinal_position"
		args = []any{schema, table}
	default:
		return nil, fmt.Errorf("PostgreSQL has no %q metadata; ask for schemas, tables or columns", req.What)
	}
	qctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	var res *sqlsource.Result
	err := s.readOnly(qctx, func(tx pgx.Tx) error {
		var err error
		res, err = fetch(qctx, tx, sql, args...)
		return err
	})
	if err != nil {
		return nil, scrub(s.cfg, err)
	}
	names := make([]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		names = append(names, sqlsource.Text(r[0]))
	}
	return sqlsource.Filter(names, req.Search), nil
}

// Health runs SELECT 1.
func (s *Source) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	err := s.readOnly(ctx, func(tx pgx.Tx) error {
		_, err := fetch(ctx, tx, "SELECT 1")
		return err
	})
	return scrub(s.cfg, err)
}

// writeCheck is true when the user is a superuser, may create schemas in
// the database or objects in a schema, or may change any table outside the
// system schemas.
const writeCheck = `SELECT coalesce((SELECT rolsuper FROM pg_roles WHERE rolname = current_user), false)
 OR has_database_privilege(current_database(), 'CREATE')
 OR EXISTS (SELECT 1 FROM pg_namespace n WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_%'
            AND has_schema_privilege(n.oid, 'CREATE'))
 OR EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
            WHERE c.relkind IN ('r', 'p', 'v', 'f') AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_%'
            AND has_table_privilege(c.oid, 'INSERT,UPDATE,DELETE'))`

// WriteCapable reports whether cfg's user can change data, so the source
// page can warn that a read-only user is advised.
func WriteCapable(ctx context.Context, cfg sources.Config) (bool, error) {
	s, err := New(cfg)
	if err != nil {
		return false, err
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	var can bool
	err = s.readOnly(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, writeCheck).Scan(&can)
	})
	if err != nil {
		return false, scrub(cfg, err)
	}
	return can, nil
}
