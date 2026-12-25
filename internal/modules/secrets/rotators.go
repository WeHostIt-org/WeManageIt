package secrets

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/netguard"
)

// RotatorField is one setting of a rotator. None of them is a secret: a
// rotator that has to sign in somewhere names a Credential.
type RotatorField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Hint     string `json:"hint"`
	Required bool   `json:"required"`
}

// RotatorInfo describes a rotator to the page.
type RotatorInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Overlap: the old and the new value both work until the grace period
	// ends. Without it, consumers that were not deployed again yet fail to
	// sign in from the moment the value changes at its source.
	Overlap bool `json:"overlap"`
	// Supplied: a person gives the new value, so it cannot run on its own.
	Supplied bool           `json:"supplied"`
	Fields   []RotatorField `json:"fields"`
	// SentTo are fixed hosts the value itself goes to.
	SentTo []string `json:"sentTo,omitempty"`
	// SharedOnly: only for Shared Configuration, whose uses Core gives the
	// new value itself.
	SharedOnly bool `json:"sharedOnly"`
	pin        string
}

// Target is one rotation a rotator works on. A rotator must not put Old or
// New into an error.
type Target struct {
	Config   map[string]string
	Old, New string
	// Connect opens a Credential as a database connection string.
	Connect func(ctx context.Context, credential, dialect string) (string, error)
	// SignIn opens an HTTP API Credential: its address and header.
	SignIn func(ctx context.Context, credential string) (base, authorization string, err error)
}

// Rotator changes a value where it is accepted. The engine calls Current,
// Generate, Apply and Verify in that order, then Revoke once the consumers
// work and the grace period is over, or Revert when something failed.
type Rotator interface {
	Info() RotatorInfo
	// Validate checks the settings of a policy.
	Validate(config map[string]string) error
	// Generate makes the new value, in the shape of the old one.
	Generate(config map[string]string, old string) (string, error)
	// Current fails when the old value does not work or could not be put
	// back, before anything is changed.
	Current(ctx context.Context, t Target) error
	// Apply makes the new value work.
	Apply(ctx context.Context, t Target) error
	// Verify fails unless the new value works.
	Verify(ctx context.Context, t Target) error
	// Revert makes the old value work and the new one not.
	Revert(ctx context.Context, t Target) error
	// Revoke stops the old value working.
	Revoke(ctx context.Context, t Target) error
}

// rotators are the built-in ones. AddRotator extends them.
func rotators() []Rotator {
	return []Rotator{generated{}, supplied{}, postgresPassword{}, mysqlPassword{}, redisPassword{}, sshKey{}, throughAPI{}}
}

// AddRotator registers one more way to rotate, before the module runs.
func (m *Module) AddRotator(r Rotator) { m.rotators = append(m.rotators, r) }

func (m *Module) rotator(ctx context.Context, id string) (Rotator, bool) {
	for _, r := range m.allRotators(ctx) {
		if r.Info().ID == id {
			return r, true
		}
	}
	return nil, false
}

// checkConfig refuses unknown, missing and oversized settings.
func checkConfig(r Rotator, config map[string]string) error {
	known := map[string]bool{}
	for _, f := range r.Info().Fields {
		known[f.Key] = true
		v := config[f.Key]
		if f.Required && strings.TrimSpace(v) == "" {
			return errors.New(f.Label + " is required")
		}
		if len(v) > 300 || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New(f.Label + " is at most 300 characters on one line")
		}
	}
	for k := range config {
		if !known[k] {
			return errors.New("This rotator has no setting " + strconv.Quote(k))
		}
	}
	return r.Validate(config)
}

// nowhere is the part of a rotator whose value is accepted by nothing but
// its consumers, so there is no source to change.
type nowhere struct{}

func (nowhere) Current(context.Context, Target) error { return nil }
func (nowhere) Apply(context.Context, Target) error   { return nil }
func (nowhere) Verify(context.Context, Target) error  { return nil }
func (nowhere) Revert(context.Context, Target) error  { return nil }
func (nowhere) Revoke(context.Context, Target) error  { return nil }

