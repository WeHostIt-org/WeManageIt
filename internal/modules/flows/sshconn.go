package flows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// SSH, SFTP and Git over SSH reach hosts that do not run the WeManageIt
// agent, with an SSH Credential (Credentials v2, type ssh): a user, a
// private key or password, the hosts' pinned keys and the hosts it may
// be used for. They follow the egress rules of HTTP Request with a
// Credential: the host must be one of the Credential's allowed hosts;
// every connection goes through Core's probe guard, checked against the
// address it dials; cloud metadata addresses are always refused; private
// networks only when an administrator saved the Credential last or the
// host is one of the Flow settings' private hosts. A host that shows a
// key the Credential does not pin is refused, and the error says which
// line to add.
//
// What changes things (SSH commands, SFTP uploads, deletes and renames,
// Git pushes) asks for an Approval on every run, as Run Command on Server
// does, unless an administrator saved the SSH Credential with "Run
// without an Approval" on. Evaluations never run these nodes.

// sshLogin is an SSH Credential opened for one node run.
type sshLogin struct {
	res        credentials.Resource
	user       string
	auth       []ssh.AuthMethod
	hostKeys   string
	allowed    []string
	unattended bool
}

// openSSH opens the node's SSH Credential and reads its login.
func (c *NodeCall) openSSH(ctx context.Context, slot string) (*sshLogin, error) {
	res, _, err := c.Resource(ctx, slot, "ssh")
	if err != nil {
		return nil, err
	}
	return sshLoginOf(c.r, res)
}

func sshLoginOf(r *graphRun, res credentials.Resource) (*sshLogin, error) {
	v := res.Values
	get := func(k string) string { s, _ := v[k].(string); return s }
	key, pass, password := strings.TrimSpace(get("privateKey")), get("passphrase"), get("password")
	r.addSecret(key, pass, password)
	l := &sshLogin{res: res, user: strings.TrimSpace(get("user")), hostKeys: get("hostKeys"),
		unattended: res.AdminSaved && v["unattended"] == true}
	if l.user == "" {
		return nil, fmt.Errorf("the SSH Credential %s has no user", res.Name)
	}
	hosts, err := connresources.ParseHosts(get("allowedHosts"))
	if err != nil {
		return nil, fmt.Errorf("the SSH Credential %s has no usable allowed hosts: %w", res.Name, err)
	}
	l.allowed = hosts
	if key != "" {
		signer, err := parseSSHKey(key, pass)
		if err != nil {
			return nil, fmt.Errorf("the SSH Credential %s: %w", res.Name, err)
		}
		l.auth = append(l.auth, ssh.PublicKeys(signer))
	}
	if password != "" {
		l.auth = append(l.auth, ssh.Password(password),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			}))
	}
	if len(l.auth) == 0 {
		return nil, fmt.Errorf("the SSH Credential %s has neither a private key nor a password", res.Name)
	}
	return l, nil
}

var pemBlock = regexp.MustCompile(`^-----BEGIN ([A-Z0-9 ]+)-----\s*([A-Za-z0-9+/=\s]*?)\s*-----END ([A-Z0-9 ]+)-----$`)

// normalizeKey puts back the line breaks a one-line form field took out
// of a PEM private key.
func normalizeKey(key string) []byte {
	key = strings.TrimSpace(strings.ReplaceAll(key, "\r\n", "\n"))
	m := pemBlock.FindStringSubmatch(key)
	if m == nil || m[1] != m[3] || strings.Count(key, "\n") > 2 {
		return []byte(key + "\n")
	}
	body := strings.Join(strings.Fields(m[2]), "")
	width := 64
	if m[1] == "OPENSSH PRIVATE KEY" {
		width = 70
	}
	var b strings.Builder
	b.WriteString("-----BEGIN " + m[1] + "-----\n")
	for len(body) > width {
		b.WriteString(body[:width] + "\n")
		body = body[width:]
	}
	if body != "" {
		b.WriteString(body + "\n")
	}
	b.WriteString("-----END " + m[1] + "-----\n")
	return []byte(b.String())
}

// parseSSHKey reads a private key; its errors never hold the key.
func parseSSHKey(key, passphrase string) (ssh.Signer, error) {
	pem := normalizeKey(key)
	var signer ssh.Signer
	var err error
	if passphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pem, []byte(passphrase))
	} else {
		signer, err = ssh.ParsePrivateKey(pem)
	}
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		return nil, errors.New("the private key is encrypted; add its passphrase")
	case err != nil && passphrase != "" && strings.Contains(err.Error(), "decrypt"):
		return nil, errors.New("the key passphrase is wrong")
	case err != nil:
		return nil, errors.New("the private key could not be read; give an OpenSSH or PEM private key")
	}
	return signer, nil
}

