// Package sshdial logs in to hosts with an SSH Credential (Credentials v2,
// type ssh): a user, a private key or password, the hosts' pinned keys and
// the hosts it may be used for. Flows (SSH, SFTP and Git over SSH) and SSH
// Servers' file manager use it.
//
// A host must be one of the Credential's allowed hosts, and a host that
// shows a key the Credential does not pin is refused; the error says which
// line to add. The caller supplies the dialer, which applies Core's egress
// rules (the probe guard).
package sshdial

import (
	"context"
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
)

// Login is an SSH Credential's login.
type Login struct {
	// Name is the Credential's name, used in errors.
	Name string
	// AdminSaved: an administrator saved the Credential last, which lets it
	// reach private networks and run unattended.
	AdminSaved bool
	User       string
	Auth       []ssh.AuthMethod
	HostKeys   string
	Allowed    []string
	// Unattended: changes need no Approval (Flows).
	Unattended bool
}

// LoginOf reads a login from an SSH Credential's values.
func LoginOf(name string, adminSaved bool, v map[string]any) (*Login, error) {
	get := func(k string) string { s, _ := v[k].(string); return s }
	key, pass, password := strings.TrimSpace(get("privateKey")), get("passphrase"), get("password")
	l := &Login{Name: name, AdminSaved: adminSaved, User: strings.TrimSpace(get("user")), HostKeys: get("hostKeys"),
		Unattended: adminSaved && v["unattended"] == true}
	if l.User == "" {
		return nil, fmt.Errorf("the SSH Credential %s has no user", name)
	}
	hosts, err := connresources.ParseHosts(get("allowedHosts"))
	if err != nil {
		return nil, fmt.Errorf("the SSH Credential %s has no usable allowed hosts: %w", name, err)
	}
	l.Allowed = hosts
	if key != "" {
		signer, err := ParseKey(key, pass)
		if err != nil {
			return nil, fmt.Errorf("the SSH Credential %s: %w", name, err)
		}
		l.Auth = append(l.Auth, ssh.PublicKeys(signer))
	}
	if password != "" {
		l.Auth = append(l.Auth, ssh.Password(password),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			}))
	}
	if len(l.Auth) == 0 {
		return nil, fmt.Errorf("the SSH Credential %s has neither a private key nor a password", name)
	}
	return l, nil
}

var pemBlock = regexp.MustCompile(`^-----BEGIN ([A-Z0-9 ]+)-----\s*([A-Za-z0-9+/=\s]*?)\s*-----END ([A-Z0-9 ]+)-----$`)

// NormalizeKey puts back the line breaks a one-line form field took out of
// a PEM private key.
func NormalizeKey(key string) []byte {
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

// ParseKey reads a private key; its errors never hold the key.
func ParseKey(key, passphrase string) (ssh.Signer, error) {
	pem := NormalizeKey(key)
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

// Allows checks the login may be used for host:port.
func (l *Login) Allows(host string, port int) error {
	u := &url.URL{Scheme: "ssh", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	if !connresources.HostAllowed(l.Allowed, u) {
		return fmt.Errorf("the SSH Credential %s may not be used for %s; add the host to its allowed hosts", l.Name, u.Host)
	}
	return nil
}

// HostKeyCheck accepts only the host keys the Credential pins, and returns
// the key types it pins for the host.
func (l *Login) HostKeyCheck(host string, port int) (ssh.HostKeyCallback, []string, error) {
	var fingerprints []string
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(l.HostKeys, "\r\n", "\n"), "\n") {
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
			return nil, nil, fmt.Errorf("the host keys of the SSH Credential %s could not be read: %v", l.Name, err)
		}
		algorithms = PinnedAlgorithms(lines, host, port)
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
			return fmt.Errorf("the host key of %s (%s) is not the one the SSH Credential %s pins: the host was replaced or someone is intercepting the connection; if the host's key changed, update its line in the Credential's host keys", address, fp, l.Name)
		case errors.As(err, &ke):
			return fmt.Errorf("the host key of %s (%s) is not pinned in the SSH Credential %s; if this is the right host, add this line to its host keys: %s", address, fp, l.Name, knownhosts.Line([]string{knownhosts.Normalize(address)}, key))
		}
		return err
	}, algorithms, nil
}

// PinnedAlgorithms are the key types the known_hosts lines pin for this
// host, so the host shows a key of one of them.
func PinnedAlgorithms(lines []string, host string, port int) []string {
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

// Dial connects and logs in to host:port. dialer gives the dialer for the
// timeout, which applies Core's egress rules; timeout is at most 30s.
func (l *Login) Dial(ctx context.Context, dialer func(timeout time.Duration) *net.Dialer, host string, port int, timeout time.Duration) (*ssh.Client, error) {
	if err := l.Allows(host, port); err != nil {
		return nil, err
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 30 * time.Second
	}
	conn, err := dialer(timeout).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w", address, err)
	}
	return l.Over(ctx, conn, host, port, timeout)
}

// Over logs in to host:port over conn, a connection something else opened
// (Remote Access reaches the host through an agent). It checks the allowed
// hosts and pinned keys as Dial does, and closes conn when it fails.
func (l *Login) Over(ctx context.Context, conn net.Conn, host string, port int, timeout time.Duration) (*ssh.Client, error) {
	if err := l.Allows(host, port); err != nil {
		conn.Close()
		return nil, err
	}
	check, algorithms, err := l.HostKeyCheck(host, port)
	if err != nil {
		conn.Close()
		return nil, err
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 30 * time.Second
	}
	// A tunnel through an agent has no deadlines: the context bounds the
	// handshake instead.
	_ = conn.SetDeadline(time.Now().Add(timeout))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	config := &ssh.ClientConfig{User: l.User, Auth: l.Auth, HostKeyCallback: check, HostKeyAlgorithms: algorithms, Timeout: timeout}
	sc, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		conn.Close()
		if strings.Contains(err.Error(), "host key") && strings.Contains(err.Error(), l.Name) {
			_, msg, _ := strings.Cut(err.Error(), "ssh: handshake failed: ")
			if msg == "" {
				msg = err.Error()
			}
			return nil, errors.New(msg)
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, fmt.Errorf("%s refused the SSH Credential %s's login as %s", address, l.Name, l.User)
		}
		return nil, fmt.Errorf("SSH to %s failed: %w", address, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(sc, chans, reqs), nil
}