var lengthField = RotatorField{Key: "length", Label: "Length", Hint: "16 to 256 characters. 32 when empty."}

func length(config map[string]string) (int, error) {
	if config["length"] == "" {
		return 32, nil
	}
	n, err := strconv.Atoi(config["length"])
	if err != nil || n < 16 || n > 256 {
		return 0, errors.New("Length is 16 to 256 characters")
	}
	return n, nil
}

// generated replaces a value only its consumers check among themselves,
// such as a signing key or a password two containers of a Stack share.
type generated struct{ nowhere }

func (generated) Info() RotatorInfo {
	return RotatorInfo{ID: "generated", Label: "Generated Value", Description: "A new random value that only the things using it need to agree on.", SharedOnly: true, Fields: []RotatorField{lengthField}}
}
func (generated) Validate(c map[string]string) error { _, err := length(c); return err }
func (generated) Generate(c map[string]string, old string) (string, error) {
	n, err := length(c)
	if err != nil {
		return "", err
	}
	return replacePassword(old, generate(n)), nil
}

// supplied takes the new value from the person who starts the rotation.
type supplied struct{ nowhere }

func (supplied) Info() RotatorInfo {
	return RotatorInfo{ID: "supplied", Label: "Supplied Value", Description: "You change it at its source and give the new value here.", Supplied: true, Fields: []RotatorField{}}
}
func (supplied) Validate(map[string]string) error { return nil }
func (supplied) Generate(map[string]string, string) (string, error) {
	return "", errors.New("Give the new value")
}

// replacePassword puts next in place of the password when a value is a
// connection string (postgres://user:password@host/db), and is next
// otherwise.
func replacePassword(value, next string) string {
	if u, ok := connectionString(value); ok {
		u.User = url.UserPassword(u.User.Username(), next)
		return u.String()
	}
	return next
}

func connectionString(value string) (*url.URL, bool) {
	if !strings.Contains(value, "://") || strings.ContainsAny(value, "\r\n") {
		return nil, false
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User == nil {
		return nil, false
	}
	_, ok := u.User.Password()
	return u, ok
}

func passwordOf(value string) string {
	if u, ok := connectionString(value); ok {
		p, _ := u.User.Password()
		return p
	}
	return value
}

// ---- PostgreSQL ----------------------------------------------------------

// postgresPassword changes the password of a PostgreSQL role. The server is
// sent a SCRAM verifier, so no password reaches its log. PostgreSQL keeps
// one password per role: there is no overlap.
//
// Checking a password signs in as the role with it, on the server the admin
// Credential names. Whoever may edit that Credential could name their own
// server, so the password itself is never sent: the connection needs
// verified TLS, and any sign-in but SCRAM is refused (scramOnly).
type postgresPassword struct {
	// roots replace the system's certificate authorities, and signIn the
	// check of a password, in tests only.
	roots  *x509.CertPool
	signIn func(ctx context.Context, t Target, password string) error
}

func (postgresPassword) Info() RotatorInfo {
	return RotatorInfo{ID: "postgresql", Label: "PostgreSQL Password", Description: "Changes a role's password through another account that may alter it. The Credential needs TLS set to verify-full, and the server SCRAM sign-in.",
		Fields: []RotatorField{
			{Key: "connection", Label: "Admin Credential", Hint: "A PostgreSQL Credential in the default workspace, with TLS set to verify-full.", Required: true},
			{Key: "role", Label: "Role", Hint: "The role whose password this is.", Required: true}, lengthField}}
}
func (postgresPassword) Validate(c map[string]string) error {
	if len(c["role"]) > 63 {
		return errors.New("A role name is at most 63 characters")
	}
	_, err := length(c)
	return err
}
func (postgresPassword) Generate(c map[string]string, old string) (string, error) {
	return generated{}.Generate(c, old)
}

// as opens the database of the admin Credential, as the role when password
// is given. Driver errors can quote a connection string, so they are not
// passed on.
func (p postgresPassword) as(ctx context.Context, t Target, password string) (*pgx.Conn, error) {
	dsn, err := t.Connect(ctx, t.Config["connection"], "postgresql")
	if err != nil {
		return nil, errors.New("the admin Credential could not be opened")
	}
	c, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("the admin Credential is not a PostgreSQL connection")
	}
	if c.User == t.Config["role"] {
		return nil, errors.New("the admin Credential signs in as this role; use another account to change it")
	}
	who := "the admin Credential"
	if p.roots != nil && c.TLSConfig != nil {
		c.TLSConfig.RootCAs = p.roots
	}
	c.ConnectTimeout = 15 * time.Second
	refused := new(error)
	if password != "" {
		if !verifiedTLS(c) {
			return nil, errNoVerifiedTLS
		}
		c.User, c.Password, who = t.Config["role"], password, "the role"
		c.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
			return pgproto3.NewFrontend(&scramOnly{r: r, refused: refused}, w)
		}
	}
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	conn, err := pgx.ConnectConfig(ctx, c)
	if *refused != nil {
		if err == nil {
			conn.Close(context.WithoutCancel(ctx))
		}
		return nil, *refused
	}
	if err != nil {
		return nil, errors.New("PostgreSQL refused " + who + " or did not answer")
	}
	return conn, nil
}