// sshAddress is a host and port from a node's parameters: host, or
// host:port, with port as the default port.
func sshAddress(host string, port any) (string, int, error) {
	host = strings.TrimSpace(host)
	p := 22
	if f, ok := num(port); ok && f != 0 {
		p = int(f)
	}
	if h, ps, err := net.SplitHostPort(host); err == nil {
		n, err := strconv.Atoi(ps)
		if err != nil {
			return "", 0, fmt.Errorf("%q is not a host and port", host)
		}
		host, p = h, n
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" || strings.ContainsAny(host, "/@ ?#\\") || len(host) > 253 {
		return "", 0, fmt.Errorf("%q is not a host name or address", host)
	}
	if p < 1 || p > 65535 {
		return "", 0, fmt.Errorf("port %d is not between 1 and 65535", p)
	}
	return host, p, nil
}

// allows checks the login may be used for host:port.
func (l *sshLogin) allows(host string, port int) error {
	u := &url.URL{Scheme: "ssh", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	if !connresources.HostAllowed(l.allowed, u) {
		return fmt.Errorf("the SSH Credential %s may not be used for %s; add the host to its allowed hosts", l.res.Name, u.Host)
	}
	return nil
}

// egressDialer dials a node's hosts through the probe guard: metadata
// addresses never, private networks when the Credential was saved by an
// administrator or the host is one of the Flow settings' private hosts.
func (r *graphRun) egressDialer(ctx context.Context, host string, adminSaved bool, timeout time.Duration) *net.Dialer {
	private := adminSaved || slices.Contains(r.m.settings(ctx).PrivateHosts, strings.ToLower(host))
	return probe.GuardedDialer(private, timeout)
}

// hostKeyCheck accepts only the host keys an SSH Credential pins.
func (l *sshLogin) hostKeyCheck(host string, port int) (ssh.HostKeyCallback, []string, error) {
	var fingerprints []string
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(l.hostKeys, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "SHA256:"):
			fingerprints = append(fingerprints, strings.Fields(line)[0])
		default:
			lines = append(lines, line)
		}
	}
	var known ssh.HostKeyCallback
	var algorithms []string
	if len(lines) > 0 {
		f, err := os.CreateTemp("", "wmi-known-hosts-")
		if err != nil {
			return nil, nil, err
		}
		_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
		f.Close()
		if err == nil {
			known, err = knownhosts.New(f.Name())
		}
		os.Remove(f.Name())
		if err != nil {
			return nil, nil, fmt.Errorf("the host keys of the SSH Credential %s could not be read: %v", l.res.Name, err)
		}
		algorithms = pinnedAlgorithms(lines, host, port)
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if slices.Contains(fingerprints, fp) {
			return nil
		}
		var err error = &knownhosts.KeyError{}
		if known != nil {
			err = known(hostname, remote, key)
		}
		var ke *knownhosts.KeyError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &ke) && len(ke.Want) > 0:
			return fmt.Errorf("the host key of %s (%s) is not the one the SSH Credential %s pins: the host was replaced or someone is intercepting the connection; if the host's key changed, update its line in the Credential's host keys", address, fp, l.res.Name)
		case errors.As(err, &ke):
			return fmt.Errorf("the host key of %s (%s) is not pinned in the SSH Credential %s; if this is the right host, add this line to its host keys: %s", address, fp, l.res.Name, knownhosts.Line([]string{knownhosts.Normalize(address)}, key))
		}
		return err
	}, algorithms, nil
}

