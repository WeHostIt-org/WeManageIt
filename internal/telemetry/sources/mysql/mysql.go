// Package mysql is the MySQL / MariaDB data source: text SQL with Grafana's
// time macros, run read-only. Each query runs alone (multiple statements
// are disabled in the driver and refused before sending) in a START
// TRANSACTION READ ONLY transaction that is rolled back, with a 30 second
// execution limit, and reads at most 50 000 rows. Connections dial through
// the outbound guard.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	driver "github.com/go-sql-driver/mysql"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

// DefaultPort is MySQL's port.
const DefaultPort = 3306

// TLSModes are the accepted tls values.
var TLSModes = []string{"false", "true", "skip-verify", "preferred"}

func init() {
	sources.Register(sources.Kind{
		ID:            "mysql",
		Name:          "MySQL / MariaDB",
		Description:   "Chart and tabulate data from a MySQL or MariaDB database with SQL. Queries only read: each one runs in a read-only transaction that is rolled back, one statement at a time, with a 30 second limit.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "sql",
		SecretFields:  []string{"password"},
		SettingFields: sqlsource.Settings(strconv.Itoa(DefaultPort), sources.SettingField{
			Name: "tls", Label: "TLS", Type: "select", Options: TLSModes,
			Help: "true encrypts and checks the server's certificate; skip-verify encrypts without checking; preferred encrypts when the server offers it. Default false.",
		}),
		URLRequired: false,
		New: func(cfg sources.Config, _ sources.Deps) (sources.Source, error) {
			return New(cfg)
		},
	})
}

// Source is a MySQL / MariaDB data source.
type Source struct {
	cfg sources.Config
	mu  sync.Mutex
	db  *sql.DB
}

// New checks the configuration and returns a source; the connection pool
// opens on first use.
func New(cfg sources.Config) (*Source, error) {
	if _, err := driverConfig(cfg); err != nil {
		return nil, scrub(cfg, err)
	}
	return &Source{cfg: cfg}, nil
}

type nopLogger struct{}

func (nopLogger) Print(...any) {}

// driverConfig builds the driver configuration: guarded dial per source,
// no multiple statements, no LOAD DATA LOCAL.
func driverConfig(cfg sources.Config) (*driver.Config, error) {
	host := strings.TrimSpace(cfg.Setting("host"))
	if host == "" {
		return nil, errors.New("the host is required")
	}
	if strings.ContainsAny(host, "/()") {
		return nil, errors.New("the host must be a name or address")
	}
	mode := cfg.Setting("tls")
	if mode == "" {
		mode = "false"
	}
	ok := false
	for _, m := range TLSModes {
		ok = ok || m == mode
	}
	if !ok {
		return nil, fmt.Errorf("tls must be one of %s", strings.Join(TLSModes, ", "))
	}
	user := cfg.Setting("user")
	if user == "" {
		user = "root"
	}
	dc := driver.NewConfig()
	dc.User = user
	dc.Passwd = cfg.Secrets["password"]
	dc.Net = "tcp"
	dc.Addr = net.JoinHostPort(host, strconv.Itoa(sqlsource.Port(cfg, DefaultPort)))
	dc.DBName = cfg.Setting("database")
	dc.TLSConfig = mode
	dc.DialFunc = guard.DialContext(guard.Options{AllowPrivate: cfg.AllowPrivate})
	dc.MultiStatements = false
	dc.AllowAllFiles = false
	dc.AllowCleartextPasswords = false
	dc.InterpolateParams = false
	dc.ParseTime = true
	dc.Loc = time.UTC
	dc.Timeout = 10 * time.Second
	dc.ReadTimeout = sqlsource.QueryTimeout + 5*time.Second
	dc.WriteTimeout = sqlsource.QueryTimeout
	dc.Logger = nopLogger{}
	return dc, nil
}

func scrub(cfg sources.Config, err error) error {
	if err == nil {
		return nil
	}
	return sources.Error(errors.New(sourceutil.Redact(cfg, err.Error())))
}

func (s *Source) getDB() (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		return s.db, nil
	}
	dc, err := driverConfig(s.cfg)
	if err != nil {
		return nil, err
	}
	conn, err := driver.NewConnector(dc)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	s.db = db
	return db, nil
}

// Close closes the connection pool.
func (s *Source) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		s.db.Close()
		s.db = nil
	}
}

// readOnly runs fn in a READ ONLY transaction, on one connection with an
// execution time limit, and rolls it back.
func (s *Source) readOnly(ctx context.Context, fn func(tx *sql.Tx) error) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET SESSION MAX_EXECUTION_TIME=30000"); err != nil {
		// MariaDB names it max_statement_time, in seconds.
		_, _ = conn.ExecContext(ctx, "SET SESSION max_statement_time=30")
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	return fn(tx)
}