var (
	errNoVerifiedTLS = errors.New("the admin Credential does not verify the server: set its TLS to verify-full, so that the password can only reach the right server")
	errNotSCRAM      = errors.New("the server did not ask for the password with SCRAM: use scram-sha-256 for the role in pg_hba.conf")
)

// verifiedTLS says whether every address a connection may use is only
// reached over TLS with a certificate for its own name.
func verifiedTLS(c *pgx.ConnConfig) bool {
	verified := func(t *tls.Config) bool { return t != nil && !t.InsecureSkipVerify && t.ServerName != "" }
	for _, f := range c.Fallbacks {
		if !verified(f.TLSConfig) {
			return false
		}
	}
	return verified(c.TLSConfig)
}

// scramOnly reads what a server sends and stops the connection before the
// driver can answer a request for the password itself or its MD5 hash. A
// server that asks for nothing is refused too: it proves nothing about the
// password. After the sign-in it only passes bytes on.
type scramOnly struct {
	r       io.Reader
	pending []byte
	// left is what is still to come of the message being passed on.
	left         int
	proved, done bool
	refused      *error
}

func (s *scramOnly) Read(p []byte) (int, error) {
	if *s.refused != nil {
		return 0, *s.refused
	}
	if len(s.pending) == 0 && s.left == 0 && !s.done {
		if err := s.next(); err != nil {
			return 0, err
		}
	}
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		return n, nil
	}
	if s.left > 0 && !s.done && len(p) > s.left {
		p = p[:s.left]
	}
	n, err := s.r.Read(p)
	if !s.done {
		s.left -= n
	}
	return n, err
}

// next reads the start of a message and judges a request to sign in.
func (s *scramOnly) next() error {
	const ok, sasl, saslContinue, saslFinal = 0, 10, 11, 12
	head := make([]byte, 5, 9)
	if _, err := io.ReadFull(s.r, head); err != nil {
		return err
	}
	size := int(binary.BigEndian.Uint32(head[1:])) - 4
	if size < 0 || size > 1<<20 {
		*s.refused = errNotSCRAM
		return errNotSCRAM
	}
	if head[0] == 'R' {
		head = head[:9]
		if size < 4 {
			*s.refused = errNotSCRAM
			return errNotSCRAM
		}
		if _, err := io.ReadFull(s.r, head[5:]); err != nil {
			return err
		}
		size -= 4
		switch kind := binary.BigEndian.Uint32(head[5:]); {
		case kind == sasl || kind == saslContinue:
		case kind == saslFinal:
			s.proved = true
		case kind == ok && s.proved:
			s.done = size == 0
		default:
			*s.refused = errNotSCRAM
			return errNotSCRAM
		}
	}
	s.pending, s.left = head, size
	return nil
}

