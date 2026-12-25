package secrets

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMySQLHashes checks both hashes against published ones.
func TestMySQLHashes(t *testing.T) {
	if got := sha256Crypt([]byte("Hello world!"), []byte("saltstring"), 5000); got != "5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5" {
		t.Fatalf("SHA-256 crypt: %s", got)
	}
	if got := mysqlNative("password"); got != "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19" {
		t.Fatalf("mysql_native_password: %s", got)
	}
	hash, err := mysqlCaching("Correct7Horse9Battery")
	if err != nil || len(hash) != 70 || strings.ContainsAny(hash, `'"\`) {
		t.Fatalf("%d characters, %v", len(hash), err)
	}
	if !mysqlMatches(hash, "Correct7Horse9Battery") || mysqlMatches(hash, "another") || mysqlMatches(hash[:60], "Correct7Horse9Battery") {
		t.Fatal("a stored hash is not compared")
	}
}

// serveTLS runs f for each connection, after TLS when wrap is set.
func serveTLS(t *testing.T, f func(conn net.Conn, config *tls.Config)) (address string, roots *x509.CertPool) {
	certificate, roots := localhost(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				f(conn, &tls.Config{Certificates: []tls.Certificate{certificate}})
			}()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return "localhost:" + port, roots
}

// fakeSQL is a MySQL server with one account.
type fakeSQL struct {
	sync.Mutex
	plugin, hash string
	saw          []string
	refuse       bool
}

var alterUser = regexp.MustCompile(`^ALTER USER 'app'@'10\.0\.0\.%' IDENTIFIED WITH ([a-z0-9_]+) AS '([^']+)'$`)

func (f *fakeSQL) serve(conn net.Conn, config *tls.Config) {
	seq := byte(0)
	send := func(b []byte) {
		n := len(b)
		_, _ = conn.Write(append([]byte{byte(n), byte(n >> 8), byte(n >> 16), seq}, b...))
		seq++
	}
	receive := func() ([]byte, bool) {
		head := make([]byte, 4)
		if _, err := io.ReadFull(conn, head); err != nil {
			return nil, false
		}
		b := make([]byte, int(head[0])|int(head[1])<<8|int(head[2])<<16)
		_, err := io.ReadFull(conn, b)
		seq = head[3] + 1
		return b, err == nil
	}
	ok := []byte{0, 0, 0, 2, 0, 0, 0}
	text := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	hello := slices.Concat([]byte{10}, []byte("8.4.0\x00"), []byte{1, 0, 0, 0}, []byte("12345678\x00"), []byte{0x08, 0xaa, 45, 2, 0, 0x08, 0, 21}, make([]byte, 10), []byte("123456789012\x00"), []byte(nativePlugin+"\x00"))
	send(hello)
	if b, good := receive(); !good || len(b) != 32 {
		return // No TLS asked for.
	}
	conn = tls.Server(conn, config)
	if _, good := receive(); !good {
		return
	}
	send(ok)
	for {
		b, good := receive()
		if !good || len(b) == 0 || b[0] != 3 {
			return
		}
		q := string(b[1:])
		f.Lock()
		f.saw = append(f.saw, q)
		switch m := alterUser.FindStringSubmatch(q); {
		case m != nil && f.refuse:
			send(append([]byte{0xff, 0x15, 0x04, '#'}, "28000denied "+m[2]...))
		case m != nil:
			f.plugin, f.hash = m[1], m[2]
			send(ok)
		case strings.HasPrefix(q, "SELECT plugin, HEX(authentication_string) FROM mysql.user WHERE User='app' AND Host='10.0.0.%'"):
			eof := []byte{0xfe, 0, 0, 2, 0}
			send([]byte{2})
			for range 2 {
				send(slices.Concat(text("def"), text(""), text(""), text(""), text("c"), text(""), []byte{0x0c, 45, 0, 0, 4, 0, 0, 0xfd, 0, 0, 0, 0, 0}))
			}
			send(eof)
			send(slices.Concat(text(f.plugin), text(strings.ToUpper(hex.EncodeToString([]byte(f.hash))))))
			send(eof)
		default:
			send(ok)
		}
		f.Unlock()
	}
}

// goes runs the calls of a rotation in order.
func goes(t *testing.T, x Target, steps ...func(context.Context, Target) error) {
	t.Helper()
	for i, f := range steps {
		if err := f(context.Background(), x); err != nil {
			t.Fatalf("step %d: %v", i+1, err)
		}
	}
}

