//go:build !probe_lean

package probe

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
)

// fakePostgres speaks enough of the v3 protocol for a simple-protocol
// query: cleartext password "pg-pass", SELECT 1 and a three-row query.
func fakePostgres(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakePostgres(conn)
		}
	}()
	return ln.Addr().String()
}

func pgMsg(typ byte, body []byte) []byte {
	out := append([]byte{typ}, binary.BigEndian.AppendUint32(nil, uint32(len(body)+4))...)
	return append(out, body...)
}

func pgError(code, msg string) []byte {
	body := []byte("SFATAL\x00C" + code + "\x00M" + msg + "\x00\x00")
	return pgMsg('E', body)
}

func serveFakePostgres(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	for {
		var n uint32
		if binary.Read(r, binary.BigEndian, &n) != nil || n < 8 {
			return
		}
		body := make([]byte, n-4)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		if code := binary.BigEndian.Uint32(body); code == 80877103 || code == 80877104 {
			conn.Write([]byte("N")) // no SSL or GSS encryption
			continue
		}
		break
	}
	conn.Write(pgMsg('R', binary.BigEndian.AppendUint32(nil, 3))) // cleartext password
	for {
		typ, err := r.ReadByte()
		if err != nil {
			return
		}
		var n uint32
		binary.Read(r, binary.BigEndian, &n)
		body := make([]byte, n-4)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		switch typ {
		case 'p':
			if strings.TrimRight(string(body), "\x00") != "pg-pass" {
				conn.Write(pgError("28P01", "password authentication failed for user \"app\""))
				return
			}
			out := pgMsg('R', binary.BigEndian.AppendUint32(nil, 0))
			out = append(out, pgMsg('S', []byte("standard_conforming_strings\x00on\x00"))...)
			out = append(out, pgMsg('S', []byte("server_version\x0016.4\x00"))...)
			out = append(out, pgMsg('S', []byte("client_encoding\x00UTF8\x00"))...)
			out = append(out, pgMsg('K', binary.BigEndian.AppendUint64(nil, 42))...)
			out = append(out, pgMsg('Z', []byte("I"))...)
			conn.Write(out)
		case 'Q':
			q := strings.TrimRight(string(body), "\x00")
			rows := map[string]int{"SELECT 1": 1, "SELECT n FROM generate_series(1, 3) n": 3}[q]
			if rows == 0 {
				conn.Write(append(pgError("42601", "syntax error at or near \"nope\""), pgMsg('Z', []byte("I"))...))
				continue
			}
			desc := binary.BigEndian.AppendUint16(nil, 1)
			desc = append(desc, "n\x00"...)
			desc = binary.BigEndian.AppendUint32(desc, 0)
			desc = binary.BigEndian.AppendUint16(desc, 0)
			desc = binary.BigEndian.AppendUint32(desc, 23) // int4
			desc = binary.BigEndian.AppendUint16(desc, 4)
			desc = binary.BigEndian.AppendUint32(desc, 0xffffffff)
			desc = binary.BigEndian.AppendUint16(desc, 0)
			out := pgMsg('T', desc)
			for i := range rows {
				row := binary.BigEndian.AppendUint16(nil, 1)
				row = binary.BigEndian.AppendUint32(row, 1)
				row = append(row, byte('1'+i))
				out = append(out, pgMsg('D', row)...)
			}
			out = append(out, pgMsg('C', []byte("SELECT "+string(rune('0'+rows))+"\x00"))...)
			out = append(out, pgMsg('Z', []byte("I"))...)
			conn.Write(out)
		case 'X':
			return
		}
	}
}

func TestPostgres(t *testing.T) {
	addr := fakePostgres(t)
	host, port, _ := net.SplitHostPort(addr)
	url := "postgres://app:pg-pass@" + addr + "/app?sslmode=disable&default_query_exec_mode=simple_protocol"
	cases := []struct {
		name, cs, query string
		up              bool
		msg             string
	}{
		{"default query", url, "", true, "query returned 1 row(s)"},
		{"rows", url, "SELECT n FROM generate_series(1, 3) n", true, "query returned 3 row(s)"},
		{"keyword form", "host=" + host + " port=" + port + " user=app password=pg-pass dbname=app sslmode=disable default_query_exec_mode=simple_protocol", "", true, "query returned 1 row(s)"},
		{"bad query", url, "nope", false, "syntax error"},
		{"wrong password", strings.Replace(url, "pg-pass", "Wr0ngPass", 1), "", false, "password authentication failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Spec{Type: "postgres", DatabaseConnectionString: c.cs, DatabaseQuery: c.query, TimeoutMs: 3000}
			if err := Validate(s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), s, nil)
			if r.Up != c.up || !strings.Contains(r.Message, c.msg) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, c.up, c.msg)
			}
			if strings.Contains(r.Message, "Wr0ngPass") || strings.Contains(r.Message, "pg-pass") {
				t.Fatalf("message %q leaks the password", r.Message)
			}
		})
	}
}

