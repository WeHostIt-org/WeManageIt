package connresources

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	mssql "github.com/microsoft/go-mssqldb"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
)

// dialects maps SQL Action dialects, and what rotates passwords, to the
// resource types that connect to them.
var dialects = map[string]string{"postgresql": "postgresql", "mysql": "mysql", "mssql": "mssql", "redis": "redis"}

func text(v map[string]any, k string) string {
	switch t := v[k].(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case bool:
		return strconv.FormatBool(t)
	}
	return ""
}

func hostPort(v map[string]any, port string) string {
	if p := text(v, "port"); p != "" && p != "0" {
		port = p
	}
	return net.JoinHostPort(text(v, "host"), port)
}

// dbHost checks a database resource's host: a host name or address
// reached over TCP. An empty host or a path would make the driver use a
// local Unix socket, which on Core is Core's own database (audit 2026-11
// C-2), so neither is accepted.
func dbHost(host string) error {
	switch {
	case host == "":
		return errors.New("Give the database's host name or address")
	case strings.ContainsAny(host, "/\\@?#&=% \t\r\n,") || len(host) > 253:
		return fmt.Errorf("%q is not a host name or address; database resources connect over TCP, never through a local socket", host)
	}
	return nil
}

// DSN builds a connection string for a database resource.
func DSN(kind string, v map[string]any) (string, error) {
	switch kind {
	case "postgresql", "mysql", "mssql", "redis":
		if err := dbHost(text(v, "host")); err != nil {
			return "", err
		}
	}
	switch kind {
	case "postgresql":
		u := url.URL{Scheme: "postgres", Host: hostPort(v, "5432"), Path: "/" + text(v, "dbname"), User: url.UserPassword(text(v, "user"), text(v, "password"))}
		q := url.Values{}
		if mode := text(v, "sslmode"); mode != "" {
			q.Set("sslmode", mode)
		}
		u.RawQuery = q.Encode()
		return u.String(), nil
	case "mysql":
		c := mysql.NewConfig()
		c.User, c.Passwd, c.Net, c.Addr, c.DBName = text(v, "user"), text(v, "password"), "tcp", hostPort(v, "3306"), text(v, "database")
		if v["tls"] == true {
			c.TLSConfig = "true"
		}
		// Cloud identities send their token as a cleartext password, over TLS.
		c.AllowCleartextPasswords = v["cleartext"] == true
		c.MultiStatements = true
		return c.FormatDSN(), nil
	case "mssql":
		u := url.URL{Scheme: "sqlserver", Host: hostPort(v, "1433"), User: url.UserPassword(text(v, "user"), text(v, "password"))}
		q := url.Values{"database": {text(v, "database")}}
		if e := text(v, "encrypt"); e != "" {
			q.Set("encrypt", e)
		}
		u.RawQuery = q.Encode()
		return u.String(), nil
	case "redis":
		u := url.URL{Scheme: "redis", Host: hostPort(v, "6379"), User: url.UserPassword(text(v, "user"), text(v, "password"))}
		if v["tls"] == true {
			u.Scheme = "rediss"
		}
		return u.String(), nil
	}
	return "", fmt.Errorf("%s resources are not SQL databases", kind)
}

// Connection opens a resource as a SQL Action's connection, as the run's
// user: its connection string, and for SQL Server signed in with Entra ID
// the access token. Both are hidden in the run's output.
func (m *Module) Connection(ctx context.Context, workspace, userID, job, name, dialect string) (string, string, error) {
	u, err := m.user(ctx, userID)
	if err != nil {
		return "", "", err
	}
	value, kind, err := m.Resolve(ctx, workspace, u, job, name)
	if err != nil {
		return "", "", err
	}
	if dialects[dialect] != kind {
		return "", "", fmt.Errorf("Resource %s is a %s resource; this Action runs %s", name, kind, dialect)
	}
	c, err := m.connect(ctx, kind, value)
	if err == nil && m.Jobs != nil {
		m.Jobs.Mask(ctx, job, c.DSN, c.Token)
	}
	return c.DSN, c.Token, err
}

// test checks that a resource connects: a query for databases, a bucket
// read for S3, a request for HTTP APIs. It needs use access, and answers
// only whether it worked, never with the resource's values.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	s, level, ok := m.load(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if level < 2 {
		platform.Error(w, 403, "You may read this resource but not use it")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	value, kind, err := m.Resolve(ctx, s.WorkspaceID, workspaces.Caller(r.Context()), "", s.Name)
	start := time.Now()
	if err == nil {
		err = m.check(ctx, kind, value)
	}
	out := TestResult{OK: err == nil, Message: "Connected", Milliseconds: time.Since(start).Milliseconds()}
	if err != nil {
		out.Message = scrub(err.Error(), value)
	}
	outcome := "success"
	if !out.OK {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "resource.test", s.ID, outcome)
	platform.JSON(w, 200, out)
}

// scrub removes a resource's string values from a driver's message.
func scrub(message string, value map[string]any) string {
	for k, v := range value {
		if s, ok := v.(string); ok && len(s) >= 4 && k != "host" && k != "user" && k != "database" && k != "dbname" && k != "bucket" {
			message = strings.ReplaceAll(message, s, "[REDACTED]")
		}
	}
	return message
}

func (m *Module) check(ctx context.Context, kind string, v map[string]any) error {
	if err := netguard.Refused(); err != nil {
		return err
	}
	switch kind {
	case "postgresql":
		c, err := m.connect(ctx, kind, v)
		if err != nil {
			return err
		}
		conn, err := pgx.Connect(ctx, c.DSN)
		if err != nil {
			return err
		}
		defer conn.Close(context.Background())
		var one int
		return conn.QueryRow(ctx, "SELECT 1").Scan(&one)
	case "mysql", "mssql":
		c, err := m.connect(ctx, kind, v)
		if err != nil {
			return err
		}
		driver := map[string]string{"mysql": "mysql", "mssql": "sqlserver"}[kind]
		db, err := sql.Open(driver, c.DSN)
		if c.Token != "" {
			var connector sqldriver.Connector
			if connector, err = mssql.NewAccessTokenConnector(c.DSN, func() (string, error) { return c.Token, nil }); err == nil {
				db = sql.OpenDB(connector)
			}
		}
		if err != nil {
			return err
		}
		defer db.Close()
		return db.PingContext(ctx)
	case "s3":
		c := S3Client(v)
		_, err := c.Exists(ctx, ".wemanageit-connection-test")
		return err
	case "http":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, text(v, "baseUrl"), nil)
		if err != nil {
			return errors.New("The base address is not a valid URL")
		}
		if a := text(v, "authorization"); a != "" {
			req.Header.Set("Authorization", a)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode >= 500 {
			return fmt.Errorf("The API answered HTTP %d", res.StatusCode)
		}
		return nil
	}
	return errors.New(kind + " resources cannot be tested yet")
}

// S3Client is a client for an S3 resource.
func S3Client(v map[string]any) *s3.Client {
	endpoint := text(v, "endpoint")
	region := text(v, "region")
	if region == "" {
		region = "us-east-1"
	}
	if endpoint == "" {
		endpoint = "https://s3." + region + ".amazonaws.com"
	}
	return &s3.Client{Endpoint: endpoint, Region: region, Bucket: text(v, "bucket"), AccessKey: text(v, "accessKeyId"), SecretKey: text(v, "secretAccessKey"), PathStyle: v["pathStyle"] == true}
}
