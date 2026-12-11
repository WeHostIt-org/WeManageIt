package mssql

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/microsoft/go-mssqldb/msdsn"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

func TestDriverConfig(t *testing.T) {
	cfg := sourcetest.Config("mssql", "", map[string]any{"host": "db.example", "port": 1434.0, "database": "app", "user": "reader", "encrypt": "strict"}, map[string]string{"password": "pw-secret"})
	c, err := driverConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "db.example" || c.Port != 1434 || c.Database != "app" || c.User != "reader" || c.Password != "pw-secret" || c.Encryption != msdsn.EncryptionStrict {
		t.Fatalf("config %+v", c)
	}
	for _, settings := range []map[string]any{{}, {"host": "db"}, {"host": "db\\SQLEXPRESS", "user": "u"}, {"host": "db", "user": "u", "encrypt": "maybe"}} {
		if _, err := New(sourcetest.Config("mssql", "", settings, nil)); err == nil {
			t.Errorf("%v: want an error", settings)
		}
	}
	k, ok := sources.Lookup("mssql")
	if !ok || k.QueryLanguage != "sql" || k.URLRequired || len(k.SecretFields) != 1 || k.SecretFields[0] != "password" || !k.Caps.Alerting {
		t.Fatalf("kind %+v", k)
	}
}

func TestRefusesPrivateAndHidesPassword(t *testing.T) {
	cfg := sourcetest.Config("mssql", "", map[string]any{"host": "127.0.0.1", "port": 1.0, "user": "sa"}, map[string]string{"password": "pw-secret-123"})
	cfg.AllowPrivate = false
	src, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.(*Source).Close()
	for _, run := range []func() error{
		func() error { return src.Health(context.Background()) },
		func() error {
			_, err := src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"rawSql": "SELECT 1 AS v", "format": "table"})))
			return err
		},
	} {
		err := run()
		if err == nil || !strings.Contains(err.Error(), "private network") || strings.Contains(err.Error(), "pw-secret-123") {
			t.Fatalf("want a private network refusal without the password, got %v", err)
		}
	}
}

func TestPrepareTSQL(t *testing.T) {
	req := sourcetest.Request()
	q := sourcetest.Query("A", nil)
	stmt, _, err := sqlsource.Prepare("SELECT $__timeGroupAlias(ts, '5m'), avg(v) AS v FROM [m;x] WHERE $__timeFilter(ts) GROUP BY $__timeGroup(ts, '5m') ORDER BY 1;", sqlsource.MSSQL, req, q)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stmt, "DATEDIFF_BIG(second, '1970-01-01', ts)/300") || !strings.Contains(stmt, "BETWEEN '2026-10-01T11:00:00.000Z'") || strings.HasSuffix(stmt, ";") {
		t.Fatalf("statement %s", stmt)
	}
	if _, _, err := sqlsource.Prepare("SELECT 1; DROP TABLE t", sqlsource.MSSQL, req, q); !errors.Is(err, sqlsource.ErrMultipleStatements) {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func TestFieldType(t *testing.T) {
	for name, want := range map[string]model.FieldType{"DATETIME2": model.FieldTime, "DATETIMEOFFSET": model.FieldTime, "BIGINT": model.FieldNumber, "MONEY": model.FieldNumber,
		"BIT": model.FieldBoolean, "NVARCHAR": model.FieldString, "UNIQUEIDENTIFIER": model.FieldString, "VARBINARY": model.FieldOther} {
		if got := FieldType(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	id := []byte{0x67, 0x45, 0x23, 0x01, 0xab, 0x89, 0xef, 0xcd, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	if got := convert("UNIQUEIDENTIFIER", id); got != "01234567-89AB-CDEF-0123-456789ABCDEF" {
		t.Fatalf("uniqueidentifier %v", got)
	}
}

// TestLive runs against a real server when WMI_TEST_MSSQL_DSN is set
// (sqlserver://user:password@host:port?database=...).
func TestLive(t *testing.T) {
	raw := os.Getenv("WMI_TEST_MSSQL_DSN")
	if raw == "" {
		t.Skip("WMI_TEST_MSSQL_DSN is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	cfg := sourcetest.Config("mssql", "", map[string]any{"host": u.Hostname(), "port": u.Port(), "user": u.User.Username(),
		"database": u.Query().Get("database"), "encrypt": "disable"}, map[string]string{"password": pw})
	src := sourcetest.Open(t, cfg)
	defer src.(*Source).Close()
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"format": "table",
		"rawSql": "SELECT CAST('2026-10-01T11:30:00' AS datetime2) AS time, 42 AS v, N'a;b' AS s"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Len() != 1 || sourcetest.Field(t, f, "v").Values[0] != 42.0 || sourcetest.Field(t, f, "s").Values[0] != "a;b" {
		t.Fatalf("frame %+v", f)
	}
	// A change is rolled back.
	_, _ = src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"format": "table",
		"rawSql": "CREATE TABLE wmi_obs_should_not_exist (x int)"})))
	tables, _ := src.Metadata(ctx, sources.MetaRequest{What: "tables", Search: "wmi_obs_should_not_exist"})
	if len(tables) != 0 {
		t.Fatalf("the change was kept: %v", tables)
	}
}
