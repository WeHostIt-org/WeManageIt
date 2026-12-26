package connresources

import (
	"strings"
	"testing"

	"wemanageit/internal/modules/actions"
)

func TestDSN(t *testing.T) {
	v := map[string]any{"host": "db.internal", "port": 6432.0, "user": "app", "password": "p@ss/word", "dbname": "orders", "sslmode": "require"}
	dsn, err := DSN("postgresql", v)
	if err != nil || dsn != "postgres://app:p%40ss%2Fword@db.internal:6432/orders?sslmode=require" {
		t.Fatalf("postgresql %q %v", dsn, err)
	}
	dsn, _ = DSN("mysql", map[string]any{"host": "m", "user": "u", "password": "pw", "database": "d", "tls": true})
	if !strings.HasPrefix(dsn, "u:pw@tcp(m:3306)/d?") || !strings.Contains(dsn, "tls=true") {
		t.Fatalf("mysql %q", dsn)
	}
	dsn, _ = DSN("mssql", map[string]any{"host": "s", "user": "sa", "password": "pw", "database": "d"})
	if dsn != "sqlserver://sa:pw@s:1433?database=d" {
		t.Fatalf("mssql %q", dsn)
	}
	if _, err = DSN("s3", nil); err == nil {
		t.Fatal("s3 is not a database")
	}
}

func TestBuiltinTypes(t *testing.T) {
	seen := map[string]bool{}
	for _, b := range Builtins {
		if seen[b.Name] || !typeName.MatchString(b.Name) {
			t.Fatalf("type name %q", b.Name)
		}
		seen[b.Name] = true
		if err := b.Schema.Validate(); err != nil {
			t.Fatalf("%s: %v", b.Name, err)
		}
		for _, n := range b.Schema.Required {
			if _, ok := b.Schema.Properties[n]; !ok {
				t.Fatalf("%s requires unknown %s", b.Name, n)
			}
		}
	}
	if got := SecretFields(Builtins[0].Schema); len(got) != 1 || got[0] != "password" {
		t.Fatalf("postgresql secrets %v", got)
	}
	if p := placeholder(&actions.Schema{Enum: []any{"a", "b"}}); p != "a" {
		t.Fatalf("placeholder %v", p)
	}
}

func TestReferences(t *testing.T) {
	cases := map[string]bool{"$var:DB_PASSWORD": true, "$var:bad name": false, "$res:warehouse": true, "$res:../x": false}
	for ref, ok := range cases {
		err := checkReference(ref, func(string) bool { return true }, func(string, string) bool { return true })
		if (err == nil) != ok {
			t.Fatalf("%s: %v", ref, err)
		}
	}
	if checkReference("$var:DB_PASSWORD", func(n string) bool { return n == "REGION" }, func(string, string) bool { return true }) == nil {
		t.Fatal("values outside the workspace's list are refused")
	}
	if !isReference("$res:x") || isReference("plain") {
		t.Fatal("isReference")
	}
	if got := scrub("password p4ssw0rd rejected for app", map[string]any{"password": "p4ssw0rd", "user": "app"}); got != "password [REDACTED] rejected for app" {
		t.Fatalf("scrub %q", got)
	}
}

// Audit 2026-11 C-2: an empty host or a socket path would make the driver
// use a local Unix socket, Core's own database.
func TestDSNRefusesLocalSockets(t *testing.T) {
	for _, kind := range []string{"postgresql", "mysql", "mssql"} {
		for _, host := range []string{"", "/var/run/postgresql", "/tmp", "db?host=/var/run/postgresql", "a b", `\pipe`} {
			if dsn, err := DSN(kind, map[string]any{"host": host, "user": "wmi", "dbname": "wemanageit", "database": "wemanageit"}); err == nil {
				t.Errorf("%s accepted host %q: %s", kind, host, dsn)
			}
		}
		if _, err := DSN(kind, map[string]any{"host": "db.example.org", "user": "u"}); err != nil {
			t.Errorf("%s refused a host name: %v", kind, err)
		}
		if _, err := DSN(kind, map[string]any{"host": "2001:db8::5", "user": "u"}); err != nil {
			t.Errorf("%s refused an IPv6 address: %v", kind, err)
		}
	}
}
