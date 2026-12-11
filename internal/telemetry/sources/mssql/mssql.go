// Package mssql is the Microsoft SQL Server (and Azure SQL) data source:
// T-SQL with Grafana's time macros. Each query runs alone (a second
// statement is refused before sending) inside a transaction that is rolled
// back, with a 30 second limit and at most 50 000 rows read. Connections
// dial through the outbound guard; named instances (which need the SQL
// Server Browser over UDP) are not accepted, only a host and a port.
package mssql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	mssqldb "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

// DefaultPort is SQL Server's port.
const DefaultPort = 1433

// EncryptModes are the accepted encrypt values: disable sends nothing
// encrypted, false encrypts only the sign-in, true encrypts everything and
// strict uses TDS 8.0 (TLS before anything else).
var EncryptModes = []string{"true", "false", "disable", "strict"}

func init() {
	sources.Register(sources.Kind{
		ID:            "mssql",
		Name:          "Microsoft SQL Server",
		Description:   "Chart and tabulate data from Microsoft SQL Server or Azure SQL with T-SQL. Each query runs alone in a transaction that is rolled back, with a 30 second limit.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "sql",
		SecretFields:  []string{"password"},
		SettingFields: append(sqlsource.Settings(strconv.Itoa(DefaultPort), sources.SettingField{
			Name: "encrypt", Label: "Encrypt", Type: "select", Options: EncryptModes,
			Help: "true encrypts the connection and checks the certificate (the default); false encrypts only the sign-in; disable encrypts nothing; strict uses TDS 8.0.",
		}), sources.SettingField{
			Name: "tlsSkipVerify", Label: "Skip certificate check", Type: "boolean",
			Help: "Accept any server certificate. Only for test servers.",
		}),
		URLRequired: false,
		New: func(cfg sources.Config, _ sources.Deps) (sources.Source, error) {
			return New(cfg)
		},
	})
}

// Source is a SQL Server data source.
type Source struct {
	cfg sources.Config
	mu  sync.Mutex
	db  *sql.DB
}

// New checks the configuration; the connection pool opens on first use.
func New(cfg sources.Config) (*Source, error) {
	if _, err := driverConfig(cfg); err != nil {
		return nil, scrub(cfg, err)
	}
	return &Source{cfg: cfg}, nil
}

// driverConfig builds the driver's configuration from the settings.
func driverConfig(cfg sources.Config) (msdsn.Config, error) {
	host := strings.TrimSpace(cfg.Setting("host"))
	if host == "" {
		return msdsn.Config{}, errors.New("the host is required")
	}
	if strings.ContainsAny(host, `/\(),;@ `) {
		return msdsn.Config{}, errors.New("the host must be a name or address; named instances are not supported, give the instance's port instead")
	}
	mode := cfg.Setting("encrypt")
	if mode == "" {
		mode = "true"
	}
	ok := false
	for _, m := range EncryptModes {
		ok = ok || m == mode
	}
	if !ok {
		return msdsn.Config{}, fmt.Errorf("encrypt must be one of %s", strings.Join(EncryptModes, ", "))
	}
	user := strings.TrimSpace(cfg.Setting("user"))
	if user == "" {
		return msdsn.Config{}, errors.New("the user is required")
	}
	q := url.Values{}
	q.Set("encrypt", mode)
	q.Set("TrustServerCertificate", strconv.FormatBool(cfg.Bool("tlsSkipVerify")))
	q.Set("dial timeout", "10")
	q.Set("app name", "WeManageIt")
	if db := strings.TrimSpace(cfg.Setting("database")); db != "" {
		q.Set("database", db)
	}
	u := url.URL{Scheme: "sqlserver", User: url.UserPassword(user, cfg.Secrets["password"]),
		Host: net.JoinHostPort(host, strconv.Itoa(sqlsource.Port(cfg, DefaultPort))), RawQuery: q.Encode()}
	c, err := msdsn.Parse(u.String())
	if err != nil {
		return msdsn.Config{}, errors.New("the connection settings are not valid")
	}
	return c, nil
}

