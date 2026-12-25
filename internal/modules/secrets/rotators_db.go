package secrets

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"wemanageit/internal/netguard"
)

// The rotators of MySQL, MariaDB, Redis and Valkey never send a password.
// They set its hash and check a password by comparing hashes, both through
// an admin Credential over verified TLS, so whoever may edit that
// Credential learns no more than a hash. MySQL's is salted. Redis knows
// only a plain SHA-256, which tells anybody who reads it a password people
// chose: until the first rotation replaces that with a random one, whoever
// may read the server's users can guess it (docs/SECRETS.md).

// ---- MySQL and MariaDB ----------------------------------------------------

type mysqlPassword struct {
	roots *x509.CertPool // In tests only.
}

func (mysqlPassword) Info() RotatorInfo {
	return RotatorInfo{ID: "mysql", Label: "MySQL or MariaDB Password", Description: "Changes an account's password through another account that may alter it and read mysql.user. The Credential needs TLS. Only a hash is sent.",
		Fields: []RotatorField{
			{Key: "connection", Label: "Admin Credential", Hint: "A MySQL Credential in the default workspace, with TLS on.", Required: true},
			{Key: "user", Label: "Account", Hint: "The account whose password this is.", Required: true},
			{Key: "from", Label: "Account Host", Hint: "The host part of the account, such as 10.0.0.%. % when empty."}, lengthField}}
}

var mysqlName = regexp.MustCompile(`^[A-Za-z0-9_.:%/$-]{1,80}$`)

func accountOf(c map[string]string) (user, from string) { return c["user"], or(c["from"], "%") }

func (mysqlPassword) Validate(c map[string]string) error {
	user, from := accountOf(c)
	if !mysqlName.MatchString(user) || !mysqlName.MatchString(from) {
		return errors.New("The account and its host have at most 80 letters, digits or the characters _ . : % / $ -")
	}
	_, err := length(c)
	return err
}
func (mysqlPassword) Generate(c map[string]string, old string) (string, error) {
	return generated{}.Generate(c, old)
}

func (p mysqlPassword) open(ctx context.Context, t Target) (*sql.DB, error) {
	dsn, err := t.Connect(ctx, t.Config["connection"], "mysql")
	if err != nil {
		return nil, errors.New("the admin Credential could not be opened")
	}
	c, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, errors.New("the admin Credential is not a MySQL connection")
	}
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil || c.Net != "tcp" || c.TLSConfig != "true" {
		return nil, errors.New("the admin Credential does not use TLS: turn it on, so that the server is known to be the right one")
	}
	if c.User == t.Config["user"] {
		return nil, errors.New("the admin Credential signs in as this account; use another one to change it")
	}
	c.TLSConfig, c.TLS = "", &tls.Config{ServerName: host, RootCAs: p.roots, MinVersion: tls.VersionTLS12}
	c.MultiStatements, c.Timeout, c.ReadTimeout, c.WriteTimeout = false, 15*time.Second, 30*time.Second, 30*time.Second
	c.Logger = &mysql.NopLogger{}
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	connector, err := mysql.NewConnector(c)
	if err != nil {
		return nil, errors.New("the admin Credential is not a MySQL connection")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	return db, nil
}

const (
	nativePlugin  = "mysql_native_password"
	cachingPlugin = "caching_sha2_password"
)

// kept is how the server checks the account's password, and the hash.
func (p mysqlPassword) kept(ctx context.Context, db *sql.DB, t Target) (plugin, hash string, err error) {
	user, from := accountOf(t.Config)
	var inHex string
	err = db.QueryRowContext(ctx, "SELECT plugin, HEX(authentication_string) FROM mysql.user WHERE User='"+user+"' AND Host='"+from+"'").Scan(&plugin, &inHex)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errors.New("the server has no such account: check its name and host")
	}
	b, bad := hex.DecodeString(inHex)
	if err != nil || bad != nil {
		return "", "", errors.New("the server did not answer, refused the admin Credential, or does not let it read mysql.user")
	}
	if plugin != nativePlugin && plugin != cachingPlugin {
		return "", "", errors.New("the account signs in with a method this rotator does not know: use caching_sha2_password or mysql_native_password")
	}
	return plugin, string(b), nil
}

func (p mysqlPassword) works(ctx context.Context, t Target, value string) error {
	db, err := p.open(ctx, t)
	if err != nil {
		return err
	}
	defer db.Close()
	return p.accepts(ctx, db, t, value)
}

