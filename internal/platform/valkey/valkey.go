// Package valkey is a small client for Valkey (and Redis): the commands
// Core uses for shared state across replicas (rate counters, publish and
// subscribe, server facts), over RESP2 with password authentication. It is
// deliberately minimal so Core needs no client library.
package valkey

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform/timing"
)

// Options say where a server is and how to sign in.
type Options struct {
	// Address is host:port.
	Address string
	// Username signs in with AUTH username password (ACL users); empty
	// signs in with the password alone.
	Username string
	Password string
	// Database is selected with SELECT on every connection when not 0.
	Database int
	// TLS, when set, wraps every connection in TLS.
	TLS *tls.Config
	// Dial, when set, opens the TCP connection instead of a plain dialer,
	// such as one that refuses addresses a node may not reach.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// Name is set with CLIENT SETNAME on every connection, so the server
	// lists which Cores are connected.
	Name string
	// Timeout bounds dialling and each command; 3 s when zero.
	Timeout time.Duration
	// Idle is how long a subscription may be silent before it is pinged;
	// 45 s when zero.
	Idle time.Duration
}

// Error is a reply the server refused with.
type Error string

func (e Error) Error() string { return string(e) }

// Client runs commands on one connection at a time, dialling again after a
// failure. It is safe for concurrent use; commands are serialised.
type Client struct {
	opts Options

	mu   sync.Mutex
	conn *conn
}

// New returns a client; it connects on the first command.
func New(opts Options) *Client {
	if opts.Timeout <= 0 {
		opts.Timeout = 3 * time.Second
	}
	return &Client{opts: opts}
}

// Do runs one command and returns its reply: a string, an int64, nil, an
// []any, or an Error.
func (c *Client) Do(ctx context.Context, args ...string) (any, error) {
	defer timing.Begin(ctx, timing.Cache).End(timing.Cache)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		cn, err := dial(ctx, c.opts)
		if err != nil {
			return nil, err
		}
		c.conn = cn
	}
	v, err := c.conn.do(ctx, c.opts.Timeout, args...)
	var refused Error
	if err != nil && !errors.As(err, &refused) {
		// The connection is in an unknown state: drop it.
		c.conn.Close()
		c.conn = nil
	}
	return v, err
}

// Close drops the connection.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
	return nil
}

// Subscribe opens its own connection, subscribes to channels and calls on
// for each message until ctx ends or the connection fails, which it
// returns. ready runs once the subscription is confirmed.
func Subscribe(ctx context.Context, opts Options, channels []string, ready func(), on func(channel, message string)) error {
	return Listen(ctx, opts, channels, nil, ready, func(channel, _, message string) { on(channel, message) })
}