// fetch runs a statement and reads at most MaxRows rows.
func fetch(ctx context.Context, tx *sql.Tx, query string, args ...any) (*sqlsource.Result, error) {
	// Cancelling drops the connection instead of reading the rows past
	// the limit.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cts, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	res := &sqlsource.Result{Columns: make([]sqlsource.Column, len(cts))}
	for i, ct := range cts {
		res.Columns[i] = sqlsource.Column{Name: ct.Name(), Type: FieldType(ct.DatabaseTypeName())}
	}
	for rows.Next() {
		if len(res.Rows) >= sqlsource.MaxRows {
			res.Truncated = true
			break
		}
		vals := make([]any, len(cts))
		ptrs := make([]any, len(cts))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		res.Rows = append(res.Rows, vals)
	}
	if res.Truncated {
		cancel()
		return res, nil
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// FieldType maps a MySQL type name to a frame field type.
func FieldType(name string) model.FieldType {
	n := strings.TrimPrefix(strings.ToUpper(name), "UNSIGNED ")
	switch n {
	case "DATETIME", "TIMESTAMP", "DATE":
		return model.FieldTime
	case "TINYINT", "SMALLINT", "MEDIUMINT", "INT", "INTEGER", "BIGINT", "DECIMAL", "NUMERIC", "FLOAT", "DOUBLE", "REAL", "YEAR":
		return model.FieldNumber
	case "BOOL", "BOOLEAN":
		return model.FieldBoolean
	case "CHAR", "VARCHAR", "TEXT", "TINYTEXT", "MEDIUMTEXT", "LONGTEXT", "ENUM", "SET", "TIME", "NCHAR", "NVARCHAR",
		"BINARY", "VARBINARY", "BLOB", "TINYBLOB", "MEDIUMBLOB", "LONGBLOB":
		return model.FieldString
	}
	return model.FieldOther
}

// Query runs the targets of req.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	frames, err := sqlsource.Run(ctx, sqlsource.MySQL, req, func(ctx context.Context, query string) (*sqlsource.Result, error) {
		var res *sqlsource.Result
		err := s.readOnly(ctx, func(tx *sql.Tx) error {
			var err error
			res, err = fetch(ctx, tx, query)
			return err
		})
		return res, err
	})
	if err != nil {
		return nil, scrub(s.cfg, err)
	}
	return frames, nil
}

// Metadata lists the tables of the current database or the columns of
// Params["table"].
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var query string
	var args []any
	switch req.What {
	case "tables":
		query = "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() ORDER BY table_name"
	case "columns":
		table := strings.Trim(strings.TrimSpace(req.Params["table"]), "`")
		if table == "" {
			return nil, errors.New("the table parameter is required")
		}
		query = "SELECT column_name FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? ORDER BY ordinal_position"
		args = []any{table}
	default:
		return nil, fmt.Errorf("MySQL has no %q metadata; ask for tables or columns", req.What)
	}
	qctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	var res *sqlsource.Result
	err := s.readOnly(qctx, func(tx *sql.Tx) error {
		var err error
		res, err = fetch(qctx, tx, query, args...)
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
	err := s.readOnly(ctx, func(tx *sql.Tx) error {
		_, err := fetch(ctx, tx, "SELECT 1")
		return err
	})
	return scrub(s.cfg, err)
}

// WriteCapable reports whether cfg's user has a privilege that changes
// data or schema (from SHOW GRANTS), so the source page can warn that a
// read-only user is advised.
func WriteCapable(ctx context.Context, cfg sources.Config) (bool, error) {
	s, err := New(cfg)
	if err != nil {
		return false, err
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	var grants []string
	err = s.readOnly(ctx, func(tx *sql.Tx) error {
		res, err := fetch(ctx, tx, "SHOW GRANTS")
		if err != nil {
			return err
		}
		for _, r := range res.Rows {
			if len(r) > 0 {
				grants = append(grants, sqlsource.Text(r[0]))
			}
		}
		return nil
	})
	if err != nil {
		return false, scrub(cfg, err)
	}
	return GrantsWrite(grants), nil
}

var writePrivileges = []string{"ALL", "ALL PRIVILEGES", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER"}

// GrantsWrite reports whether SHOW GRANTS lines give a privilege that
// writes: INSERT, UPDATE, DELETE, CREATE, DROP, ALTER or ALL PRIVILEGES.
func GrantsWrite(grants []string) bool {
	for _, g := range grants {
		u := strings.ToUpper(strings.TrimSpace(g))
		if !strings.HasPrefix(u, "GRANT ") {
			continue
		}
		on := strings.Index(u, " ON ")
		if on < 0 {
			continue // a role grant
		}
		for _, p := range splitPrivileges(u[len("GRANT "):on]) {
			p = strings.TrimSpace(p)
			for _, w := range writePrivileges {
				if p == w || strings.HasPrefix(p, w+" ") || strings.HasPrefix(p, w+"(") {
					return true
				}
			}
		}
	}
	return false
}

// splitPrivileges splits a privilege list on commas outside column lists.
func splitPrivileges(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}
