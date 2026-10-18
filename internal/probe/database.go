package probe

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	mssql "github.com/microsoft/go-mssqldb"
	goora "github.com/sijms/go-ora/v2"
)

func init() {
	Register("postgres", checkPostgres)
	Register("mysql", checkSQL(mysqlConnector))
	Register("sqlserver", checkSQL(sqlserverConnector))
	Register("oracledb", checkSQL(oracleConnector))
	for _, t := range []string{"postgres", "mysql", "sqlserver", "oracledb"} {
		RegisterValidator(t, validateDatabase)
	}
}

func validateDatabase(s *Spec) error {
	if err := need("connection string", s.DatabaseConnectionString); err != nil {
		return err
	}
	var err error
	switch s.Type {
	case "mysql":
		_, err = mysqlConfig(s.DatabaseConnectionString)
	case "postgres":
		_, err = pgx.ParseConfig(s.DatabaseConnectionString)
	case "oracledb":
		_, err = oracleURL(s)
	}
	if err != nil {
		return errors.New(redactSecrets("connection string: "+err.Error(), dbSecrets(s)...))
	}
	return nil
}

func dbQuery(s *Spec) string {
	if q := strings.TrimSpace(s.DatabaseQuery); q != "" {
		return q
	}
	if s.Type == "oracledb" {
		return "SELECT 1 FROM DUAL"
	}
	return "SELECT 1"
}

// dbFail is a failed Result for err with the connection string's secrets
// removed (drivers sometimes echo the DSN).
func dbFail(s *Spec, err error) Result {
	return fail("%s", redactSecrets(err.Error(), dbSecrets(s)...))
}

func checkPostgres(ctx context.Context, s *Spec, env *Env) Result {
	cfg, err := pgx.ParseConfig(s.DatabaseConnectionString)
	if err != nil {
		return dbFail(s, fmt.Errorf("connection string: %w", err))
	}
	cfg.DialFunc = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return env.dial(ctx, s.network("tcp"), addr)
	}
	cfg.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		return env.resolver().LookupHost(ctx, host)
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return dbFail(s, err)
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(ctx, dbQuery(s))
	if err != nil {
		return dbFail(s, err)
	}
	n := 0
	for rows.Next() {
		n++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return dbFail(s, err)
	}
	return ok("query returned %d row(s)", n)
}

// checkSQL checks a database/sql database: connect through the connector
// and run the query on one connection that is closed afterwards.
func checkSQL(connector func(s *Spec, env *Env) (driver.Connector, error)) Checker {
	return func(ctx context.Context, s *Spec, env *Env) Result {
		c, err := connector(s, env)
		if err != nil {
			return dbFail(s, fmt.Errorf("connection string: %w", err))
		}
		db := sql.OpenDB(c)
		defer db.Close()
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(0)
		rows, err := db.QueryContext(ctx, dbQuery(s))
		if err != nil {
			return dbFail(s, err)
		}
		n := 0
		for rows.Next() {
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return dbFail(s, err)
		}
		return ok("query returned %d row(s)", n)
	}
}

// mysqlConfig parses a driver DSN (user:pass@tcp(host:3306)/db) or a
// mysql://user:pass@host:3306/db URL, as Kuma uses.
func mysqlConfig(cs string) (*mysql.Config, error) {
	cs = strings.TrimSpace(cs)
	if !strings.HasPrefix(strings.ToLower(cs), "mysql://") && !strings.HasPrefix(strings.ToLower(cs), "mariadb://") {
		return mysql.ParseDSN(cs)
	}
	u, err := url.Parse(cs)
	if err != nil {
		return nil, errors.New("not a valid mysql:// URL")
	}
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	cfg.Addr = net.JoinHostPort(host, port)
	if u.User != nil {
		cfg.User = u.User.Username()
		cfg.Passwd, _ = u.User.Password()
	}
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	if q := u.RawQuery; q != "" {
		// Reuse the DSN parser for parameters (tls, charset, …).
		p, err := mysql.ParseDSN("/?" + q)
		if err != nil {
			return nil, err
		}
		p.User, p.Passwd, p.Net, p.Addr, p.DBName = cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.DBName
		cfg = p
	}
	return cfg, nil
}

func mysqlConnector(s *Spec, env *Env) (driver.Connector, error) {
	cfg, err := mysqlConfig(s.DatabaseConnectionString)
	if err != nil {
		return nil, err
	}
	cfg.DialFunc = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return env.dial(ctx, s.network("tcp"), addr)
	}
	return mysql.NewConnector(cfg)
}