func TestMySQLRotation(t *testing.T) {
	const old = "mysql://app:first-Password-1@db.example.com/shop"
	server := &fakeSQL{}
	address, roots := serveTLS(t, server.serve)
	how := mysqlPassword{roots: roots}
	dsn := "admin:admin-password@tcp(" + address + ")/mysql?tls=true"
	x := Target{Config: map[string]string{"connection": "main", "user": "app", "from": "10.0.0.%"}, Old: old, Connect: func(_ context.Context, credential, dialect string) (string, error) {
		if credential != "main" || dialect != "mysql" {
			return "", errors.New("unknown")
		}
		return dsn, nil
	}}
	if err := checkConfig(how, x.Config); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"a'b", `a\`, "a b"} {
		if checkConfig(how, map[string]string{"connection": "main", "user": bad}) == nil {
			t.Errorf("the account %q was taken", bad)
		}
	}
	x.New, _ = how.Generate(x.Config, old)
	caching, _ := mysqlCaching("first-Password-1")
	for plugin, hash := range map[string]string{nativePlugin: mysqlNative("first-Password-1"), cachingPlugin: caching} {
		server.plugin, server.hash = plugin, hash
		if how.Verify(context.Background(), x) == nil {
			t.Fatalf("%s: the new password works already", plugin)
		}
		goes(t, x, how.Current, how.Apply, how.Verify)
		if server.plugin != plugin || how.Current(context.Background(), x) == nil {
			t.Fatalf("%s: the old password still works, or the sign-in changed", plugin)
		}
		goes(t, x, how.Revert, how.Current)
	}
	server.Lock()
	heard := strings.Join(server.saw, "\n")
	server.refuse = true
	server.Unlock()
	for _, v := range []string{"first-Password-1", passwordOf(x.New), "admin-password"} {
		if strings.Contains(heard, v) {
			t.Fatal("the server was sent a password")
		}
	}
	if err := how.Apply(context.Background(), x); err == nil || strings.Contains(err.Error(), "*") || strings.Contains(err.Error(), "$A$") {
		t.Fatalf("a refusal: %v", err)
	}
	server.plugin = "auth_socket"
	if err := how.Current(context.Background(), x); err == nil || !strings.Contains(err.Error(), "method") {
		t.Fatalf("another way to sign in: %v", err)
	}
	dsn = "app:x@tcp(" + address + ")/mysql?tls=true"
	if err := how.Current(context.Background(), x); err == nil || !strings.Contains(err.Error(), "another") {
		t.Fatalf("the account changes itself: %v", err)
	}
	for _, mode := range []string{"", "?tls=skip-verify", "?tls=preferred"} {
		dsn = "admin:admin-password@tcp(" + address + ")/mysql" + mode
		if err := how.Current(context.Background(), x); err == nil || !strings.Contains(err.Error(), "TLS") {
			t.Errorf("%q: %v", mode, err)
		}
	}
	dsn = "admin:admin-password@tcp(" + address + ")/mysql?tls=true"
	if err := (mysqlPassword{}).Current(context.Background(), x); err == nil {
		t.Error("a certificate nobody trusts was taken")
	}
}

// fakeRedis is a server with one user that has passwords.
type fakeRedis struct {
	sync.Mutex
	passwords          []string
	flags              string
	aclFile, rewritten bool
	saved              int
	saw                string
}

func (f *fakeRedis) serve(conn net.Conn, config *tls.Config) {
	secure := tls.Server(conn, config)
	r := bufio.NewReader(secure)
	bulk := func(s string) string { return "$" + strconv.Itoa(len(s)) + "\r\n" + s + "\r\n" }
	list := func(items ...string) string { return "*" + strconv.Itoa(len(items)) + "\r\n" + strings.Join(items, "") }
	for {
		c := &respConn{Conn: secure, r: r, left: maxAnswer}
		v, err := c.read(0)
		if err != nil {
			return
		}
		args := []string{}
		for _, x := range v.([]any) {
			args = append(args, x.(string))
		}
		f.Lock()
		f.saw += strings.Join(args, " ") + "\n"
		answer := "-ERR no such command " + strings.Join(args, " ") + "\r\n"
		switch strings.Join(args[:min(2, len(args))], " ") {
		case "AUTH admin":
			if args[2] == "admin-password" {
				answer = "+OK\r\n"
			}
		case "ACL GETUSER":
			answer = "*-1\r\n"
			if args[2] == "app" {
				hashes := []string{}
				for _, p := range f.passwords {
					hashes = append(hashes, bulk(p))
				}
				answer = list(bulk("flags"), list(bulk(f.flags)), bulk("passwords"), list(hashes...), bulk("commands"), bulk("+@all"))
			}
		case "ACL SETUSER":
			for _, rule := range args[3:] {
				i := slices.Index(f.passwords, rule[1:])
				if rule[0] == '#' && i < 0 {
					f.passwords = append(f.passwords, rule[1:])
				} else if rule[0] == '!' && i >= 0 {
					f.passwords = slices.Delete(f.passwords, i, i+1)
				}
			}
			answer = "+OK\r\n"
		case "ACL SAVE":
			if f.aclFile {
				f.saved++
				answer = "+OK\r\n"
			}
		case "CONFIG REWRITE":
			if f.rewritten {
				f.saved++
				answer = "+OK\r\n"
			}
		}
		f.Unlock()
		if _, err = io.WriteString(secure, answer); err != nil {
			return
		}
	}
}

func TestRedisRotation(t *testing.T) {
	const old = "rediss://app:first-Password-1@cache.example.com:6379"
	server := &fakeRedis{passwords: []string{redisHash("somebody-else"), redisHash(old)}, flags: "on"}
	address, roots := serveTLS(t, server.serve)
	how := redisPassword{roots: roots}
	dsn := "rediss://admin:admin-password@" + address
	x := Target{Config: map[string]string{"connection": "main", "user": "app"}, Old: old, Connect: func(_ context.Context, _, dialect string) (string, error) {
		if dialect != "redis" {
			return "", errors.New("unknown")
		}
		return dsn, nil
	}}
	x.New, _ = how.Generate(x.Config, old)
	has := func(value string) bool {
		server.Lock()
		defer server.Unlock()
		return slices.Contains(server.passwords, redisHash(value))
	}
	if err := how.Current(context.Background(), x); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("a server that forgets the change: %v", err)
	}
	server.aclFile = true
	goes(t, x, how.Current)
	if how.Verify(context.Background(), x) == nil {
		t.Fatal("the new password works already")
	}
	goes(t, x, how.Apply, how.Verify)
	if !has(old) || !has(x.New) {
		t.Fatal("not both passwords work")
	}
	goes(t, x, how.Revert)
	if !has(old) || has(x.New) {
		t.Fatal("a revert leaves the new password")
	}
	server.aclFile, server.rewritten = false, true
	goes(t, x, how.Apply, how.Revoke, how.Verify)
	if has(old) || !has("somebody-else") || server.saved < 5 {
		t.Fatalf("a revoke leaves the old password or removes another, saved %d times", server.saved)
	}
	server.Lock()
	heard := server.saw
	server.flags = "nopass"
	server.Unlock()
	if strings.Contains(heard, "first-Password-1") || strings.Contains(heard, passwordOf(x.New)) {
		t.Fatal("the server was sent a password")
	}
	if err := how.Current(context.Background(), x); err == nil || !strings.Contains(err.Error(), "any password") {
		t.Fatalf("a user without a password: %v", err)
	}
	for bad, words := range map[string]string{"redis://admin:admin-password@" + address: "TLS", "rediss://app:x@" + address: "another", "rediss://admin:wrong-password@" + address: "refused"} {
		dsn = bad
		if err := how.Current(context.Background(), x); err == nil || !strings.Contains(err.Error(), words) || strings.Contains(err.Error(), "wrong-password") {
			t.Errorf("%s: %v", words, err)
		}
	}
}

// TestRespLimits: a server cannot make Core read without end.
func TestRespLimits(t *testing.T) {
	read := func(s string) (any, error) {
		return (&respConn{r: bufio.NewReader(strings.NewReader(s)), left: maxAnswer}).read(0)
	}
	if v, err := read("*2\r\n$2\r\nab\r\n:1\r\n"); err != nil || fmt.Sprint(v) != "[ab 1]" {
		t.Fatal(v, err)
	}
	half := strings.Repeat("x", maxAnswer/2)
	bulk := fmt.Sprintf("$%d\r\n%s\r\n", len(half), half)
	for what, s := range map[string]string{
		"a long line": "+" + strings.Repeat("x", 1<<16) + "\r\n",
		"one value":   fmt.Sprintf("$%d\r\n", maxAnswer+1),
		"together":    "*2\r\n" + bulk + bulk,
		"many":        fmt.Sprintf("*%d\r\n", maxAnswer-20) + strings.Repeat(":1\r\n", maxAnswer/4+1),
	} {
		if _, err := read(s); err == nil {
			t.Error(what, "was read")
		}
	}
	list := "*4\r\n$5\r\nflags\r\n*1\r\n$2\r\non\r\n$9\r\npasswords\r\n" + fmt.Sprintf("*%d\r\n", maxPasswords+1) + strings.Repeat("$1\r\nh\r\n", maxPasswords+1)
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		_, _ = io.CopyN(io.Discard, b, int64(len("*3\r\n$3\r\nACL\r\n$7\r\nGETUSER\r\n$3\r\napp\r\n")))
		_, _ = io.WriteString(b, list)
	}()
	if _, err := (redisPassword{}).hashes(&respConn{Conn: a, r: bufio.NewReader(a)}, "app"); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Error(err)
	}
}
