package mysql

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

func TestPrepare(t *testing.T) {
	req := sourcetest.Request()
	q := sourcetest.Query("A", nil)
	stmt, fill, err := sqlsource.Prepare("SELECT $__timeGroupAlias(created_at, '5m', previous), count(*) AS n FROM `orders;x` WHERE $__timeFilter(created_at) GROUP BY 1;", sqlsource.MySQL, req, q)
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT UNIX_TIMESTAMP(created_at) DIV 300 * 300 AS time, count(*) AS n FROM `orders;x` WHERE created_at BETWEEN FROM_UNIXTIME(1790852400) AND FROM_UNIXTIME(1790856000) GROUP BY 1"
	if stmt != want {
		t.Fatalf("got  %s\nwant %s", stmt, want)
	}
	if fill.Mode != sqlsource.FillPrevious || fill.Interval != 5*time.Minute {
		t.Fatalf("fill %+v", fill)
	}
	for _, bad := range []string{"SELECT 1; DROP TABLE t", "SELECT 'a\\\\'; DROP TABLE t", "SELECT 1 # x\n; DELETE FROM t"} {
		if _, _, err := sqlsource.Prepare(bad, sqlsource.MySQL, req, q); !errors.Is(err, sqlsource.ErrMultipleStatements) {
			t.Errorf("%q: want a refusal, got %v", bad, err)
		}
	}
	for _, good := range []string{"SELECT 'a;b' -- x;", "SELECT \"x;\" FROM `a;b` /* ; */", "SELECT 1 #;"} {
		if _, _, err := sqlsource.Prepare(good, sqlsource.MySQL, req, q); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestDriverConfig(t *testing.T) {
	cfg := sourcetest.Config("mysql", "", map[string]any{"host": "db.example", "port": 3307.0, "database": "app", "user": "reader", "tls": "skip-verify"}, map[string]string{"password": "pw-secret"})
	dc, err := driverConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if dc.MultiStatements || dc.AllowAllFiles || dc.DialFunc == nil || dc.Addr != "db.example:3307" || dc.DBName != "app" || dc.TLSConfig != "skip-verify" || !dc.ParseTime {
		t.Fatalf("config %+v", dc)
	}
	for _, settings := range []map[string]any{{}, {"host": "db", "tls": "maybe"}, {"host": "/tmp/sock"}} {
		if _, err := New(sourcetest.Config("mysql", "", settings, nil)); err == nil {
			t.Errorf("%v: want an error", settings)
		}
	}
	k, ok := sources.Lookup("mysql")
	if !ok || k.Name != "MySQL / MariaDB" || k.URLRequired || len(k.SecretFields) != 1 || k.SecretFields[0] != "password" {
		t.Fatalf("kind %+v", k)
	}
}

func TestRefusesPrivate(t *testing.T) {
	cfg := sourcetest.Config("mysql", "", map[string]any{"host": "127.0.0.1", "port": 1.0, "user": "root"}, map[string]string{"password": "pw-secret"})
	cfg.AllowPrivate = false
	src, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.(*Source).Close()
	err = src.Health(context.Background())
	if err == nil || !strings.Contains(err.Error(), "private network") || strings.Contains(err.Error(), "pw-secret") {
		t.Fatalf("want a private network refusal, got %v", err)
	}
}

func TestFieldTypeAndGrants(t *testing.T) {
	for name, want := range map[string]model.FieldType{"DATETIME": model.FieldTime, "UNSIGNED BIGINT": model.FieldNumber, "DECIMAL": model.FieldNumber, "VARCHAR": model.FieldString, "JSON": model.FieldOther} {
		if got := FieldType(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	readOnly := []string{
		"GRANT USAGE ON *.* TO `reader`@`%`",
		"GRANT SELECT, SHOW VIEW ON `app`.* TO `reader`@`%`",
		"GRANT SELECT ON `app`.`insert_log` TO `reader`@`%`",
		"GRANT `role_ro`@`%` TO `reader`@`%`",
	}
	if GrantsWrite(readOnly) {
		t.Fatal("read-only grants reported as writable")
	}
	for _, g := range []string{
		"GRANT ALL PRIVILEGES ON *.* TO `root`@`localhost` WITH GRANT OPTION",
		"GRANT SELECT, INSERT ON `app`.* TO `w`@`%`",
		"GRANT SELECT, UPDATE (`name`) ON `app`.`t` TO `w`@`%`",
		"GRANT CREATE VIEW ON `app`.* TO `w`@`%`",
		"GRANT DROP ON `app`.* TO `w`@`%`",
	} {
		if !GrantsWrite(append(readOnly, g)) {
			t.Errorf("%s: not reported as writable", g)
		}
	}
}
