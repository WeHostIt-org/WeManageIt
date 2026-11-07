package flows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
	"wemanageit/internal/sshdial"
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
	*sshdial.Login
	res credentials.Resource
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
	r.addSecret(strings.TrimSpace(get("privateKey")), get("passphrase"), get("password"))
	l, err := sshdial.LoginOf(res.Name, res.AdminSaved, v)
	if err != nil {
		return nil, err
	}
	return &sshLogin{Login: l, res: res}, nil
}

// parseSSHKey reads a private key; its errors never hold the key.
func parseSSHKey(key, passphrase string) (ssh.Signer, error) {
	return sshdial.ParseKey(key, passphrase)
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

// egressDialer dials a node's hosts through the probe guard: metadata
// addresses never, private networks when the Credential was saved by an
// administrator or the host is one of the Flow settings' private hosts.
func (r *graphRun) egressDialer(ctx context.Context, host string, adminSaved bool, timeout time.Duration) *net.Dialer {
	private := adminSaved || slices.Contains(r.m.settings(ctx).PrivateHosts, strings.ToLower(host))
	return probe.GuardedDialer(private, timeout)
}

// dialSSH connects and logs in to host:port with the login.
func (c *NodeCall) dialSSH(ctx context.Context, l *sshLogin, host string, port int, timeout time.Duration) (*ssh.Client, error) {
	cl, err := l.Dial(ctx, func(t time.Duration) *net.Dialer { return c.r.egressDialer(ctx, host, l.res.AdminSaved, t) }, host, port, timeout)
	if err == nil {
		c.Logf("connected to %s as %s", net.JoinHostPort(host, strconv.Itoa(port)), l.User)
	}
	return cl, err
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
