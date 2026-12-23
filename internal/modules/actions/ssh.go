package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/netguard"
)

// sshTarget is a host from an SSH runtime's shared secret:
//
//	host: web1.example.com:22
//	user: deploy
//	fingerprint: SHA256:…   (the host key; recommended)
//	password: …             (or a private key in PEM below)
type sshTarget struct {
	host, user, fingerprint, password string
	key                               []byte
}

func parseSSHTarget(secret string) (sshTarget, error) {
	var t sshTarget
	lines := strings.Split(strings.ReplaceAll(secret, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "-----BEGIN") {
			t.key = []byte(strings.Join(lines[i:], "\n"))
			break
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "host":
			t.host = v
		case "user":
			t.user = v
		case "fingerprint":
			t.fingerprint = v
		case "password":
			t.password = v
		}
	}
	if t.host == "" || t.user == "" || (t.password == "" && t.key == nil) {
		return t, errors.New("The SSH secret has lines host:, user:, and password: or a private key in PEM")
	}
	if _, _, err := net.SplitHostPort(t.host); err != nil {
		t.host = net.JoinHostPort(t.host, "22")
	}
	return t, nil
}

// shellQuote quotes a value for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }

var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// resultLine is how a script over SSH returns its result: a last line
// "WMI_RESULT {json}".
var resultLine = regexp.MustCompile(`(?m)^WMI_RESULT (.+)$`)

// runSSH runs a shell script on a host over SSH, with the arguments and
// shared variables exported first.
func (m *Module) runSSH(ctx context.Context, p payload, out io.Writer) ([]byte, error) {
	secrets, err := m.shared(ctx, p.Job, map[string]string{"SSH": p.Settings.SSH})
	if err != nil {
		return nil, err
	}
	t, err := parseSSHTarget(secrets["SSH"])
	if err != nil {
		return nil, err
	}
	env, err := m.shared(ctx, p.Job, p.Settings.Env)
	if err != nil {
		return nil, err
	}
	config := &ssh.ClientConfig{User: t.user, Timeout: 20 * time.Second}
	if t.key != nil {
		signer, err := ssh.ParsePrivateKey(t.key)
		if err != nil {
			return nil, errors.New("The SSH private key could not be read")
		}
		config.Auth = append(config.Auth, ssh.PublicKeys(signer))
	}
	if t.password != "" {
		config.Auth = append(config.Auth, ssh.Password(t.password))
	}
	if t.fingerprint != "" {
		config.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != t.fingerprint {
				return fmt.Errorf("the host key %s does not match the fingerprint in the secret", ssh.FingerprintSHA256(key))
			}
			return nil
		}
	} else {
		// Without a pinned key, anyone on the path could pose as the host
		// and receive the password, the script and its secrets (audit
		// 2026-11 I-5). The run stops before authenticating and names the
		// key the host showed, to check and add as fingerprint:.
		config.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
			return fmt.Errorf("the SSH secret has no fingerprint: line; the host showed %s: check it on the host (ssh-keygen -lf) and add fingerprint: %s to the secret", ssh.FingerprintSHA256(key), ssh.FingerprintSHA256(key))
		}
	}
	dialer := netguard.Guard(&net.Dialer{Timeout: 20 * time.Second})
	conn, err := dialer.DialContext(ctx, "tcp", t.host)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w", t.host, err)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, t.host, config)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("SSH to %s failed: %w", t.host, err)
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	// Arguments and variables go first, as exported shell variables.
	args, _ := json.Marshal(p.Arguments)
	var prelude strings.Builder
	prelude.WriteString("export WMI_ARGS=" + shellQuote(string(args)) + "\n")
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if shellName.MatchString(k) {
			prelude.WriteString("export " + k + "=" + shellQuote(env[k]) + "\n")
		}
	}
	var buf bytes.Buffer
	session.Stdout = io.MultiWriter(out, &buf)
	session.Stderr = out
	session.Stdin = strings.NewReader(prelude.String() + p.Script + "\n")
	fmt.Fprintf(out, "Running Action %q over SSH as %s@%s\n", p.Name, t.user, t.host)
	if err = session.Start("bash -s"); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGTERM)
		client.Close()
		<-done
		return nil, errors.New("Action stopped")
	case err = <-done:
	}
	var result []byte
	if all := resultLine.FindAllStringSubmatch(buf.String(), -1); len(all) > 0 {
		raw := strings.TrimSpace(all[len(all)-1][1])
		if json.Valid([]byte(raw)) {
			result = []byte(raw)
		}
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return result, fmt.Errorf("Action exited with status %d", exit.ExitStatus())
	}
	return result, err
}