func (p postgresPassword) works(ctx context.Context, t Target, value string) error {
	if p.signIn != nil {
		return p.signIn(ctx, t, passwordOf(value))
	}
	conn, err := p.as(ctx, t, passwordOf(value))
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	return nil
}

func (p postgresPassword) set(ctx context.Context, t Target, value string) error {
	verifier, err := scramVerifier(passwordOf(value))
	if err != nil {
		return err
	}
	conn, err := p.as(ctx, t, "")
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err = conn.Exec(ctx, "ALTER ROLE "+pgx.Identifier{t.Config["role"]}.Sanitize()+" PASSWORD '"+verifier+"'"); err != nil {
		return errors.New("PostgreSQL did not change the role's password: check that the admin account may alter the role")
	}
	return nil
}

func (p postgresPassword) Current(ctx context.Context, t Target) error {
	if _, err := scramVerifier(passwordOf(t.Old)); err != nil {
		return err
	}
	if err := p.works(ctx, t, t.Old); err != nil {
		return err
	}
	conn, err := p.as(ctx, t, "")
	if err != nil {
		return err
	}
	return conn.Close(ctx)
}
func (p postgresPassword) Apply(ctx context.Context, t Target) error  { return p.set(ctx, t, t.New) }
func (p postgresPassword) Verify(ctx context.Context, t Target) error { return p.works(ctx, t, t.New) }
func (p postgresPassword) Revert(ctx context.Context, t Target) error {
	if err := p.set(ctx, t, t.Old); err != nil {
		return err
	}
	return p.works(ctx, t, t.Old)
}
func (postgresPassword) Revoke(context.Context, Target) error { return nil }