// guardDialer dials through the outbound guard.
type guardDialer struct {
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (d guardDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return d.dial(ctx, network, addr)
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
	c, err := driverConfig(s.cfg)
	if err != nil {
		return nil, err
	}
	conn := mssqldb.NewConnectorConfig(c)
	conn.Dialer = guardDialer{guard.DialContext(guard.Options{AllowPrivate: s.cfg.AllowPrivate})}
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

// rolledBack runs fn in a transaction on one connection and rolls it
// back, so a statement that changes data leaves nothing behind. SQL Server
// has no read-only transaction; a read-only login is still advised.
func (s *Source) rolledBack(ctx context.Context, fn func(tx *sql.Tx) error) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(ctx, "SET LOCK_TIMEOUT 30000"); err != nil {
		return err
	}
	return fn(tx)
}

// FieldType maps a SQL Server type name to a frame field type.
func FieldType(name string) model.FieldType {
	switch strings.ToUpper(name) {
	case "DATETIME", "DATETIME2", "DATETIMEOFFSET", "SMALLDATETIME", "DATE":
		return model.FieldTime
	case "TINYINT", "SMALLINT", "INT", "BIGINT", "DECIMAL", "NUMERIC", "FLOAT", "REAL", "MONEY", "SMALLMONEY":
		return model.FieldNumber
	case "BIT":
		return model.FieldBoolean
	case "CHAR", "VARCHAR", "TEXT", "NCHAR", "NVARCHAR", "NTEXT", "UNIQUEIDENTIFIER", "TIME", "XML", "SQL_VARIANT":
		return model.FieldString
	}
	return model.FieldOther
}

// convert renders uniqueidentifier bytes the way SQL Server prints them.
func convert(typeName string, v any) any {
	if strings.EqualFold(typeName, "UNIQUEIDENTIFIER") {
		if b, ok := v.([]byte); ok {
			var u mssqldb.UniqueIdentifier
			if u.Scan(b) == nil {
				return u.String()
			}
		}
	}
	return v
}

// Query runs the targets of req.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	frames, err := sqlsource.Run(ctx, sqlsource.MSSQL, req, func(ctx context.Context, query string) (*sqlsource.Result, error) {
		var res *sqlsource.Result
		err := s.rolledBack(ctx, func(tx *sql.Tx) error {
			var err error
			res, err = sqlsource.Fetch(ctx, tx, query, FieldType, convert)
			return err
		})
		return res, err
	})
	if err != nil {
		return nil, scrub(s.cfg, err)
	}
	return frames, nil
}

// Metadata lists the tables (schema.table) of the database, or the
// columns of Params["table"].
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var query string
	var args []any
	switch req.What {
	case "tables":
		query = "SELECT TABLE_SCHEMA + '.' + TABLE_NAME FROM INFORMATION_SCHEMA.TABLES ORDER BY 1"
	case "columns":
		table := strings.TrimSpace(req.Params["table"])
		if table == "" {
			return nil, errors.New("the table parameter is required")
		}
		schema, name, ok := strings.Cut(table, ".")
		if !ok {
			schema, name = "dbo", table
		}
		query = "SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = @p1 AND TABLE_NAME = @p2 ORDER BY ORDINAL_POSITION"
		args = []any{strings.Trim(schema, "[]"), strings.Trim(name, "[]")}
	default:
		return nil, fmt.Errorf("SQL Server has no %q metadata; ask for tables or columns", req.What)
	}
	qctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	var res *sqlsource.Result
	err := s.rolledBack(qctx, func(tx *sql.Tx) error {
		var err error
		res, err = sqlsource.Fetch(qctx, tx, query, FieldType, nil, args...)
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
	err := s.rolledBack(ctx, func(tx *sql.Tx) error {
		_, err := sqlsource.Fetch(ctx, tx, "SELECT 1", FieldType, nil)
		return err
	})
	return scrub(s.cfg, err)
}