func (p mysqlPassword) accepts(ctx context.Context, db *sql.DB, t Target, value string) error {
	_, hash, err := p.kept(ctx, db, t)
	if err == nil && !mysqlMatches(hash, passwordOf(value)) {
		err = errors.New("the account does not have this password")
	}
	return err
}

func (p mysqlPassword) set(ctx context.Context, t Target, value string) error {
	password := passwordOf(value)
	if password == "" {
		return errors.New("the password is empty")
	}
	db, err := p.open(ctx, t)
	if err != nil {
		return err
	}
	defer db.Close()
	plugin, _, err := p.kept(ctx, db, t)
	if err != nil {
		return err
	}
	hash := mysqlNative(password)
	if plugin == cachingPlugin {
		if hash, err = mysqlCaching(password); err != nil {
			return err
		}
	}
	user, from := accountOf(t.Config)
	if _, err = db.ExecContext(ctx, "ALTER USER '"+user+"'@'"+from+"' IDENTIFIED WITH "+plugin+" AS '"+hash+"'"); err != nil {
		return errors.New("the server did not change the password: check that the admin account may alter the account")
	}
	return p.accepts(ctx, db, t, value)
}

func (p mysqlPassword) Current(ctx context.Context, t Target) error { return p.works(ctx, t, t.Old) }
func (p mysqlPassword) Apply(ctx context.Context, t Target) error   { return p.set(ctx, t, t.New) }
func (p mysqlPassword) Verify(ctx context.Context, t Target) error  { return p.works(ctx, t, t.New) }
func (p mysqlPassword) Revert(ctx context.Context, t Target) error  { return p.set(ctx, t, t.Old) }
func (mysqlPassword) Revoke(context.Context, Target) error          { return nil }

func mysqlNative(password string) string {
	a := sha1.Sum([]byte(password))
	b := sha1.Sum(a[:])
	return "*" + strings.ToUpper(hex.EncodeToString(b[:]))
}

// mysqlCaching is what caching_sha2_password keeps: SHA-256 crypt with a
// salt of 20 bytes. The salt has no character that needs quoting.
func mysqlCaching(password string) (string, error) {
	salt := make([]byte, 20)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	for i := range salt {
		salt[i] = cryptAlphabet[salt[i]&63]
	}
	return "$A$005$" + string(salt) + sha256Crypt([]byte(password), salt, 5000), nil
}

func mysqlMatches(hash, password string) bool {
	if strings.HasPrefix(hash, "*") {
		return strings.EqualFold(hash, mysqlNative(password))
	}
	if !strings.HasPrefix(hash, "$A$") || len(hash) != 7+20+43 || hash[6] != '$' {
		return false
	}
	thousands, err := strconv.ParseUint(hash[3:6], 16, 16)
	if err != nil || thousands < 1 {
		return false
	}
	return hash[27:] == sha256Crypt([]byte(password), []byte(hash[7:27]), int(thousands)*1000)
}

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// sha256Crypt is the hash of SHA-256 crypt ($5$), without its prefix.
func sha256Crypt(password, salt []byte, rounds int) string {
	repeat := func(b []byte, n int) []byte {
		out := make([]byte, 0, n+len(b))
		for len(out) < n {
			out = append(out, b...)
		}
		return out[:n]
	}
	n := len(password)
	b := sha256.Sum256(slices.Concat(password, salt, password))
	a := slices.Concat(password, salt, repeat(b[:], n))
	for i := n; i > 0; i >>= 1 {
		if i&1 != 0 {
			a = append(a, b[:]...)
		} else {
			a = append(a, password...)
		}
	}
	sum := sha256.Sum256(a)
	dp := sha256.Sum256(repeat(password, n*n))
	p := repeat(dp[:], n)
	ds := sha256.Sum256(repeat(salt, len(salt)*(16+int(sum[0]))))
	s := repeat(ds[:], len(salt))
	for i := range rounds {
		h := sha256.New()
		if i&1 != 0 {
			h.Write(p)
		} else {
			h.Write(sum[:])
		}
		if i%3 != 0 {
			h.Write(s)
		}
		if i%7 != 0 {
			h.Write(p)
		}
		if i&1 != 0 {
			h.Write(sum[:])
		} else {
			h.Write(p)
		}
		h.Sum(sum[:0])
	}
	var out strings.Builder
	put := func(x, y, z byte, n int) {
		v := uint(x)<<16 | uint(y)<<8 | uint(z)
		for range n {
			out.WriteByte(cryptAlphabet[v&63])
			v >>= 6
		}
	}
	for _, i := range [][3]int{{0, 10, 20}, {21, 1, 11}, {12, 22, 2}, {3, 13, 23}, {24, 4, 14}, {15, 25, 5}, {6, 16, 26}, {27, 7, 17}, {18, 28, 8}, {9, 19, 29}} {
		put(sum[i[0]], sum[i[1]], sum[i[2]], 4)
	}
	put(0, sum[31], sum[30], 3)
	return out.String()
}