// TestDatabaseRefused checks every SQL type fails cleanly, through
// Env.Dial, without echoing the password.
func TestDatabaseRefused(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	host, port, _ := net.SplitHostPort(addr)
	var dialed atomic.Int32
	env := &Env{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		dialed.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	for typ, cs := range map[string]string{
		"postgres":  "postgres://app:S3cretPass@" + addr + "/app?sslmode=disable",
		"mysql":     "mysql://app:S3cretPass@" + addr + "/app",
		"sqlserver": "Server=" + host + "," + port + ";Database=app;User Id=sa;Password=S3cretPass;Encrypt=false",
		"oracledb":  "oracle://app:S3cretPass@" + addr + "/FREEPDB1",
	} {
		dialed.Store(0)
		s := &Spec{Type: typ, DatabaseConnectionString: cs, TimeoutMs: 2000}
		if err := Validate(s); err != nil {
			t.Fatalf("%s: Validate: %v", typ, err)
		}
		r := Run(context.Background(), s, env)
		if r.Up || r.Message == "" || strings.Contains(r.Message, "S3cretPass") {
			t.Errorf("%s: got up=%v %q, want a failure without the password", typ, r.Up, r.Message)
		}
		if dialed.Load() == 0 {
			t.Errorf("%s: Env.Dial was not used", typ)
		}
	}
}

func TestMySQLConfig(t *testing.T) {
	for cs, want := range map[string]string{
		"mysql://app:p%40ss@db.example:3307/shop?tls=skip-verify": "app:p@ss@tcp(db.example:3307)/shop?tls=skip-verify",
		"mysql://app:pw@db.example/shop":                          "app:pw@tcp(db.example:3306)/shop",
		"app:pw@tcp(db:3306)/shop":                                "app:pw@tcp(db:3306)/shop",
	} {
		cfg, err := mysqlConfig(cs)
		if err != nil {
			t.Fatalf("mysqlConfig(%q): %v", cs, err)
		}
		if got := cfg.FormatDSN(); !strings.HasPrefix(got, want) {
			t.Errorf("mysqlConfig(%q) = %s, want %s", cs, got, want)
		}
	}
}

func TestOracleURL(t *testing.T) {
	cases := []struct {
		cs   string
		auth *Auth
		want string
	}{
		{"oracle://u:p@db:1521/XE", nil, "oracle://u:p@db:1521/XE"},
		{"scott/tiger@db:1522/ORCL", nil, "oracle://scott:tiger@db:1522/ORCL"},
		{"db/FREEPDB1", &Auth{Username: "sys", Password: "pw"}, "oracle://sys:pw@db:1521/FREEPDB1"},
		{"//db:1521/FREEPDB1", &Auth{Username: "sys", Password: "pw"}, "oracle://sys:pw@db:1521/FREEPDB1"},
	}
	for _, c := range cases {
		got, err := oracleURL(&Spec{DatabaseConnectionString: c.cs, Auth: c.auth})
		if err != nil || got != c.want {
			t.Errorf("oracleURL(%q) = %q, %v; want %q", c.cs, got, err, c.want)
		}
	}
}

func TestConnSecrets(t *testing.T) {
	for cs, secret := range map[string]string{
		"postgres://u:pa%24%24word@h/db":             "pa$$word",
		"host=h user=u password=hunter22 dbname=d":   "hunter22",
		"Server=h;User Id=sa;Password=Ado-pw1;":      "Ado-pw1",
		"u:dsn-secret@tcp(h:3306)/db":                "dsn-secret",
		"scott/tiger99@db:1521/ORCL":                 "tiger99",
		"sqlserver://sa:url-pw@h:1433?database=d":    "url-pw",
		"mongodb://admin:Mongo-pw@h1:1,h2:2/?ssl=no": "Mongo-pw",
	} {
		msg := redactSecrets("failed: "+secret+" in "+cs, connSecrets(cs)...)
		if strings.Contains(msg, secret) {
			t.Errorf("%q: redacted message %q still has the password", cs, msg)
		}
	}
	// Oracle's password may be kept apart in Auth.
	ora := &Spec{Type: "oracledb", DatabaseConnectionString: "db:1521/XE", Auth: &Auth{Username: "sys", Password: "ora pw/1"}}
	for _, shown := range []string{"ora pw/1", "ora+pw%2F1", "ora%20pw%2F1"} {
		r := dbFail(ora, errors.New("ORA-01017 for "+shown))
		if strings.Contains(r.Message, shown) {
			t.Errorf("oracle: message %q still has the password %q", r.Message, shown)
		}
	}
	if err := Validate(&Spec{Type: "mysql"}); err == nil || err.Error() != "connection string is required" {
		t.Errorf("Validate without a connection string = %v", err)
	}
}
