package flows

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/credentials"
)

func TestOracleSQL(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT 1 FROM dual;":                               "SELECT 1 FROM dual",
		"  UPDATE t SET a = :1 ;  ":                         "UPDATE t SET a = :1",
		"BEGIN do_it(:1); END;":                             "BEGIN do_it(:1); END;",
		"-- note\ndeclare x number; begin null; end;":       "-- note\ndeclare x number; begin null; end;",
		"CREATE OR REPLACE PROCEDURE p AS BEGIN NULL; END;": "CREATE OR REPLACE PROCEDURE p AS BEGIN NULL; END;",
	} {
		if got := oracleSQL(in); got != want {
			t.Errorf("oracleSQL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOracleURL(t *testing.T) {
	p := &protoRes{Resource: credentials.Resource{Name: "erp", Values: map[string]any{"host": "db.example.com", "service": "ORCLPDB1", "user": "app", "password": "p@ss/w:rd", "tls": true}}}
	u, err := oracleURL(p)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := parsed.User.Password()
	if parsed.Host != "db.example.com:1521" || parsed.Path != "/ORCLPDB1" || pw != "p@ss/w:rd" || parsed.Query().Get("SSL") != "true" || parsed.Query().Get("SSL VERIFY") != "true" {
		t.Fatalf("url: %s", u)
	}
	p.Values["service"] = ""
	if _, err := oracleURL(p); err == nil || !strings.Contains(err.Error(), "names no service") {
		t.Fatalf("no service: %v", err)
	}
}

func TestOracleNodeErrors(t *testing.T) {
	for params, want := range map[string]string{
		`{}`: "write the query",
		`{"query":"SELECT {{ $json.x }} FROM dual"}`: "not an expression",
		`{"query":"SELECT 1 FROM dual","timeout":0}`: "a timeout is 1",
	} {
		if p := checkProblemsJSON(t, "core.oracle", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
	// Nothing listens on the port: the error names the resource, never
	// the password.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	f := protoResources("oracledb", map[string]any{"host": "127.0.0.1", "port": float64(port), "service": "FREEPDB1", "user": "app", "password": "oracle-secret-pw"})
	_, _, err := runIntegration(t, f, "core.oracle", map[string]any{"query": "SELECT 1 FROM dual", "timeout": 5.0}, "")
	if err == nil || !strings.Contains(err.Error(), "oracledb-test") || strings.Contains(err.Error(), "oracle-secret-pw") {
		t.Fatalf("a refused connection: %v", err)
	}
	// A private address needs an administrator's resource.
	r := f.res["res"]
	r.AdminSaved = false
	f.res["res"] = r
	if _, _, err := runIntegration(t, f, "core.oracle", map[string]any{"query": "SELECT 1 FROM dual", "timeout": 5.0}, ""); err == nil || !strings.Contains(err.Error(), "private network address blocked") {
		t.Fatalf("a private address: %v", err)
	}
	// Another kind of resource is refused.
	f = protoResources("mongodb", map[string]any{})
	if _, _, err := runIntegration(t, f, "core.oracle", map[string]any{"query": "SELECT 1 FROM dual"}, ""); err == nil || !strings.Contains(err.Error(), "this node takes") {
		t.Fatalf("a mongodb resource: %v", err)
	}
}

// TestOracleLive runs the node against a real database when
// WMI_TEST_ORACLE_URL (oracle://user:password@host:port/service) is set.
func TestOracleLive(t *testing.T) {
	raw := os.Getenv("WMI_TEST_ORACLE_URL")
	if raw == "" {
		t.Skip("no Oracle Database: set WMI_TEST_ORACLE_URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	f := protoResources("oracledb", map[string]any{"host": u.Hostname(), "port": float64(port), "service": strings.TrimPrefix(u.Path, "/"), "user": u.User.Username(), "password": pw})
	run := func(params map[string]any, in ...Item) []Item {
		t.Helper()
		out, _, err := runIntegration(t, f, "core.oracle", params, "", in...)
		if err != nil {
			t.Fatalf("%v: %v", params["query"], err)
		}
		return out[0]
	}
	table := fmt.Sprintf("WMI_FLOWS_%d", time.Now().UnixNano()%1e9)
	run(map[string]any{"query": "CREATE TABLE " + table + " (id NUMBER PRIMARY KEY, name VARCHAR2(100), at TIMESTAMP)"})
	defer runIntegration(t, f, "core.oracle", map[string]any{"query": "DROP TABLE " + table}, "")
	out := run(map[string]any{"query": "INSERT INTO " + table + " (id, name, at) VALUES (:1, :2, SYSTIMESTAMP);", "queryMode": "perItem",
		"queryParameters": []any{map[string]any{"value": "{{ $json.id }}"}, map[string]any{"value": "{{ $json.name }}"}}},
		Item{JSON: map[string]any{"id": 1.0, "name": "web1"}}, Item{JSON: map[string]any{"id": 2.0, "name": "web2"}})
	if len(out) != 2 || out[0].JSON["affectedRows"] != int64(1) {
		t.Fatalf("insert: %v", out)
	}
	out = run(map[string]any{"query": "SELECT id, name, at FROM " + table + " WHERE id >= :1 ORDER BY id", "queryParameters": []any{map[string]any{"value": 1.0}}})
	if len(out) != 2 || out[1].JSON["NAME"] != "web2" {
		t.Fatalf("select: %v", out)
	}
	run(map[string]any{"query": "BEGIN UPDATE " + table + " SET name = 'x' WHERE id = :1; END;", "queryParameters": []any{map[string]any{"value": 1.0}}})
}