// scramVerifier is what PostgreSQL stores for a password (RFC 5803). Only
// ASCII is taken, where preparing the password changes nothing.
func scramVerifier(password string) (string, error) {
	for _, c := range []byte(password) {
		if c < 0x20 || c > 0x7e {
			return "", errors.New("a password with characters outside ASCII cannot be set by this rotator")
		}
	}
	if password == "" {
		return "", errors.New("the password is empty")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return scramWith(password, salt, 4096)
}

func scramWith(password string, salt []byte, rounds int) (string, error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	sum := func(key []byte, text string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(sum(salted, "Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, b64(salt), b64(stored[:]), b64(sum(salted, "Server Key"))), nil
}

// ---- SSH key pair --------------------------------------------------------

// sshKey replaces a private key: the new public key is added to the
// account's authorized_keys with the old key, and the old one is removed
// once the grace period is over.
type sshKey struct{}

func (sshKey) Info() RotatorInfo {
	return RotatorInfo{ID: "ssh_key", Label: "SSH Key Pair", Description: "Makes a new Ed25519 key, adds it on the host and later removes the old one.", Overlap: true,
		Fields: []RotatorField{
			{Key: "host", Label: "Host", Hint: "A name or address, with :port when it is not 22.", Required: true},
			{Key: "user", Label: "User", Hint: "The account whose authorized_keys holds the key.", Required: true},
			{Key: "fingerprint", Label: "Host Key Fingerprint", Hint: "SHA256:… as ssh-keygen -lf shows it.", Required: true}}}
}

var fingerprintForm = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

func (sshKey) Validate(c map[string]string) error {
	if !fingerprintForm.MatchString(c["fingerprint"]) {
		return errors.New("The host key fingerprint starts with SHA256: and has 43 characters after it")
	}
	return nil
}

// Generate keeps the lines before the key (host:, user:, ...), which an SSH
// Action's secret has.
func (sshKey) Generate(_ map[string]string, old string) (string, error) {
	i := strings.Index(old, "-----BEGIN")
	if i < 0 {
		return "", errors.New("the secret holds no private key")
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return "", err
	}
	return old[:i] + string(pem.EncodeToMemory(block)), nil
}

func signerOf(value string) (ssh.Signer, error) {
	i := strings.Index(value, "-----BEGIN")
	if i < 0 {
		return nil, errors.New("the secret holds no private key")
	}
	s, err := ssh.ParsePrivateKey([]byte(value[i:]))
	if err != nil {
		return nil, errors.New("the private key could not be read; keys with a passphrase cannot be rotated")
	}
	return s, nil
}

func publicBlob(s ssh.Signer) string {
	return base64.StdEncoding.EncodeToString(s.PublicKey().Marshal())
}

// run signs in with a value's key and runs one command.
func (sshKey) run(ctx context.Context, t Target, value, command string) error {
	signer, err := signerOf(value)
	if err != nil {
		return err
	}
	host := t.Config["host"]
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, "22")
	}
	conn, err := netguard.Guard(&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", host)
	if err != nil {
		return errors.New("the SSH host did not answer")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	matched := false
	c, chans, reqs, err := ssh.NewClientConn(conn, host, &ssh.ClientConfig{User: t.Config["user"], Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, Timeout: 20 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != t.Config["fingerprint"] {
				return errors.New("host key")
			}
			matched = true
			return nil
		}})
	if err != nil {
		if !matched {
			return errors.New("the SSH host showed another host key than the fingerprint in the policy, or closed the connection")
		}
		return errors.New("the SSH host refused the key")
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return errors.New("the SSH host opened no session")
	}
	defer session.Close()
	// The output can hold other people's keys, so it is not kept.
	var ignored bytes.Buffer
	session.Stdout, session.Stderr = &ignored, &ignored
	if err = session.Run(command); err != nil {
		return errors.New("the SSH host could not change authorized_keys, or it does not hold the current key")
	}
	return nil
}

// The commands name only a public key's type and base64, which need no
// quoting beyond the single quotes.
//
// addKeyCommand copies the old key's line with the new key in it, so that
// its options (from=, restrict, command= and so on) limit the new key too.
// Without such a line it fails: what limits the old key is then not known.
func addKeyCommand(old, oldKind, blob, kind string) string {
	return `umask 077; f="$HOME/.ssh/authorized_keys"; [ -f "$f" ] || exit 1; grep -qF '` + blob + `' "$f" && exit 0; ` +
		`l="$(sed -n '/^[[:space:]]*#/!s|^\(.*\)` + oldKind + `[[:space:]]\{1,\}` + old + `.*$|\1` + kind + ` ` + blob + ` wemanageit|p' "$f")"; [ -n "$l" ] || exit 1; ` +
		`[ -z "$(tail -c1 "$f")" ] || echo >> "$f"; printf '%s\n' "$l" >> "$f"`
}

func removeKeyCommand(blob string) string {
	return `umask 077; f="$HOME/.ssh/authorized_keys"; t="$f.wemanageit"; grep -vF '` + blob + `' "$f" > "$t"; [ $? -le 1 ] && cat "$t" > "$f"; r=$?; rm -f "$t"; exit $r`
}

func (k sshKey) Current(ctx context.Context, t Target) error { return k.run(ctx, t, t.Old, "true") }
func (k sshKey) Apply(ctx context.Context, t Target) error {
	next, err := signerOf(t.New)
	if err != nil {
		return err
	}
	old, err := signerOf(t.Old)
	if err != nil {
		return err
	}
	return k.run(ctx, t, t.Old, addKeyCommand(publicBlob(old), old.PublicKey().Type(), publicBlob(next), next.PublicKey().Type()))
}
func (k sshKey) Verify(ctx context.Context, t Target) error { return k.run(ctx, t, t.New, "true") }
func (k sshKey) Revert(ctx context.Context, t Target) error {
	next, err := signerOf(t.New)
	if err != nil {
		return err
	}
	return k.run(ctx, t, t.Old, removeKeyCommand(publicBlob(next)))
}
func (k sshKey) Revoke(ctx context.Context, t Target) error {
	old, err := signerOf(t.Old)
	if err != nil {
		return err
	}
	return k.run(ctx, t, t.New, removeKeyCommand(publicBlob(old)))
}
