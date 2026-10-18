package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func init() {
	Register("redis", checkRedis)
	RegisterValidator("redis", func(s *Spec) error {
		if err := need("connection string", s.DatabaseConnectionString); err != nil {
			return err
		}
		_, err := parseRedisURL(s.DatabaseConnectionString)
		return err
	})
}

type redisTarget struct {
	addr, host string
	tls        bool
	user, pass string
	db         int
}

// parseRedisURL reads redis://[user[:password]@]host[:port][/db] (rediss://
// for TLS); a password alone is given as redis://:password@host.
func parseRedisURL(cs string) (*redisTarget, error) {
	u, err := url.Parse(strings.TrimSpace(cs))
	if err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") || u.Hostname() == "" {
		return nil, errors.New("connection string must be a redis:// or rediss:// URL with a host")
	}
	t := &redisTarget{host: u.Hostname(), tls: u.Scheme == "rediss"}
	port := u.Port()
	if port == "" {
		port = "6379"
	}
	t.addr = net.JoinHostPort(t.host, port)
	if u.User != nil {
		t.user = u.User.Username()
		t.pass, _ = u.User.Password()
	}
	db := strings.Trim(u.Path, "/")
	if db == "" {
		db = u.Query().Get("db")
	}
	if db != "" {
		n, err := strconv.Atoi(db)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("database %q is not a number", db)
		}
		t.db = n
	}
	return t, nil
}

func checkRedis(ctx context.Context, s *Spec, env *Env) Result {
	t, err := parseRedisURL(s.DatabaseConnectionString)
	if err != nil {
		return fail("%v", err)
	}
	conn, err := env.dial(ctx, s.network("tcp"), t.addr)
	if err != nil {
		return fail("%s", redisErr(s, err))
	}
	defer conn.Close()
	if d, has := ctx.Deadline(); has {
		conn.SetDeadline(d)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var r Result
	if t.tls {
		cfg, err := s.tlsConfig(env, t.host)
		if err != nil {
			return fail("%v", err)
		}
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return fail("TLS handshake: %s", redisErr(s, err))
		}
		cs := tc.ConnectionState()
		r.Cert = certOf(&cs, cfg, t.host)
		conn = tc
	}
	rc := &respConn{w: conn, r: bufio.NewReader(conn)}
	if t.pass != "" {
		args := []string{"AUTH", t.pass}
		if t.user != "" {
			args = []string{"AUTH", t.user, t.pass}
		}
		if _, err := rc.do(args...); err != nil {
			r.Message = "AUTH: " + redisErr(s, err)
			return r
		}
	}
	if t.db != 0 {
		if _, err := rc.do("SELECT", strconv.Itoa(t.db)); err != nil {
			r.Message = "SELECT: " + redisErr(s, err)
			return r
		}
	}
	reply, err := rc.do("PING")
	if err != nil {
		r.Message = "PING: " + redisErr(s, err)
		return r
	}
	if reply != "PONG" {
		r.Message = fmt.Sprintf("PING answered %q instead of PONG", reply)
		return r
	}
	r.Up, r.Message = true, "PONG"
	return r
}

func redisErr(s *Spec, err error) string {
	return redactSecrets(err.Error(), connSecrets(s.DatabaseConnectionString)...)
}

// respConn speaks enough RESP2 for a health check.
type respConn struct {
	w io.Writer
	r *bufio.Reader
	// left is what the current reply may still read.
	left int
}

// Limits on what a server may send, so one streaming bytes without
// newlines cannot grow memory.
const (
	redisLineMax  = 64 << 10
	redisReplyMax = 4 << 20
)

var errRedisTooLong = errors.New("reply too long")

// redisError is an error reply (-ERR …).
type redisError string

func (e redisError) Error() string { return string(e) }

// do sends a command and reads one reply, flattened to text.
func (c *respConn) do(args ...string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := io.WriteString(c.w, b.String()); err != nil {
		return "", err
	}
	c.left = redisReplyMax
	return c.read(0)
}

// line reads one line of at most redisLineMax bytes.
func (c *respConn) line() (string, error) {
	var l []byte
	for {
		frag, err := c.r.ReadSlice('\n')
		if len(l)+len(frag) > min(redisLineMax, c.left) {
			return "", errRedisTooLong
		}
		l = append(l, frag...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return "", errors.New("connection closed by the server")
		}
		return "", err
	}
	c.left -= len(l)
	return strings.TrimRight(string(l), "\r\n"), nil
}

func (c *respConn) read(depth int) (string, error) {
	if depth > 8 {
		return "", errors.New("reply nested too deeply")
	}
	l, err := c.line()
	if err != nil {
		return "", err
	}
	if l == "" {
		return "", errors.New("empty reply")
	}
	switch l[0] {
	case '+', ':':
		return l[1:], nil
	case '-':
		return "", redisError(l[1:])
	case '$':
		n, err := strconv.Atoi(l[1:])
		if err != nil || n > 1<<20 {
			return "", fmt.Errorf("bad bulk length %q", l[1:])
		}
		if n < 0 {
			return "", nil
		}
		if n+2 > c.left {
			return "", errRedisTooLong
		}
		c.left -= n + 2
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	case '*':
		n, err := strconv.Atoi(l[1:])
		if err != nil || n > 1024 {
			return "", fmt.Errorf("bad array length %q", l[1:])
		}
		parts := make([]string, 0, max(n, 0))
		for range n {
			p, err := c.read(depth + 1)
			if err != nil {
				return "", err
			}
			parts = append(parts, p)
		}
		return strings.Join(parts, " "), nil
	}
	return "", fmt.Errorf("not a Redis reply: %q", l)
}