// Listen is Subscribe with patterns too (PSUBSCRIBE): on gets the
// channel, the pattern it matched (empty for a channel subscription) and
// the message. on runs on the reading goroutine, so a slow on holds back
// the next message.
func Listen(ctx context.Context, opts Options, channels, patterns []string, ready func(), on func(channel, pattern, message string)) error {
	if opts.Timeout <= 0 {
		opts.Timeout = 3 * time.Second
	}
	if opts.Idle <= 0 {
		opts.Idle = 45 * time.Second
	}
	if len(channels)+len(patterns) == 0 {
		return errors.New("valkey: nothing to subscribe to")
	}
	cn, err := dial(ctx, opts)
	if err != nil {
		return err
	}
	defer cn.Close()
	stop := context.AfterFunc(ctx, func() { cn.Close() })
	defer stop()
	// Signing in left its deadline on the connection, which outlives it.
	_ = cn.nc.SetDeadline(time.Now().Add(opts.Timeout))
	if len(channels) > 0 {
		if err = cn.write(append([]string{"SUBSCRIBE"}, channels...)...); err != nil {
			return err
		}
	}
	if len(patterns) > 0 {
		if err = cn.write(append([]string{"PSUBSCRIBE"}, patterns...)...); err != nil {
			return err
		}
	}
	confirmed := 0
	for {
		// Pings keep idle subscriptions alive through proxies and reveal a
		// dead server within a minute.
		_ = cn.nc.SetReadDeadline(time.Now().Add(opts.Idle))
		v, err := cn.read()
		if err != nil {
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() && ctx.Err() == nil {
				_ = cn.nc.SetWriteDeadline(time.Now().Add(opts.Timeout))
				if err = cn.write("PING"); err != nil {
					return err
				}
				_ = cn.nc.SetReadDeadline(time.Now().Add(opts.Timeout))
				if _, err = cn.read(); err != nil {
					return err
				}
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		parts, ok := v.([]any)
		if !ok || len(parts) < 2 {
			continue
		}
		kind, _ := parts[0].(string)
		switch strings.ToLower(kind) {
		case "subscribe", "psubscribe":
			if confirmed++; confirmed == len(channels)+len(patterns) && ready != nil {
				ready()
			}
		case "message":
			if len(parts) == 3 {
				ch, _ := parts[1].(string)
				msg, _ := parts[2].(string)
				on(ch, "", msg)
			}
		case "pmessage":
			if len(parts) == 4 {
				pat, _ := parts[1].(string)
				ch, _ := parts[2].(string)
				msg, _ := parts[3].(string)
				on(ch, pat, msg)
			}
		}
	}
}

type conn struct {
	nc net.Conn
	r  *bufio.Reader
}

func dial(ctx context.Context, opts Options) (*conn, error) {
	dctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	var nc net.Conn
	var err error
	if opts.Dial != nil {
		nc, err = opts.Dial(dctx, "tcp", opts.Address)
	} else {
		d := netguard.Guard(&net.Dialer{Timeout: opts.Timeout})
		nc, err = d.DialContext(dctx, "tcp", opts.Address)
	}
	if err != nil {
		return nil, err
	}
	if opts.TLS != nil {
		cfg := opts.TLS.Clone()
		if cfg.ServerName == "" {
			cfg.ServerName, _, _ = net.SplitHostPort(opts.Address)
		}
		tc := tls.Client(nc, cfg)
		_ = tc.SetDeadline(time.Now().Add(opts.Timeout))
		if err = tc.HandshakeContext(dctx); err != nil {
			nc.Close()
			return nil, fmt.Errorf("TLS: %w", err)
		}
		_ = tc.SetDeadline(time.Time{})
		nc = tc
	}
	c := &conn{nc: nc, r: bufio.NewReader(nc)}
	if opts.Password != "" {
		args := []string{"AUTH", opts.Password}
		if opts.Username != "" {
			args = []string{"AUTH", opts.Username, opts.Password}
		}
		if _, err = c.do(ctx, opts.Timeout, args...); err != nil {
			c.Close()
			return nil, fmt.Errorf("sign-in refused: %w", err)
		}
	}
	if opts.Database != 0 {
		if _, err = c.do(ctx, opts.Timeout, "SELECT", strconv.Itoa(opts.Database)); err != nil {
			c.Close()
			return nil, fmt.Errorf("could not select database %d: %w", opts.Database, err)
		}
	}
	if opts.Name != "" {
		if _, err = c.do(ctx, opts.Timeout, "CLIENT", "SETNAME", opts.Name); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *conn) Close() { c.nc.Close() }

func (c *conn) do(ctx context.Context, timeout time.Duration, args ...string) (any, error) {
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.nc.SetDeadline(deadline)
	if err := c.write(args...); err != nil {
		return nil, err
	}
	v, err := c.read()
	if err != nil {
		return nil, err
	}
	if e, ok := v.(Error); ok {
		return nil, e
	}
	return v, nil
}

func (c *conn) write(args ...string) error {
	var b strings.Builder
	b.WriteString("*" + strconv.Itoa(len(args)) + "\r\n")
	for _, a := range args {
		b.WriteString("$" + strconv.Itoa(len(a)) + "\r\n" + a + "\r\n")
	}
	_, err := io.WriteString(c.nc, b.String())
	return err
}

// maxBulk bounds one reply string; Core never reads large values.
const maxBulk = 16 << 20

func (c *conn) read() (any, error) {
	return ReadValue(c.r)
}

// ReadValue reads one RESP2 value. Error replies come back as Error values.
func ReadValue(r *bufio.Reader) (any, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if len(line) < 3 || line[len(line)-2] != '\r' {
		return nil, errors.New("valkey: malformed reply")
	}
	kind, body := line[0], line[1:len(line)-2]
	switch kind {
	case '+':
		return body, nil
	case '-':
		return Error(body), nil
	case ':':
		return strconv.ParseInt(body, 10, 64)
	case '$':
		n, err := strconv.Atoi(body)
		if err != nil || n > maxBulk {
			return nil, errors.New("valkey: malformed bulk length")
		}
		if n < 0 {
			return nil, nil
		}
		buf := make([]byte, n+2)
		if _, err = io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, err := strconv.Atoi(body)
		if err != nil || n > 1<<20 {
			return nil, errors.New("valkey: malformed array length")
		}
		if n < 0 {
			return nil, nil
		}
		out := make([]any, n)
		for i := range out {
			if out[i], err = ReadValue(r); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("valkey: unexpected reply type %q", kind)
}

// WriteValue writes one RESP2 value (for fakes): string as a bulk string,
// int64 or int, nil, []any, Error, or Status for simple strings.
func WriteValue(w io.Writer, v any) error {
	var s string
	switch x := v.(type) {
	case nil:
		s = "$-1\r\n"
	case Status:
		s = "+" + string(x) + "\r\n"
	case Error:
		s = "-" + string(x) + "\r\n"
	case int:
		s = ":" + strconv.Itoa(x) + "\r\n"
	case int64:
		s = ":" + strconv.FormatInt(x, 10) + "\r\n"
	case string:
		s = "$" + strconv.Itoa(len(x)) + "\r\n" + x + "\r\n"
	case []any:
		if _, err := io.WriteString(w, "*"+strconv.Itoa(len(x))+"\r\n"); err != nil {
			return err
		}
		for _, e := range x {
			if err := WriteValue(w, e); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("valkey: cannot write %T", v)
	}
	_, err := io.WriteString(w, s)
	return err
}

// Status is a simple-string reply, such as OK.
type Status string

// Info parses an INFO reply into its fields.
func Info(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			out[k] = v
		}
	}
	return out
}

// ClientNames lists the names in a CLIENT LIST reply.
func ClientNames(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		for _, f := range strings.Fields(line) {
			if name, ok := strings.CutPrefix(f, "name="); ok && name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}