type envDialer struct {
	s   *Spec
	env *Env
}

func (d envDialer) DialContext(ctx context.Context, _, addr string) (net.Conn, error) {
	return d.env.dial(ctx, d.s.network("tcp"), addr)
}

// sqlserverConnector accepts ADO strings (Server=host,1433;Database=…;User
// Id=…;Password=…;Encrypt=…) and sqlserver:// URLs; the driver parses both.
func sqlserverConnector(s *Spec, env *Env) (driver.Connector, error) {
	c, err := mssql.NewConnector(strings.TrimSpace(s.DatabaseConnectionString))
	if err != nil {
		return nil, err
	}
	c.Dialer = envDialer{s, env}
	return c, nil
}

// oracleURL turns the connection string into a go-ora URL. It accepts
// oracle://user:pass@host:1521/service, user/pass@host:1521/service and
// host:1521/service with the credentials in Auth (Kuma keeps them apart).
func oracleURL(s *Spec) (string, error) {
	cs := strings.TrimSpace(s.DatabaseConnectionString)
	if strings.HasPrefix(strings.ToLower(cs), "oracle://") {
		if _, err := url.Parse(cs); err != nil {
			return "", errors.New("not a valid oracle:// URL")
		}
		return cs, nil
	}
	var user, pass string
	if s.Auth != nil {
		user, pass = s.Auth.Username, s.Auth.Password
	}
	if at := strings.LastIndex(cs, "@"); at >= 0 {
		cred := cs[:at]
		cs = cs[at+1:]
		u, p, _ := strings.Cut(cred, "/")
		user, pass = u, p
	}
	cs = strings.TrimPrefix(cs, "//")
	hostPort, service, _ := strings.Cut(cs, "/")
	host, portStr, err := net.SplitHostPort(hostPort)
	if err != nil {
		host, portStr = hostPort, "1521"
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || host == "" {
		return "", errors.New("expected host:port/service or an oracle:// URL")
	}
	return goora.BuildUrl(host, port, service, user, pass, nil), nil
}

func oracleConnector(s *Spec, env *Env) (driver.Connector, error) {
	u, err := oracleURL(s)
	if err != nil {
		return nil, err
	}
	c := goora.NewConnector(u)
	if oc, isOra := c.(*goora.OracleConnector); isOra {
		oc.Dialer(envDialer{s, env})
	}
	return c, nil
}

// connSecrets lists the parts of a connection string that must not appear
// in a message: the string itself and any password in it.
func connSecrets(cs string) []string {
	out := []string{cs}
	if u, err := url.Parse(strings.TrimSpace(cs)); err == nil && u.User != nil {
		if p, set := u.User.Password(); set {
			out = append(out, p, url.QueryEscape(p), url.PathEscape(p))
		}
	}
	// key=value pairs (ADO, libpq keyword form).
	for _, part := range strings.FieldsFunc(cs, func(r rune) bool { return r == ';' || r == ' ' || r == '&' || r == '?' }) {
		k, v, found := strings.Cut(part, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		if found && (strings.Contains(k, "password") || k == "pwd") {
			out = append(out, strings.Trim(strings.TrimSpace(v), `'"`))
		}
	}
	// user:pass@ forms the URL parser rejects (mysql DSN) and user/pass@.
	if at := strings.LastIndex(cs, "@"); at > 0 {
		cred := cs[:at]
		if i := strings.LastIndex(cred, "//"); i >= 0 {
			cred = cred[i+2:]
		}
		if _, p, found := strings.Cut(cred, ":"); found {
			out = append(out, p)
		}
		if _, p, found := strings.Cut(cred, "/"); found {
			out = append(out, p)
		}
	}
	return out
}

// redactSecrets replaces each secret (of three or more characters) in msg.
func redactSecrets(msg string, secrets ...string) string {
	for _, sec := range secrets {
		if len(sec) >= 3 {
			msg = strings.ReplaceAll(msg, sec, "***")
		}
	}
	return msg
}

// dbSecrets is what a database check's messages must not show: the
// connection string's secrets and, for Oracle, the password kept apart in
// Auth (raw and as it is escaped into the driver's URL).
func dbSecrets(s *Spec) []string {
	out := connSecrets(s.DatabaseConnectionString)
	if s.Type == "oracledb" && s.Auth != nil && s.Auth.Password != "" {
		p := s.Auth.Password
		out = append(out, p, url.QueryEscape(p), url.PathEscape(p))
	}
	return out
}