// ---- Redis and Valkey ------------------------------------------------------

type redisPassword struct {
	roots *x509.CertPool // In tests only.
}

func (redisPassword) Info() RotatorInfo {
	return RotatorInfo{ID: "redis", Label: "Redis or Valkey Password", Description: "Gives an access control user a second password, and removes the old one at the end. The Credential needs TLS. Only hashes are sent.", Overlap: true,
		Fields: []RotatorField{
			{Key: "connection", Label: "Admin Credential", Hint: "A Redis Credential in the default workspace, with TLS on. Its user may run ACL, and CONFIG REWRITE when there is no ACL file.", Required: true},
			{Key: "user", Label: "User", Hint: "The user whose password this is, such as default.", Required: true}, lengthField}}
}
func (redisPassword) Validate(c map[string]string) error {
	if !regexp.MustCompile(`^[!-~]{1,80}$`).MatchString(c["user"]) {
		return errors.New("A user name has at most 80 characters and no spaces")
	}
	_, err := length(c)
	return err
}
func (redisPassword) Generate(c map[string]string, old string) (string, error) {
	return generated{}.Generate(c, old)
}

// respConn speaks just enough of the Redis protocol, version 2.
type respConn struct {
	net.Conn
	r *bufio.Reader
	// left is how much of an answer may still be read.
	left int
}

const (
	// maxAnswer is the most Core reads of one answer, and maxPasswords the
	// most passwords a user may have.
	maxAnswer    = 1 << 20
	maxPasswords = 64
)

// line is one line of an answer, at most as long as the reader's buffer.
func (c *respConn) line() (string, error) {
	raw, err := c.r.ReadSlice('\n')
	if c.left -= len(raw); err != nil || c.left < 0 {
		return "", errResp
	}
	return string(raw), nil
}

var errResp = errors.New("the server answered something else than Redis does")

func (c *respConn) do(args ...string) (any, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := io.WriteString(c, b.String()); err != nil {
		return nil, errors.New("the server closed the connection")
	}
	c.left = maxAnswer
	return c.read(0)
}

// refusal is an error answer. Its text is not passed on: it may repeat
// what was sent.
type refusal struct{}

func (refusal) Error() string { return "the server refused a command" }

