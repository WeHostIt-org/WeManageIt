package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// fakeRedis accepts AUTH alice s3cret (or the password alone), SELECT
// below 16 and PING. With cfg it serves TLS.
func fakeRedis(t *testing.T, cfg *tls.Config, pong string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if cfg != nil {
		ln = tls.NewListener(ln, cfg)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakeRedis(conn, pong)
		}
	}()
	return ln.Addr().String()
}

func serveFakeRedis(conn net.Conn, pong string) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	authed := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
		args := make([]string, n)
		for i := range args {
			l, _ := r.ReadString('\n')
			size, _ := strconv.Atoi(strings.TrimSpace(l[1:]))
			buf := make([]byte, size+2)
			io.ReadFull(r, buf)
			args[i] = string(buf[:size])
		}
		var reply string
		switch strings.ToUpper(args[0]) {
		case "AUTH":
			if (len(args) == 3 && args[1] == "alice" && args[2] == "s3cret") || (len(args) == 2 && args[1] == "s3cret") {
				authed, reply = true, "+OK\r\n"
			} else {
				reply = "-WRONGPASS invalid username-password pair or user is disabled.\r\n"
			}
		case "SELECT":
			if db, _ := strconv.Atoi(args[1]); db < 16 {
				reply = "+OK\r\n"
			} else {
				reply = "-ERR DB index is out of range\r\n"
			}
		case "PING":
			if !authed {
				reply = "-NOAUTH Authentication required.\r\n"
			} else {
				reply = "+" + pong + "\r\n"
			}
		default:
			reply = "-ERR unknown command\r\n"
		}
		conn.Write([]byte(reply))
	}
}

func TestRedis(t *testing.T) {
	addr := fakeRedis(t, nil, "PONG")
	odd := fakeRedis(t, nil, "HELLO")
	cases := []struct {
		cs  string
		up  bool
		msg string
	}{
		{"redis://alice:s3cret@" + addr + "/2", true, "PONG"},
		{"redis://:s3cret@" + addr, true, "PONG"},
		{"redis://alice:s3cret@" + addr + "?db=3", true, "PONG"},
		{"redis://" + addr, false, "PING: NOAUTH Authentication required."},
		{"redis://alice:wrong-pass@" + addr, false, "AUTH: WRONGPASS"},
		{"redis://:s3cret@" + addr + "/20", false, "SELECT: ERR DB index is out of range"},
		{"redis://:s3cret@" + odd, false, `PING answered "HELLO" instead of PONG`},
	}
	for _, c := range cases {
		s := &Spec{Type: "redis", DatabaseConnectionString: c.cs, TimeoutMs: 3000}
		if err := Validate(s); err != nil {
			t.Fatalf("Validate(%s): %v", c.cs, err)
		}
		r := Run(context.Background(), s, nil)
		if r.Up != c.up || !strings.HasPrefix(r.Message, c.msg) {
			t.Errorf("%s: got up=%v %q, want up=%v %q", c.cs, r.Up, r.Message, c.up, c.msg)
		}
		if strings.Contains(r.Message, "wrong-pass") || strings.Contains(r.Message, "s3cret") {
			t.Errorf("%s: message %q leaks the password", c.cs, r.Message)
		}
	}
}

func TestRedisTLS(t *testing.T) {
	h := httptest.NewUnstartedServer(nil)
	h.StartTLS()
	cfg := h.TLS.Clone()
	cfg.NextProtos = nil
	h.Close()
	addr := fakeRedis(t, cfg, "PONG")
	s := &Spec{Type: "redis", DatabaseConnectionString: "rediss://:s3cret@" + addr, IgnoreTLS: true, TimeoutMs: 3000}
	r := Run(context.Background(), s, nil)
	if !r.Up || r.Cert == nil {
		t.Fatalf("got up=%v %q cert=%v, want PONG with a certificate", r.Up, r.Message, r.Cert)
	}
	s.IgnoreTLS = false
	if r := Run(context.Background(), s, nil); r.Up || !strings.HasPrefix(r.Message, "TLS handshake") {
		t.Fatalf("verified: got up=%v %q, want a TLS failure", r.Up, r.Message)
	}
}

// TestRedisReplyLimits stops reading a server that streams without end.
func TestRedisReplyLimits(t *testing.T) {
	bulk := "$1000000\r\n" + strings.Repeat("x", 1000000) + "\r\n"
	cases := []struct {
		name, reply string
		ok          bool
	}{
		{"long line", "+" + strings.Repeat("x", redisLineMax) + "\r\n", false},
		{"endless line", "+" + strings.Repeat("x", 10<<20), false},
		{"line under the limit", "+" + strings.Repeat("x", redisLineMax-10) + "\r\n", true},
		{"too much in total", "*5\r\n" + strings.Repeat(bulk, 5), false},
		{"array under the limit", "*3\r\n" + strings.Repeat(bulk, 3), true},
	}
	for _, c := range cases {
		rc := &respConn{w: io.Discard, r: bufio.NewReader(strings.NewReader(c.reply))}
		_, err := rc.do("PING")
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok=%v", c.name, err, c.ok)
		}
		if !c.ok && err != errRedisTooLong {
			t.Errorf("%s: err %v, want %v", c.name, err, errRedisTooLong)
		}
	}
}

func TestRedisValidate(t *testing.T) {
	for cs, want := range map[string]string{
		"":                       "connection string is required",
		"http://host":            "redis:// or rediss://",
		"redis://host/x":         `database "x" is not a number`,
		"rediss://u:p@host:6380": "",
	} {
		err := Validate(&Spec{Type: "redis", DatabaseConnectionString: cs})
		if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("Validate(%q) = %v, want %q", cs, err, want)
		}
	}
}