// pinnedAlgorithms are the key types the known_hosts lines pin for this
// host, so the host shows a key of one of them.
func pinnedAlgorithms(lines []string, host string, port int) []string {
	want := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	var out []string
	for _, line := range lines {
		marker, hosts, key, _, _, err := ssh.ParseKnownHosts([]byte(line))
		if err != nil || marker != "" {
			// A certificate authority or revoked key: let the host choose.
			return nil
		}
		for _, h := range hosts {
			if strings.HasPrefix(h, "|") || strings.ContainsAny(h, "*?!") {
				return nil
			}
			if knownhosts.Normalize(h) != want {
				continue
			}
			switch t := key.Type(); t {
			case ssh.KeyAlgoRSA:
				out = append(out, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
			default:
				out = append(out, t)
			}
		}
	}
	return out
}

// dialSSH connects and logs in to host:port with the login.
func (c *NodeCall) dialSSH(ctx context.Context, l *sshLogin, host string, port int, timeout time.Duration) (*ssh.Client, error) {
	if err := l.allows(host, port); err != nil {
		return nil, err
	}
	check, algorithms, err := l.hostKeyCheck(host, port)
	if err != nil {
		return nil, err
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 30 * time.Second
	}
	conn, err := c.r.egressDialer(ctx, host, l.res.AdminSaved, timeout).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w", address, err)
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	config := &ssh.ClientConfig{User: l.user, Auth: l.auth, HostKeyCallback: check, HostKeyAlgorithms: algorithms, Timeout: timeout}
	sc, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		conn.Close()
		if strings.Contains(err.Error(), "host key") && strings.Contains(err.Error(), l.res.Name) {
			_, msg, _ := strings.Cut(err.Error(), "ssh: handshake failed: ")
			return nil, errors.New(cmpOr(msg, err.Error()))
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, fmt.Errorf("%s refused the SSH Credential %s's login as %s", address, l.res.Name, l.user)
		}
		return nil, fmt.Errorf("SSH to %s failed: %w", address, err)
	}
	_ = conn.SetDeadline(time.Time{})
	c.Logf("connected to %s as %s", address, l.user)
	return ssh.NewClient(sc, chans, reqs), nil
}

// sshClients keeps one connection per host for a node run.
type sshClients struct {
	c       *NodeCall
	l       *sshLogin
	timeout time.Duration
	open    map[string]*ssh.Client
}

func (s *sshClients) get(ctx context.Context, host string, port int) (*ssh.Client, error) {
	key := net.JoinHostPort(host, strconv.Itoa(port))
	if cl := s.open[key]; cl != nil {
		return cl, nil
	}
	cl, err := s.c.dialSSH(ctx, s.l, host, port, s.timeout)
	if err != nil {
		return nil, err
	}
	if s.open == nil {
		s.open = map[string]*ssh.Client{}
	}
	s.open[key] = cl
	return cl, nil
}

func (s *sshClients) close() {
	for _, cl := range s.open {
		cl.Close()
	}
}

// reach asks for an Approval of what a node will change on hosts outside
// WeManageIt, unless the SSH Credential may run unattended; then only the
// change calendar is checked, when Core has it.
func (c *NodeCall) reach(ctx context.Context, unattended bool, what string, ops []gateOp) (platform.User, approved, error) {
	r := c.r
	u, err := r.integrationUser(ctx)
	if err != nil {
		return u, approved{}, err
	}
	if !unattended {
		by, err := r.gate(ctx, c, u, what, ops)
		return u, by, err
	}
	if r.m.WMI == nil || r.m.WMI.API == nil {
		return u, approved{By: "unattended"}, nil
	}
	for _, op := range ops {
		if op.Change == nil {
			continue
		}
		var v changeVerdict
		if err := r.api(ctx, u, "POST", "/api/changes/check", op.Change, &v); err != nil {
			return u, approved{}, fmt.Errorf("checking the change calendar: %w", err)
		}
		switch v.Outcome {
		case "block", "defer", "approval":
			return u, approved{}, fmt.Errorf("the change calendar blocks %s now: %s", lowerFirst(op.Label), orName(v.Reason, v.Outcome))
		}
	}
	return u, approved{By: "unattended"}, nil
}

// once runs a change once per run: a resumed run keeps the result it
// had instead of changing the host again.
func (c *NodeCall) once(ctx context.Context, idx int, do func() (any, error)) (any, error) {
	if c.r.m.DB == nil {
		return do()
	}
	return c.r.op(ctx, c, idx, func() (string, any, error) {
		v, err := do()
		return "", v, err
	}, nil)
}

// shortText is one line of a command or path for an Approval: a long or
// multi-line one is cut, with a hash of the whole so the Approval still
// covers exactly it.
func shortText(s string) string {
	first, _, multi := strings.Cut(s, "\n")
	if !multi && len(s) <= 160 {
		return s
	}
	if len(first) > 120 {
		first = first[:120]
	}
	sum := sha256.Sum256([]byte(s))
	return first + "… (sha256 " + hex.EncodeToString(sum[:6]) + ")"
}

// sshShellQuote quotes a value for a POSIX shell.
func sshShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }

// auditReach writes the flow.node.<op> entry of what a node did on a
// host outside WeManageIt.
func (c *NodeCall) auditReach(ctx context.Context, u platform.User, op, resource string, err error, by approved, details map[string]any) {
	if c.r.m.DB == nil {
		return
	}
	c.r.audit(context.WithoutCancel(ctx), c, u, op, resource, outcomeOf(err), by, details)
}