func (c *respConn) read(depth int) (any, error) {
	line, err := c.line()
	if err != nil || len(line) < 3 || depth > 4 {
		return nil, errResp
	}
	kind, rest := line[0], strings.TrimSuffix(line[1:], "\r\n")
	switch kind {
	case '+', ':':
		return rest, nil
	case '-':
		return nil, refusal{}
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n > c.left {
		return nil, errResp
	}
	if n < 0 {
		return nil, nil
	}
	switch kind {
	case '$':
		c.left -= n + 2
		b := make([]byte, n+2)
		if _, err = io.ReadFull(c.r, b); err != nil {
			return nil, errResp
		}
		return string(b[:n]), nil
	case '*':
		out := []any{}
		for range n {
			v, err := c.read(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, errResp
}

func (p redisPassword) open(ctx context.Context, t Target) (*respConn, error) {
	dsn, err := t.Connect(ctx, t.Config["connection"], "redis")
	if err != nil {
		return nil, errors.New("the admin Credential could not be opened")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("the admin Credential is not a Redis connection")
	}
	if u.Scheme != "rediss" {
		return nil, errors.New("the admin Credential does not use TLS: turn it on, so that the server is known to be the right one")
	}
	user := or(u.User.Username(), "default")
	if user == t.Config["user"] {
		return nil, errors.New("the admin Credential signs in as this user; use another one to change it")
	}
	d := tls.Dialer{NetDialer: netguard.Guard(&net.Dialer{Timeout: 15 * time.Second}), Config: &tls.Config{ServerName: u.Hostname(), RootCAs: p.roots, MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return nil, errors.New("the server did not answer, or its certificate is not valid for its name")
	}
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	c := &respConn{Conn: conn, r: bufio.NewReader(conn)}
	password, _ := u.User.Password()
	if _, err = c.do("AUTH", user, password); err != nil {
		conn.Close()
		return nil, errors.New("the server refused the admin Credential")
	}
	return c, nil
}

func redisHash(value string) string {
	h := sha256.Sum256([]byte(passwordOf(value)))
	return hex.EncodeToString(h[:])
}

// hashes are the user's passwords.
func (redisPassword) hashes(c *respConn, user string) ([]string, error) {
	v, err := c.do("ACL", "GETUSER", user)
	if err != nil {
		return nil, errors.New("the server did not say what the user may do: check that the admin user may run ACL")
	}
	list, _ := v.([]any)
	if len(list) == 0 {
		return nil, errors.New("the server has no such user")
	}
	out, on := []string{}, false
	for i := 0; i+1 < len(list); i += 2 {
		values, _ := list[i+1].([]any)
		for _, x := range values {
			s, _ := x.(string)
			switch list[i] {
			case "passwords":
				if out = append(out, s); len(out) > maxPasswords {
					return nil, fmt.Errorf("the user has more than %d passwords: remove those nobody uses first", maxPasswords)
				}
			case "flags":
				if s == "nopass" {
					return nil, errors.New("the server takes any password for this user, so there is nothing to rotate")
				}
				on = on || s == "on"
			}
		}
	}
	if !on {
		return nil, errors.New("the user is turned off")
	}
	return out, nil
}

// change sets rules and keeps them over a restart: in the ACL file, or in
// the server's configuration when it uses none.
func (redisPassword) change(c *respConn, user string, rules ...string) error {
	if len(rules) > 0 {
		if _, err := c.do(append([]string{"ACL", "SETUSER", user}, rules...)...); err != nil {
			return errors.New("the server did not change the user: check that the admin user may run ACL SETUSER")
		}
	}
	if _, err := c.do("ACL", "SAVE"); err == nil {
		return nil
	}
	if _, err := c.do("CONFIG", "REWRITE"); err != nil {
		return errors.New("the server cannot keep the change over a restart: it needs an ACL file, or a configuration file the admin user may rewrite")
	}
	return nil
}

func (p redisPassword) with(ctx context.Context, t Target, f func(c *respConn, has []string) error) error {
	c, err := p.open(ctx, t)
	if err != nil {
		return err
	}
	defer c.Close()
	has, err := p.hashes(c, t.Config["user"])
	if err != nil {
		return err
	}
	return f(c, has)
}

var errNoRedisPassword = errors.New("the user does not have this password")

// Current also tries to save, so that a server that cannot is found before
// anything changes.
func (p redisPassword) Current(ctx context.Context, t Target) error {
	return p.with(ctx, t, func(c *respConn, has []string) error {
		if !slices.Contains(has, redisHash(t.Old)) {
			return errNoRedisPassword
		}
		return p.change(c, t.Config["user"])
	})
}
func (p redisPassword) Apply(ctx context.Context, t Target) error {
	return p.with(ctx, t, func(c *respConn, _ []string) error { return p.change(c, t.Config["user"], "#"+redisHash(t.New)) })
}
func (p redisPassword) Verify(ctx context.Context, t Target) error {
	return p.with(ctx, t, func(_ *respConn, has []string) error {
		if !slices.Contains(has, redisHash(t.New)) {
			return errNoRedisPassword
		}
		return nil
	})
}

// swap makes sure of one password and removes the other.
func (p redisPassword) swap(ctx context.Context, t Target, keep, drop string) error {
	return p.with(ctx, t, func(c *respConn, has []string) error {
		rules := []string{"#" + redisHash(keep)}
		if h := redisHash(drop); slices.Contains(has, h) {
			rules = append(rules, "!"+h)
		}
		return p.change(c, t.Config["user"], rules...)
	})
}
func (p redisPassword) Revert(ctx context.Context, t Target) error {
	return p.swap(ctx, t, t.Old, t.New)
}
func (p redisPassword) Revoke(ctx context.Context, t Target) error {
	return p.swap(ctx, t, t.New, t.Old)
}
