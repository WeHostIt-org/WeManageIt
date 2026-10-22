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
		err := checkReference(ref, func(string) bool { return true }, func(string) bool { return true })
		if (err == nil) != ok {
			t.Fatalf("%s: %v", ref, err)
		}
	}
	if checkReference("$var:DB_PASSWORD", func(n string) bool { return n == "REGION" }, func(string) bool { return true }) == nil {
		t.Fatal("values outside the workspace's list are refused")
	}
	if !isReference("$res:x") || isReference("plain") {
		t.Fatal("isReference")
	}
	if got := scrub("password p4ssw0rd rejected for app", map[string]any{"password": "p4ssw0rd", "user": "app"}); got != "password [REDACTED] rejected for app" {
		t.Fatalf("scrub %q", got)
	}
}
